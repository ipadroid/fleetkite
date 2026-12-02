package executor

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/extension"
)

func TestApprovedHTTPUsesExactEndpointAndCheckMode(t *testing.T) {
	var posts, redirects atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/forbidden", http.StatusTemporaryRedirect)
		case "/forbidden":
			redirects.Add(1)
		case "/large":
			io.WriteString(w, strings.Repeat("A", maxPluginHTTPBody+1))
		case "/notify":
			if r.Method == http.MethodPost && r.Header.Get("Content-Type") == "application/json" {
				posts.Add(1)
				w.WriteHeader(http.StatusAccepted)
				return
			}
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()
	host := &extensionHost{check: true, httpEndpoints: map[string]extension.HTTPEndpoint{
		"notify": {Method: "POST", URL: server.URL + "/notify"},
		"jump":   {Method: "GET", URL: server.URL + "/redirect"},
		"large":  {Method: "GET", URL: server.URL + "/large"},
	}}
	body := json.RawMessage(`{"test":true}`)
	preview, err := host.RequestHTTP(t.Context(), "notify", body)
	if err != nil || !preview.Skipped || host.changed || posts.Load() != 0 {
		t.Fatalf("preview sent HTTP write: %+v %v", preview, err)
	}
	redirect, err := host.RequestHTTP(t.Context(), "jump", nil)
	if err != nil || redirect.StatusCode != 307 || redirects.Load() != 0 {
		t.Fatalf("read probe followed a redirect: %+v %v", redirect, err)
	}
	if _, err := host.RequestHTTP(t.Context(), server.URL+"/forbidden", nil); err == nil {
		t.Fatal("host accepted a URL instead of an approved alias")
	}
	if _, err := host.RequestHTTP(t.Context(), "large", nil); err == nil {
		t.Fatal("overlong response was accepted")
	}
	host.check = false
	result, err := host.RequestHTTP(t.Context(), "notify", body)
	if err != nil || result.StatusCode != 202 || !host.changed || posts.Load() != 1 {
		t.Fatalf("approved POST failed: %+v %v", result, err)
	}
}

func TestCommandProfileCheckModeWithoutSSH(t *testing.T) {
	host := &extensionHost{check: true, commands: []string{extension.DaemonReloadProfile}}
	result, err := host.RunCommand(t.Context(), extension.CommandChange, extension.DaemonReloadProfile)
	if err != nil || !result.Skipped || !host.skipped || host.changed {
		t.Fatalf("preview did not skip operation: %+v %v", result, err)
	}
	if _, err := host.RunCommand(t.Context(), extension.CommandQuery, extension.DaemonReloadProfile); err == nil {
		t.Fatal("mutating command accepted as a read")
	}
}
