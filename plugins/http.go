package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

const maxHTTPBody = 1 << 20

type HTTPPlugin struct{}

func init() { plugin.Register(&HTTPPlugin{}) }

func (*HTTPPlugin) Name() string            { return "http" }
func (*HTTPPlugin) SupportsCheckMode() bool { return true }
func (*HTTPPlugin) SupportsLocalMode() bool { return true }

type httpOptions struct {
	url, method, location, format string
	statuses                      []int
	timeout                       time.Duration
	headers                       http.Header
	body                          []byte
	returnContent                 bool
}

func parseHTTPOptions(args map[string]any, allowTemplates bool) (httpOptions, error) {
	var opts httpOptions
	opts.url, _ = config.GetStringArg(args, "url", "")
	parsed, err := url.Parse(opts.url)
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") ||
		parsed.User != nil || parsed.Fragment != "" {
		return opts, fmt.Errorf("http.url requires an HTTP(S) URL without embedded credentials or a fragment")
	}
	opts.method, err = config.GetStringArg(args, "method", "GET")
	opts.method = strings.ToUpper(opts.method)
	switch opts.method {
	case "GET", "HEAD", "OPTIONS", "POST", "PUT", "PATCH", "DELETE":
	default:
		return opts, fmt.Errorf("invalid HTTP method")
	}
	if err != nil {
		return opts, fmt.Errorf("invalid HTTP method")
	}
	opts.location, err = config.GetStringArg(args, "location", "control")
	if err != nil || (opts.location != "control" && opts.location != "target") {
		return opts, fmt.Errorf("http.location must be control or target")
	}
	opts.format, err = config.GetStringArg(args, "body_format", "text")
	if err != nil || (opts.format != "text" && opts.format != "json") {
		return opts, fmt.Errorf("http.body_format must be text or json")
	}
	seconds, err := parseHTTPTimeout(args, allowTemplates)
	if err != nil {
		return opts, err
	}
	opts.timeout = time.Duration(seconds) * time.Second
	opts.returnContent, err = config.GetBoolArg(args, "return_content", false)
	if err != nil {
		return opts, err
	}
	opts.statuses, err = httpStatusCodes(args)
	if err != nil {
		return opts, err
	}
	headers, err := config.GetMapArg(args, "headers")
	if err != nil {
		return opts, err
	}
	opts.headers = make(http.Header)
	for key, value := range headers {
		text, ok := value.(string)
		if !ok || strings.ContainsAny(text, "\r\n") || strings.EqualFold(key, "Host") {
			return opts, fmt.Errorf("invalid HTTP header declaration")
		}
		opts.headers.Set(key, text)
	}
	if body, ok := args["json_body"]; ok {
		if opts.readOnly() {
			return opts, fmt.Errorf("http.json_body requires a write method")
		}
		opts.body, err = json.Marshal(body)
		if err != nil || len(opts.body) > maxHTTPBody {
			return opts, fmt.Errorf("http.json_body must be JSON encodable and at most 1 MiB")
		}
		if opts.headers.Get("Content-Type") == "" {
			opts.headers.Set("Content-Type", "application/json")
		}
	}
	return opts, nil
}

func parseHTTPTimeout(args map[string]any, allowTemplates bool) (int, error) {
	raw, exists := args["timeout"]
	if !exists {
		return 10, nil
	}
	if text, _ := raw.(string); allowTemplates && strings.Contains(text, "{{") {
		return 10, nil
	}
	seconds, ok := unsignedDecimal(raw)
	if !ok || seconds < 1 || seconds > 600 {
		return 0, fmt.Errorf("http.timeout must be 1 to 600 seconds")
	}
	return int(seconds), nil
}

func httpStatusCodes(args map[string]any) ([]int, error) {
	value, exists := args["status_code"]
	if !exists {
		return []int{200}, nil
	}
	switch v := value.(type) {
	case []int:
		if len(v) < 1 || len(v) > 100 {
			return nil, fmt.Errorf("http.status_code expects one to 100 status codes")
		}
		statuses := make([]int, len(v))
		for i, status := range v {
			if status < 100 || status > 599 {
				return nil, fmt.Errorf("http.status_code must be in the range 100–599")
			}
			statuses[i] = status
		}
		return statuses, nil
	case []any:
		if len(v) < 1 || len(v) > 100 {
			return nil, fmt.Errorf("http.status_code expects one to 100 status codes")
		}
		statuses := make([]int, len(v))
		for i, item := range v {
			status, ok := unsignedDecimal(item)
			if !ok {
				return nil, fmt.Errorf("http.status_code expects integers")
			}
			if status < 100 || status > 599 {
				return nil, fmt.Errorf("http.status_code must be in the range 100–599")
			}
			statuses[i] = int(status)
		}
		return statuses, nil
	default:
		status, ok := unsignedDecimal(value)
		if !ok {
			return nil, fmt.Errorf("http.status_code expects integers")
		}
		if status < 100 || status > 599 {
			return nil, fmt.Errorf("http.status_code must be in the range 100–599")
		}
		return []int{int(status)}, nil
	}
}

