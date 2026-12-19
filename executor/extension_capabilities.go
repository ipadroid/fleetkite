package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ipadroid/fleetkite/pkg/extension"
)

const maxPluginHTTPBody = 64 << 10

func (h *extensionHost) countCapabilityCall() error {
	h.newCalls++
	if h.newCalls > 32 {
		return fmt.Errorf("plugin exceeded 32 scoped host calls per task")
	}
	return nil
}

var httpPathSegment = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]{0,127}$`)

func (h *extensionHost) RequestHTTP(ctx context.Context, alias string, body json.RawMessage) (extension.HTTPOutcome, error) {
	return h.RequestScopedHTTP(ctx, alias, body, extension.HTTPRequestOptions{})
}

func (h *extensionHost) RequestScopedHTTP(ctx context.Context, alias string, body json.RawMessage, options extension.HTTPRequestOptions) (extension.HTTPOutcome, error) {
	endpoint, permitted := h.httpEndpoints[alias]
	if !permitted {
		return extension.HTTPOutcome{}, fmt.Errorf("HTTP endpoint alias is not approved")
	}
	if err := h.countCapabilityCall(); err != nil {
		return extension.HTTPOutcome{}, err
	}
	writes := endpoint.Method != http.MethodGet && endpoint.Method != http.MethodHead
	if len(body) > maxPluginHTTPBody || ((!writes || endpoint.Method == http.MethodDelete) && len(body) > 0) {
		return extension.HTTPOutcome{}, fmt.Errorf("only POST, PUT and PATCH accept JSON bodies, up to 64 KiB")
	}
	target, err := url.Parse(endpoint.URL)
	if err != nil {
		return extension.HTTPOutcome{}, fmt.Errorf("invalid approved HTTP endpoint")
	}
	if options.PathSegment != "" {
		if !endpoint.AppendPathSegment || !httpPathSegment.MatchString(options.PathSegment) {
			return extension.HTTPOutcome{}, fmt.Errorf("HTTP path segment is not approved")
		}
		target.Path = strings.TrimSuffix(target.Path, "/") + "/" + options.PathSegment
		target.RawPath = ""
	}
	if len(options.Query) > len(endpoint.QueryKeys) {
		return extension.HTTPOutcome{}, fmt.Errorf("HTTP query keys are not approved")
	}
	query := make(url.Values)
	for key, val := range options.Query {
		if !slices.Contains(endpoint.QueryKeys, key) || len(val) > 1024 {
			return extension.HTTPOutcome{}, fmt.Errorf("HTTP query key or value is not approved")
		}
		query.Set(key, val)
	}
	target.RawQuery = query.Encode()
	if options.Authorization != "" && (!endpoint.AllowAuthorization || len(options.Authorization) > 8192 || !validAuthorization(options.Authorization)) {
		return extension.HTTPOutcome{}, fmt.Errorf("invalid or unapproved HTTP Authorization")
	}
	if h.check && writes {
		h.operation("http.request", extension.OperationSkipped, "write method omitted in check mode")
		return extension.HTTPOutcome{Skipped: true}, nil
	}
	request, err := http.NewRequestWithContext(ctx, endpoint.Method, target.String(), bytes.NewReader(body))
	if err != nil {
		return extension.HTTPOutcome{}, fmt.Errorf("invalid approved HTTP endpoint")
	}
	if len(body) != 0 {
		request.Header.Set("Content-Type", "application/json")
	}
	if options.Authorization != "" {
		request.Header.Set("Authorization", options.Authorization)
	}
	dial, err := h.endpointDial(endpoint.Location)
	if err != nil {
		return extension.HTTPOutcome{}, err
	}
	transport := &http.Transport{DialContext: dial, DisableKeepAlives: true, MaxResponseHeaderBytes: 32 << 10}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	response, err := client.Do(request)
	if err != nil {
		if writes {
			h.writes.Unconfirmed = true
		}
		if ctx.Err() != nil {
			return extension.HTTPOutcome{}, ctx.Err()
		}
		return extension.HTTPOutcome{}, fmt.Errorf("approved HTTP request failed")
	}
	defer response.Body.Close()
	if writes && response.StatusCode >= 200 && response.StatusCode < 300 {
		h.operation("http.request", extension.OperationApplied, "")
	} else if writes {
		// A non-2xx response alone cannot prove the server performed no work.
		h.writes.Unconfirmed = true
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxPluginHTTPBody+1))
	if err != nil || len(data) > maxPluginHTTPBody {
		return extension.HTTPOutcome{}, fmt.Errorf("HTTP response could not be read within 64 KiB")
	}
	return extension.HTTPOutcome{StatusCode: response.StatusCode, Content: string(data)}, nil
}

func (h *extensionHost) RunCommand(ctx context.Context, permission, profile string) (extension.CommandOutcome, error) {
	return h.runCommand(ctx, permission, profile, nil)
}

func (h *extensionHost) RunTypedCommand(ctx context.Context, permission, profile string, options extension.CommandOptions) (extension.CommandOutcome, error) {
	return h.runCommand(ctx, permission, profile, &options)
}

func (h *extensionHost) runCommand(ctx context.Context, permission, profile string, options *extension.CommandOptions) (extension.CommandOutcome, error) {
	if !slices.Contains(h.commands, profile) || extension.ProfilePermission(profile) != permission {
		return extension.CommandOutcome{}, fmt.Errorf("command profile is not approved for this operation")
	}
	if err := h.countCapabilityCall(); err != nil {
		return extension.CommandOutcome{}, err
	}
	writes := permission == extension.CommandChange
	firewalls := profile == extension.UFWAllowPortProfile || profile == extension.FirewalldAddPortProfile
	if firewalls {
		if options == nil || !slices.Contains(h.resources.FirewallPorts, *options) {
			return extension.CommandOutcome{}, fmt.Errorf("firewall port and protocol are not approved")
		}
	} else if options != nil {
		return extension.CommandOutcome{}, fmt.Errorf("command profile does not accept typed parameters")
	}
	if h.check && writes {
		h.operation("cmd.change", extension.OperationSkipped, "command omitted in check mode")
		return extension.CommandOutcome{Skipped: true}, nil
	}
	var command string
	switch profile {
	case extension.DiskUsageProfile:
		command = "LC_ALL=C /usr/bin/df -Pk"
	case extension.DaemonReloadProfile:
		command = "/usr/bin/systemctl --no-ask-password daemon-reload"
	case extension.UFWStatusProfile:
		command = "LC_ALL=C /usr/sbin/ufw status"
	case extension.FirewalldStateProfile:
		command = "LC_ALL=C /usr/bin/firewall-cmd --state"
	case extension.UFWAllowPortProfile:
		command = fmt.Sprintf("LC_ALL=C /usr/sbin/ufw allow %d/%s", options.Port, options.Protocol)
	case extension.FirewalldAddPortProfile:
		command = fmt.Sprintf("LC_ALL=C /usr/bin/firewall-cmd --add-port=%d/%s", options.Port, options.Protocol)
	default:
		return extension.CommandOutcome{}, fmt.Errorf("command profile cannot be invoked directly")
	}
	output, err := h.runRemote(ctx, command, writes || profile == extension.UFWStatusProfile, writes)
	if err != nil {
		return extension.CommandOutcome{}, err
	}
	if writes {
		h.operation("cmd.change", extension.OperationApplied, "")
	}
	return extension.CommandOutcome{Stdout: output}, nil
}

func validAuthorization(value string) bool {
	for _, ch := range value {
		if ch < 0x20 || ch >= 0x7f {
			return false
		}
	}
	return strings.TrimSpace(value) == value
}
