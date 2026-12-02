package fkplugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Transport lets a plugin use an in-memory Host in tests. Implementations must
// support concurrent calls and respect cancellation.
type Transport interface {
	CallHost(ctx context.Context, method string, params any, out any) error
	NotifyHost(method string, params any) error
}

type Host struct {
	mode      RunMode
	approved  map[string]struct{}
	transport Transport
	factsMu   sync.Mutex
	facts     *factsFlight
}

type factsFlight struct {
	ready chan struct{}
	value HostFacts
	err   error
}

func NewHost(mode RunMode, approvedMethods []string, transport Transport) *Host {
	approved := make(map[string]struct{}, len(approvedMethods))
	for _, method := range approvedMethods {
		approved[method] = struct{}{}
	}
	return &Host{mode: mode, approved: approved, transport: transport}
}

func (h *Host) Mode() RunMode { return h.mode }
func (h *Host) HasMethod(method string) bool {
	_, approved := h.approved[method]
	return approved
}

func (h *Host) Service() ServiceClient   { return ServiceClient{h} }
func (h *Host) Text() TextClient         { return TextClient{h} }
func (h *Host) FS() FSClient             { return FSClient{h} }
func (h *Host) HTTP() HTTPClient         { return HTTPClient{h} }
func (h *Host) Net() NetClient           { return NetClient{h} }
func (h *Host) Pkg() PkgClient           { return PkgClient{h} }
func (h *Host) Artifact() ArtifactClient { return ArtifactClient{h} }
func (h *Host) Archive() ArchiveClient   { return ArchiveClient{h} }
func (h *Host) Cmd() CmdClient           { return CmdClient{h} }
func (h *Host) Bundle() BundleClient     { return BundleClient{h} }
func (h *Host) Log() LogClient           { return LogClient{h} }
func (h *Host) Std() StdClient           { return StdClient{h} }

type sleepRequest struct {
	MS int64 `json:"ms"`
}

// Sleep 通过宿主 host.sleep 能力等待指定的整毫秒数（0..30000），并受上下文取消约束。
func (h *Host) Sleep(ctx context.Context, duration time.Duration) error {
	if duration < 0 || duration > 30*time.Second || duration%time.Millisecond != 0 {
		return errors.New("host.sleep requires integer milliseconds from 0 to 30000")
	}
	_, err := call[struct{}](h, ctx, "host.sleep", sleepRequest{MS: int64(duration / time.Millisecond)})
	return err
}

func Sleep(ctx context.Context, duration time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if duration <= 0 {
		return nil
	}
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ctx.Err()
	}
}

func call[T any](h *Host, ctx context.Context, method string, params any) (T, error) {
	var result T
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if err := h.checkMethod(method); err != nil {
		return result, err
	}
	err := h.transport.CallHost(ctx, method, params, &result)
	return result, err
}

func (h *Host) checkMethod(method string) error {
	if !h.HasMethod(method) {
		return &HostRPCError{Code: ErrCodeMethodNotFound, Message: method + " is not approved"}
	}
	if h.transport == nil {
		return &HostRPCError{Code: ErrCodeInternal, Message: "Host transport is unavailable"}
	}
	return nil
}

// Facts coalesces concurrent lookups and caches the first successful response.
func (h *Host) Facts(ctx context.Context) (HostFacts, error) {
	if err := ctx.Err(); err != nil {
		return HostFacts{}, err
	}
	h.factsMu.Lock()
	entry := h.facts
	if entry != nil {
		h.factsMu.Unlock()
		select {
		case <-entry.ready:
			return entry.value, entry.err
		case <-ctx.Done():
			return HostFacts{}, ctx.Err()
		}
	}
	entry = &factsFlight{ready: make(chan struct{})}
	h.facts = entry
	h.factsMu.Unlock()

	entry.value, entry.err = call[HostFacts](h, ctx, "host.facts", struct{}{})
	h.factsMu.Lock()
	if entry.err != nil {
		h.facts = nil
	}
	close(entry.ready)
	h.factsMu.Unlock()
	return entry.value, entry.err
}

type ServiceClient struct{ h *Host }

func (c ServiceClient) Status(ctx context.Context, unit string) (ServiceStatus, error) {
	return call[ServiceStatus](c.h, ctx, "host.service.status", map[string]string{"unit": unit})
}
func (c ServiceClient) Ensure(ctx context.Context, req ServiceEnsureRequest) (OperationOutcome, error) {
	return call[OperationOutcome](c.h, ctx, "host.service.ensure", req)
}

