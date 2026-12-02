package extension

import (
	"context"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
)

const (
	FSRead         = "fs.read"
	FSManage       = "fs.manage"
	FSBecome       = "fs.become"
	ServiceEnsure  = "service.ensure"
	NetProbe       = "net.probe"
	PackageQuery   = "pkg.query"
	PackageEnsure  = "pkg.ensure"
	ArtifactFetch  = "artifact.fetch"
	ArchiveExtract = "archive.extract"
)

type ResourceScopes struct {
	FirewallPorts   []CommandOptions          `json:"firewallPorts,omitempty"`
	ServiceUnits    map[string][]string       `json:"serviceUnits,omitempty"`
	ProbeEndpoints  map[string]ProbeEndpoint  `json:"probeEndpoints,omitempty"`
	Packages        []string                  `json:"packages,omitempty"`
	ArtifactSources map[string]ArtifactSource `json:"artifactSources,omitempty"`
}

type ProbeEndpoint struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Location string `json:"location"`
	TLS      bool   `json:"tls,omitempty"`
}

type ArtifactSource struct {
	URL           string   `json:"url"`
	SHA256        string   `json:"sha256"`
	Format        string   `json:"format"`
	RedirectHosts []string `json:"redirectHosts,omitempty"`
}

type FileRequest struct {
	Root     string  `json:"root"`
	Path     string  `json:"path"`
	Content  *string `json:"content,omitempty"`
	Target   string  `json:"target,omitempty"`
	Validate string  `json:"validate,omitempty"`
}

type FileStatus struct {
	Exists  bool    `json:"exists"`
	Kind    string  `json:"kind,omitempty"`
	Size    int64   `json:"size,omitempty"`
	Content *string `json:"content,omitempty"`
}

type ServiceRequest struct {
	Unit   string `json:"unit"`
	Action string `json:"action"`
}

type ProbeOutcome struct {
	Reachable bool     `json:"reachable"`
	Verified  bool     `json:"verified"`
	NotAfter  string   `json:"notAfter,omitempty"`
	Issuer    string   `json:"issuer,omitempty"`
	SAN       []string `json:"san,omitempty"`
}

type PackageStatus struct {
	Installed bool   `json:"installed"`
	Version   string `json:"version,omitempty"`
}

type ArtifactOutcome struct {
	Alias  string          `json:"alias"`
	Status OperationStatus `json:"status"`
}

type ExtractRequest struct {
	Alias      string `json:"alias"`
	Member     string `json:"member"`
	Root       string `json:"root"`
	Path       string `json:"path"`
	Executable bool   `json:"executable,omitempty"`
}

type ResourceHost interface {
	ReadFile(context.Context, string, FileRequest) (FileStatus, error)
	ManageFile(context.Context, string, FileRequest) (OperationOutcome, error)
	EnsureService(context.Context, ServiceRequest) (OperationOutcome, error)
	ProbeNetwork(context.Context, string) (ProbeOutcome, error)
	QueryPackage(context.Context, string) (PackageStatus, error)
	EnsurePackage(context.Context, string) (OperationOutcome, error)
	FetchArtifact(context.Context, string) (ArtifactOutcome, error)
	ExtractArtifact(context.Context, ExtractRequest) (OperationOutcome, error)
}

var unitName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:_.@-]{0,247}\.service$`)
var packageName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9+_.-]{0,127}$`)
var hostName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]{0,252}$`)

func validateResourceScopes(grants map[string]bool, scopes ResourceScopes) error {
	if len(scopes.FirewallPorts) > 32 {
		return fmt.Errorf("at most 32 approved firewall ports")
	}
	for _, port := range scopes.FirewallPorts {
		if port.Port < 1 || port.Port > 65535 || (port.Protocol != "tcp" && port.Protocol != "udp") {
			return fmt.Errorf("invalid approved firewall port")
		}
	}
	if (len(scopes.ServiceUnits) > 0) != grants[ServiceEnsure] || len(scopes.ServiceUnits) > 32 {
		return fmt.Errorf("service.ensure requires 1 to 32 exact unit scopes")
	}
	for unit, actions := range scopes.ServiceUnits {
		if !unitName.MatchString(unit) || len(actions) == 0 || len(actions) > 6 {
			return fmt.Errorf("invalid service unit scope")
		}
		for _, action := range actions {
			if !slices.Contains([]string{"start", "stop", "restart", "reload", "enable", "disable"}, action) {
				return fmt.Errorf("invalid service action")
			}
		}
	}
	if (len(scopes.ProbeEndpoints) > 0) != grants[NetProbe] || len(scopes.ProbeEndpoints) > 16 {
		return fmt.Errorf("net.probe requires 1 to 16 exact probe endpoints")
	}
	for alias, endpoint := range scopes.ProbeEndpoints {
		if !scopeAlias.MatchString(alias) || (!hostName.MatchString(endpoint.Host) && net.ParseIP(endpoint.Host) == nil) ||
			endpoint.Port < 1 || endpoint.Port > 65535 || (endpoint.Location != "control" && endpoint.Location != "target") {
			return fmt.Errorf("invalid network probe endpoint")
		}
	}
	if (len(scopes.Packages) > 0) != (grants[PackageQuery] || grants[PackageEnsure]) || len(scopes.Packages) > 32 {
		return fmt.Errorf("package permissions require 1 to 32 exact repository package names")
	}
	for _, name := range scopes.Packages {
		if !packageName.MatchString(name) {
			return fmt.Errorf("invalid repository package name")
		}
	}
	if (len(scopes.ArtifactSources) > 0) != grants[ArtifactFetch] || len(scopes.ArtifactSources) > 8 {
		return fmt.Errorf("artifact.fetch requires 1 to 8 exact artifact sources")
	}
	for alias, source := range scopes.ArtifactSources {
		if !scopeAlias.MatchString(alias) || !digestPattern.MatchString(source.SHA256) ||
			!validHTTPEndpoint(HTTPEndpoint{URL: source.URL, Method: "GET"}) ||
			!slices.Contains([]string{"zip", "tar.gz", "raw"}, source.Format) || len(source.RedirectHosts) > 8 {
			return fmt.Errorf("invalid artifact source")
		}
		for _, name := range source.RedirectHosts {
			if !hostName.MatchString(name) || name != strings.ToLower(name) || strings.HasSuffix(name, ".") || net.ParseIP(name) != nil {
				return fmt.Errorf("invalid artifact redirect host")
			}
		}
	}
	return nil
}