func (opts httpOptions) readOnly() bool {
	return opts.method == "GET" || opts.method == "HEAD" || opts.method == "OPTIONS"
}

func (*HTTPPlugin) Validate(args map[string]any) error {
	draft := maps.Clone(args)
	if value, _ := draft["url"].(string); strings.Contains(value, "{{") {
		draft["url"] = "https://example.invalid"
	}
	_, err := parseHTTPOptions(draft, true)
	return err
}

func (*HTTPPlugin) ValidateRendered(args map[string]any) error {
	_, err := parseHTTPOptions(args, false)
	return err
}

func (p *HTTPPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]any) (plugin.Result, error) {
	result, _, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
	return result, err
}

func (*HTTPPlugin) ExecuteWithWriteOutcome(ctx context.Context, conn plugin.ServerConnection, args map[string]any) (plugin.Result, plugin.WriteOutcome, error) {
	var writes plugin.WriteOutcome
	opts, err := parseHTTPOptions(args, false)
	failed := plugin.Result{Status: plugin.StatusFailed}
	if err != nil {
		return failed, writes, err
	}
	if plugin.IsCheckMode(ctx) && !opts.readOnly() {
		return plugin.Result{Status: plugin.StatusSkipped, Msg: "[check mode] HTTP write method skipped"}, writes, nil
	}

	transport := &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10}
	if opts.location == "target" {
		ssh := conn.GetClient()
		if ssh == nil {
			return failed, writes, fmt.Errorf("http.location target requires an active SSH connection")
		}
		transport.DialContext = ssh.DialContext
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport, Timeout: opts.timeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}
	request, err := http.NewRequestWithContext(ctx, opts.method, opts.url, bytes.NewReader(opts.body))
	if err != nil {
		return failed, writes, fmt.Errorf("invalid HTTP request")
	}
	request.Header = opts.headers
	// Once sent, even a non-2xx response cannot prove that no change
	// occurred. Track this independently of the configured status_code.
	writes.Unconfirmed = !opts.readOnly()
	response, err := client.Do(request)
	if err != nil {
		// Do not copy the URL or headers into errors or execution records.
		if errors.Is(err, context.DeadlineExceeded) {
			return failed, writes, fmt.Errorf("HTTP request timed out")
		}
		if opts.location == "target" {
			return failed, writes, fmt.Errorf("HTTP request through SSH failed; check SSH forwarding and target reachability")
		}
		return failed, writes, fmt.Errorf("HTTP request from control host failed; check network and TLS")
	}
	defer response.Body.Close()
	if writes.Unconfirmed && response.StatusCode >= 200 && response.StatusCode < 300 {
		writes = plugin.WriteOutcome{Applied: true}
	}

	result := plugin.Result{
		Status: plugin.StatusOk,
		Msg:    fmt.Sprintf("HTTP %s returned %d", opts.method, response.StatusCode),
		Data:   map[string]any{"status_code": response.StatusCode},
	}
	if !slices.Contains(opts.statuses, response.StatusCode) {
		result.Status = plugin.StatusFailed
		return result, writes, fmt.Errorf("unexpected HTTP status %d", response.StatusCode)
	}
	if !opts.readOnly() {
		result.Status = plugin.StatusChanged
	}
	if opts.returnContent || opts.format == "json" {
		body, err := io.ReadAll(io.LimitReader(response.Body, maxHTTPBody+1))
		if err != nil || len(body) > maxHTTPBody {
			result.Status = plugin.StatusFailed
			return result, writes, fmt.Errorf("HTTP response could not be read within the 1 MiB limit")
		}
		if opts.format == "json" {
			var decoded any
			if err := json.Unmarshal(body, &decoded); err != nil {
				result.Status = plugin.StatusFailed
				return result, writes, fmt.Errorf("HTTP response is not valid JSON")
			}
			result.Data["json"] = decoded
		}
		if opts.returnContent {
			result.Data["content"] = string(body)
		}
	}
	return result, writes, nil
}