type TextClient struct{ h *Host }

func (c TextClient) Ensure(ctx context.Context, req TextRequest) (TextOutcome, error) {
	return call[TextOutcome](c.h, ctx, "host.text.ensure", req)
}

type FSClient struct{ h *Host }

func (c FSClient) Stat(ctx context.Context, req FSPathRequest) (FSStat, error) {
	return call[FSStat](c.h, ctx, "host.fs.stat", req)
}

// ReadText returns file metadata with Content set on an existing text file.
func (c FSClient) ReadText(ctx context.Context, req FSPathRequest) (FSStat, error) {
	return call[FSStat](c.h, ctx, "host.fs.readText", req)
}
func (c FSClient) Mkdir(ctx context.Context, req FSPathRequest) (OperationOutcome, error) {
	return call[OperationOutcome](c.h, ctx, "host.fs.mkdir", req)
}
func (c FSClient) Absent(ctx context.Context, req FSPathRequest) (OperationOutcome, error) {
	return call[OperationOutcome](c.h, ctx, "host.fs.absent", req)
}
func (c FSClient) Symlink(ctx context.Context, req FSSymlinkRequest) (OperationOutcome, error) {
	return call[OperationOutcome](c.h, ctx, "host.fs.symlink", req)
}
func (c FSClient) Write(ctx context.Context, req FSWriteRequest) (OperationOutcome, error) {
	return call[OperationOutcome](c.h, ctx, "host.fs.write", req)
}

type HTTPClient struct{ h *Host }

func (c HTTPClient) Request(ctx context.Context, alias string, body any, opts *HTTPRequestOptions) (HTTPResponse, error) {
	req := HTTPRequest{Alias: alias, Options: opts}
	if body != nil {
		var err error
		req.Body, err = json.Marshal(body)
		if err != nil {
			return HTTPResponse{}, fmt.Errorf("encode Host HTTP body: %w", err)
		}
	}
	return call[HTTPResponse](c.h, ctx, "host.http.request", req)
}

// RoundTripper uses a single approved alias. A request URL supplies at most
// one path segment and one value per query key. Core supplies the actual
// endpoint and verifies the requested method before making the request.
func (c HTTPClient) RoundTripper(alias string) http.RoundTripper {
	return hostRoundTripper{client: c, alias: alias}
}

type hostRoundTripper struct {
	client HTTPClient
	alias  string
}

const maxHTTPBody = 64 << 10

