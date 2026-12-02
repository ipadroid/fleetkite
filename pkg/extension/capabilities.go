package extension

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
)

const (
	HTTPRequest      = "http.request"
	CommandQuery     = "cmd.query"
	CommandChange    = "cmd.change"
	CommandValidate  = "cmd.validate"
	TextEnsureBecome = "text.ensure.become"
)

const (
	DiskUsageProfile        = "disk-usage"
	DaemonReloadProfile     = "systemd-daemon-reload"
	NginxSiteProfile        = "nginx-site"
	UFWStatusProfile        = "ufw-status"
	FirewalldStateProfile   = "firewalld-state"
	UFWAllowPortProfile     = "ufw-allow-port"
	FirewalldAddPortProfile = "firewalld-add-runtime-port"
)

type BecomeIdentity struct {
	Method string `json:"method"`
	User   string `json:"user"`
}

type HTTPEndpoint struct {
	URL                string   `json:"url,omitempty"`
	Method             string   `json:"method"`
	Location           string   `json:"location,omitempty"`
	AllowAuthorization bool     `json:"allowAuthorization,omitempty"`
	AppendPathSegment  bool     `json:"appendPathSegment,omitempty"`
	QueryKeys          []string `json:"queryKeys,omitempty"`
}

type ApprovalScopes struct {
	ResourceScopes
	TextRoots       []TextRoots             `json:"textRoots,omitempty"`
	HTTPEndpoints   map[string]HTTPEndpoint `json:"httpEndpoints,omitempty"`
	CommandProfiles []string                `json:"commandProfiles,omitempty"`
}

type HTTPRequestOptions struct {
	Authorization string            `json:"authorization,omitempty"`
	PathSegment   string            `json:"pathSegment,omitempty"`
	Query         map[string]string `json:"query,omitempty"`
}

type ScopedHTTPHost interface {
	RequestScopedHTTP(context.Context, string, json.RawMessage, HTTPRequestOptions) (HTTPOutcome, error)
}

type OperationStatus string

const (
	OperationUnchanged   OperationStatus = "unchanged"
	OperationWouldChange OperationStatus = "would_change"
	OperationApplied     OperationStatus = "applied"
	OperationSkipped     OperationStatus = "skipped"
)

type OperationOutcome struct {
	Capability string          `json:"capability"`
	Status     OperationStatus `json:"status"`
	Reason     string          `json:"reason,omitempty"`
}

type HTTPOutcome struct {
	StatusCode int    `json:"statusCode"`
	Content    string `json:"content,omitempty"`
	Skipped    bool   `json:"skipped"`
}

type CommandOptions struct {
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
}

type TypedCommandHost interface {
	RunTypedCommand(context.Context, string, string, CommandOptions) (CommandOutcome, error)
}

type CommandOutcome struct {
	Stdout  string `json:"stdout,omitempty"`
	Skipped bool   `json:"skipped"`
}

var scopeAlias = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)
var accountName = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_.-]*$`)

func validPermission(version, permission string) bool {
	switch permission {
	case FactsRead, ServiceStatusPermission, TextEnsure:
		return true
	case HTTPRequest, CommandQuery, CommandChange, CommandValidate, TextEnsureBecome, FSRead, FSManage, FSBecome, ServiceEnsure, NetProbe, PackageQuery, PackageEnsure, ArtifactFetch, ArchiveExtract:
		return version == APIVersion15 || version == APIVersion2
	}
	return false
}

func ProfilePermission(profile string) string {
	switch profile {
	case DiskUsageProfile, UFWStatusProfile, FirewalldStateProfile:
		return CommandQuery
	case DaemonReloadProfile, UFWAllowPortProfile, FirewalldAddPortProfile:
		return CommandChange
	case NginxSiteProfile:
		return CommandValidate
	}
	return ""
}

func validateCapabilityScopes(grants map[string]bool, scopes ApprovalScopes) error {
	if grants[HTTPRequest] != (len(scopes.HTTPEndpoints) > 0) || len(scopes.HTTPEndpoints) > 16 {
		return fmt.Errorf("http.request requires one to 16 approved HTTP endpoints")
	}
	for alias, endpoint := range scopes.HTTPEndpoints {
		if !scopeAlias.MatchString(alias) || !validHTTPEndpoint(endpoint) {
			return fmt.Errorf("invalid HTTP scope: use a valid endpoint alias, method, URL and optional location, path and query scopes")
		}
	}
	profiles := make(map[string]bool)
	for _, profile := range scopes.CommandProfiles {
		if !grants[ProfilePermission(profile)] || profiles[profile] {
			return fmt.Errorf("invalid or duplicate command profile %q", profile)
		}
		profiles[profile] = true
	}

	for _, permission := range []string{CommandQuery, CommandChange, CommandValidate} {
		if grants[permission] && !slices.ContainsFunc(scopes.CommandProfiles, func(name string) bool { return ProfilePermission(name) == permission }) {
			return fmt.Errorf("permission %s requires at least one approved command profile", permission)
		}
	}
	firewall := profiles[UFWAllowPortProfile] || profiles[FirewalldAddPortProfile]
	if firewall != (len(scopes.FirewallPorts) > 0) {
		return fmt.Errorf("firewall write profiles require exact approved ports")
	}

	elevated := false
	for _, scope := range scopes.TextRoots {
		if identity := scope.Become; identity != nil {
			if (identity.Method != "sudo" && identity.Method != "su") || !accountName.MatchString(identity.User) || identity.User == scope.Target.User {
				return fmt.Errorf("elevated text scope requires sudo or su and a distinct effective user")
			}
			elevated = true
		}
	}
	if elevated != (grants[TextEnsureBecome] || grants[FSBecome]) {
		return fmt.Errorf("elevated file permission requires an approved elevated directory scope")
	}
	return validateResourceScopes(grants, scopes.ResourceScopes)
}

func validHTTPEndpoint(endpoint HTTPEndpoint) bool {
	if !slices.Contains([]string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE"}, endpoint.Method) || len(endpoint.URL) > 2048 || len(endpoint.QueryKeys) > 16 ||
		!slices.Contains([]string{"", "control", "target"}, endpoint.Location) {
		return false
	}
	parsed, err := url.Parse(endpoint.URL)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || parsed.Fragment != "" || parsed.RawQuery != "" || parsed.ForceQuery {
		return false
	}
	for _, key := range endpoint.QueryKeys {
		if !scopeAlias.MatchString(key) {
			return false
		}
	}
	if parsed.Scheme == "https" {
		return true
	}
	ip, err := netip.ParseAddr(parsed.Hostname())
	return parsed.Scheme == "http" && err == nil && ip.IsLoopback() && !endpoint.AllowAuthorization
}

func DecodeScopes(r io.Reader) (ApprovalScopes, error) {
	var scopes ApprovalScopes
	err := readJSON(r, &scopes)
	return scopes, err
}

// HostAPI15 adds the v1.5 capabilities without changing the original HostAPI.
type HostAPI15 interface {
	RequestHTTP(ctx context.Context, alias string, body json.RawMessage) (HTTPOutcome, error)
	RunCommand(ctx context.Context, permission, profile string) (CommandOutcome, error)
}
