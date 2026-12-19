package executor

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/extension"
)

func TestExtensionScopedNetworkAndTLS(t *testing.T) {
	var writes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		writes.Add(1)
		if req.Method != "PUT" || req.URL.Path != "/records/test-id" || req.URL.Query().Get("view") != "a & b" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	host := &extensionHost{check: true, httpEndpoints: map[string]extension.HTTPEndpoint{
		"record": {URL: server.URL + "/records", Method: "PUT", AppendPathSegment: true, QueryKeys: []string{"view"}},
	}}
	options := extension.HTTPRequestOptions{PathSegment: "test-id", Query: map[string]string{"view": "a & b"}}
	value, err := host.RequestScopedHTTP(t.Context(), "record", nil, options)
	if err != nil || !value.Skipped || writes.Load() != 0 {
		t.Fatalf("preview sent a write: %#v, %v, writes=%d", value, err, writes.Load())
	}
	options.PathSegment = "../test"
	if _, err := host.RequestScopedHTTP(t.Context(), "record", nil, options); err == nil {
		t.Fatal("accepted prohibited path")
	}
	options.PathSegment = "test-id"
	host.check = false
	value, err = host.RequestScopedHTTP(t.Context(), "record", nil, options)
	if err != nil || value.StatusCode != http.StatusNoContent {
		t.Fatalf("approved request: %#v, %v", value, err)
	}

	tlsServer := httptest.NewTLSServer(http.NotFoundHandler())
	defer tlsServer.Close()
	endpoint, _ := url.Parse(tlsServer.URL)
	port, _ := strconv.Atoi(endpoint.Port())
	host.resources.ProbeEndpoints = map[string]extension.ProbeEndpoint{"tls": {Host: endpoint.Hostname(), Port: port, Location: "control", TLS: true}}
	host.check = true
	result, err := host.ProbeNetwork(t.Context(), "tls")
	if err != nil || !result.Reachable || result.Verified || result.NotAfter == "" || len(result.SAN) == 0 {
		t.Fatalf("TLS probe result: %#v, %v", result, err)
	}
}

func TestExtensionArchiveValidatesDigestAndPaths(t *testing.T) {
	archive := func(extra string) []byte {
		var raw bytes.Buffer
		writer := zip.NewWriter(&raw)
		file, err := writer.Create("release/tool")
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprint(file, "binary content")
		if extra != "" {
			if _, err := writer.Create(extra); err != nil {
				t.Fatal(err)
			}
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		return raw.Bytes()
	}
	good := archive("")
	data, err := approvedArchiveMember(t.Context(), "zip", "release/tool", good, 256)
	if err != nil || string(data) != "binary content" {
		t.Fatalf("archive read: %q, %v", data, err)
	}
	for _, extra := range []string{"../escape", "release/tool", "release/tool/subpath"} {
		if _, err := approvedArchiveMember(t.Context(), "zip", "release/tool", archive(extra), 256); err == nil {
			t.Fatalf("accepted %s", extra)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) { w.Write(good) }))
	defer server.Close()
	sources := map[string]extension.ArtifactSource{"tool": {URL: server.URL, SHA256: fmt.Sprintf("%x", sha256.Sum256(good)), Format: "zip"}}
	host := &extensionHost{resources: extension.ResourceScopes{ArtifactSources: sources}, check: true}
	if _, err := host.FetchArtifact(t.Context(), "tool"); err != nil || !bytes.Equal(host.artifacts["tool"], good) {
		t.Fatalf("fetch: %v", err)
	}
	source := sources["tool"]
	source.SHA256 = fmt.Sprintf("%x", sha256.Sum256(nil))
	sources["invalid"] = source
	if _, err := host.FetchArtifact(t.Context(), "invalid"); err == nil {
		t.Fatal("accepted a wrong digest")
	}
}

func TestExtensionFirewallChecksApprovedNormalizedPort(t *testing.T) {
	host := &extensionHost{check: true, commands: []string{extension.UFWAllowPortProfile}, resources: extension.ResourceScopes{
		FirewallPorts: []extension.CommandOptions{{Port: 8443, Protocol: "tcp"}},
	}}
	opts := extension.CommandOptions{Port: 8443, Protocol: "tcp"}
	result, err := host.RunTypedCommand(t.Context(), extension.CommandChange, extension.UFWAllowPortProfile, opts)
	if err != nil || !result.Skipped || host.writes.Applied {
		t.Fatalf("typed firewall preview: %#v, %v", result, err)
	}
	opts.Port++
	if _, err := host.RunTypedCommand(t.Context(), extension.CommandChange, extension.UFWAllowPortProfile, opts); err == nil {
		t.Fatal("accepted unapproved port")
	}
}