var pathSegment = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]{0,127}$`)

func (rt hostRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		defer req.Body.Close()
	}
	if req.URL == nil || req.URL.User != nil || req.URL.Fragment != "" || req.URL.Opaque != "" ||
		req.Host != "" && req.Host != req.URL.Host {
		return nil, errors.New("unsupported Host HTTP URL")
	}
	method := req.Method
	if method == "" {
		method = http.MethodGet
	}
	input := HTTPRequest{Alias: rt.alias, ExpectedMethod: method, Options: &HTTPRequestOptions{}}
	if raw := strings.TrimPrefix(req.URL.EscapedPath(), "/"); raw != "" {
		if !pathSegment.MatchString(raw) {
			return nil, errors.New("Host HTTP URL must contain at most one plain path segment")
		}
		input.Options.PathSegment = raw
	}
	query, err := url.ParseQuery(req.URL.RawQuery)
	if err != nil {
		return nil, fmt.Errorf("invalid Host HTTP query: %w", err)
	}
	if len(query) > 0 {
		input.Options.Query = make(map[string]string, len(query))
		for key, values := range query {
			if len(values) != 1 {
				return nil, errors.New("Host HTTP query requires one value per key")
			}
			input.Options.Query[key] = values[0]
		}
	}
	for key, values := range req.Header {
		switch strings.ToLower(key) {
		case "authorization":
			if len(values) != 1 || input.Options.Authorization != "" {
				return nil, errors.New("Host HTTP supports one Authorization value")
			}
			input.Options.Authorization = values[0]
		case "content-type", "accept":
			if len(values) != 1 {
				return nil, errors.New("Host HTTP supports JSON content only")
			}
			media, _, err := mime.ParseMediaType(values[0])
			if err != nil || media != "application/json" {
				return nil, errors.New("Host HTTP supports JSON content only")
			}
		case "user-agent":
			// The approved HTTP endpoint uses Core's HTTP client identity.
		default:
			return nil, fmt.Errorf("unsupported Host HTTP header %q", key)
		}
	}
	if len(req.Trailer) > 0 {
		return nil, errors.New("Host HTTP does not support trailers")
	}
	if req.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(req.Body, maxHTTPBody+1))
		if err != nil {
			return nil, err
		}
		if len(raw) > maxHTTPBody {
			return nil, errors.New("Host HTTP body exceeds 64 KiB")
		}
		if len(raw) > 0 {
			if !json.Valid(raw) {
				return nil, errors.New("Host HTTP requires a JSON body")
			}
			input.Body = json.RawMessage(raw)
		}
	}
	result, err := call[HTTPResponse](rt.client.h, req.Context(), "host.http.request", input)
	if err != nil {
		return nil, err
	}
	if result.Skipped {
		return nil, fmt.Errorf("%w: alias=%s", ErrHTTPSkipped, rt.alias)
	}
	if result.StatusCode < 100 || result.StatusCode > 599 {
		return nil, errors.New("invalid Host HTTP status code")
	}
	header := make(http.Header)
	if json.Valid([]byte(result.Content)) {
		header.Set("Content-Type", "application/json")
	}
	return &http.Response{
		StatusCode: result.StatusCode, Status: strings.TrimSpace(fmt.Sprintf("%d %s", result.StatusCode, http.StatusText(result.StatusCode))),
		Header: header, Body: io.NopCloser(bytes.NewBufferString(result.Content)), ContentLength: int64(len(result.Content)), Request: req,
	}, nil
}

type NetClient struct{ h *Host }

func (c NetClient) Probe(ctx context.Context, alias string) (NetProbeResult, error) {
	return call[NetProbeResult](c.h, ctx, "host.net.probe", map[string]string{"alias": alias})
}

type PkgClient struct{ h *Host }

func (c PkgClient) Query(ctx context.Context, name string) (PkgStatus, error) {
	return call[PkgStatus](c.h, ctx, "host.pkg.query", map[string]string{"name": name})
}
func (c PkgClient) Ensure(ctx context.Context, name string) (OperationOutcome, error) {
	return call[OperationOutcome](c.h, ctx, "host.pkg.ensure", map[string]string{"name": name})
}

type ArtifactClient struct{ h *Host }

func (c ArtifactClient) Fetch(ctx context.Context, alias string) (ArtifactFetchResult, error) {
	return call[ArtifactFetchResult](c.h, ctx, "host.artifact.fetch", map[string]string{"alias": alias})
}

type ArchiveClient struct{ h *Host }

func (c ArchiveClient) Extract(ctx context.Context, req ArchiveExtractRequest) (OperationOutcome, error) {
	return call[OperationOutcome](c.h, ctx, "host.archive.extract", req)
}

type CmdClient struct{ h *Host }
type commandRequest struct {
	Profile string      `json:"profile"`
	Options *CmdOptions `json:"options,omitempty"`
}

func (c CmdClient) Query(ctx context.Context, profile string) (CmdResult, error) {
	return call[CmdResult](c.h, ctx, "host.cmd.query", commandRequest{Profile: profile})
}
func (c CmdClient) Change(ctx context.Context, profile string, options *CmdOptions) (CmdResult, error) {
	return call[CmdResult](c.h, ctx, "host.cmd.change", commandRequest{Profile: profile, Options: options})
}

type BundleClient struct{ h *Host }

func (c BundleClient) ReadAsset(ctx context.Context, path string) (string, error) {
	result, err := call[struct {
		Content string `json:"content"`
	}](c.h, ctx, "host.bundle.readAsset", map[string]string{"path": path})
	return result.Content, err
}

type LogClient struct{ h *Host }

func (c LogClient) Debug(format string, args ...any) error { return c.emit("debug", format, args) }
func (c LogClient) Info(format string, args ...any) error  { return c.emit("info", format, args) }
func (c LogClient) Warn(format string, args ...any) error  { return c.emit("warn", format, args) }

func (c LogClient) emit(level, format string, args []any) error {
	if err := c.h.checkMethod("host.log"); err != nil {
		return err
	}
	text := format
	if len(args) > 0 {
		text = fmt.Sprintf(format, args...)
	}
	if len(text) > 4096 {
		return errors.New("Host log message exceeds 4 KiB")
	}
	return c.h.transport.NotifyHost("host.log", map[string]string{"level": level, "message": text})
}
