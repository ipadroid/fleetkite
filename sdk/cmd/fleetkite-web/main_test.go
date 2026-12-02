package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/sdk"
	"github.com/ipadroid/fleetkite/sdk/store"
)

func TestTeamConsoleScopesAccessAndAuditsExecution(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	client, err := sdk.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Store().Close()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	allowed, err := client.CreateProject(&sdk.Project{Name: "Approved project", Config: `
servers:
  - ip: 127.0.0.1
    port: ` + strconv.Itoa(port) + `
    user: local-test
    password: fixture-credential
plays:
  - name: test
    hosts: all
    tasks:
      - type: debug
        args: {msg: local test}
`})
	if err != nil {
		t.Fatal(err)
	}
	private, err := client.CreateProject(&sdk.Project{Name: "Unlisted project", Config: "tasks: []"})
	if err != nil {
		t.Fatal(err)
	}
	privateRun, err := client.Store().CreateExecution(&store.Execution{ProjectID: private, Status: "running", StartedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	viewerToken, operatorToken := strings.Repeat("v", 48), strings.Repeat("q", 48)
	hash := func(value string) string {
		result := sha256.Sum256([]byte(value))
		return hex.EncodeToString(result[:])
	}
	data, err := json.Marshal([]grant{
		{User: "reader", Role: "viewer", Digest: hash(viewerToken), Projects: []int64{allowed}},
		{User: "operator", Role: "operator", Digest: hash(operatorToken), Projects: []int64{allowed}},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "grants.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	grants, err := readGrants(path)
	if err != nil {
		t.Fatal(err)
	}
	auditPath := filepath.Join(dir, "web-audit.jsonl")
	audit, err := os.OpenFile(auditPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer audit.Close()
	c := &console{client: client, grants: grants, audit: &auditFile{file: audit}, ctx: ctx, active: make(chan struct{}, 1)}
	handler := c.handler()
	call := func(method, path, token, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != want {
			t.Fatalf("%s %s status %d: %s", method, path, recorder.Code, recorder.Body.String())
		}
		return recorder
	}
	call("GET", "/", "", "", 200)
	call("GET", "/console.js", "", "", 200)
	call("GET", "/api/projects", "", "", 401)
	names := call("GET", "/api/projects", viewerToken, "", 200).Body.String()
	if !strings.Contains(names, "Approved project") || strings.Contains(names, "Unlisted project") ||
		strings.Contains(names, "fixture-credential") {
		t.Fatal("project response did not enforce its grant")
	}
	route := "/api/projects/" + strconv.FormatInt(allowed, 10) + "/runs"
	call("GET", "/api/projects/"+strconv.FormatInt(private, 10)+"/runs", viewerToken, "", 404)
	call("GET", "/api/runs/"+strconv.FormatInt(privateRun, 10), viewerToken, "", 404)
	call("POST", route, viewerToken, `{"check_mode":true}`, 403)
	call("POST", route, operatorToken, `{"check_mode":true,"command":"ignored"}`, 400)
	response := call("POST", route, operatorToken, `{"check_mode":true}`, 202)
	var started struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &started); err != nil || started.ID == 0 {
		t.Fatalf("invalid run: %v", err)
	}
	select {
	case c.active <- struct{}{}:
		<-c.active
	case <-time.After(5 * time.Second):
		t.Fatal("run did not finish")
	}
	viewPath := "/api/runs/" + strconv.FormatInt(started.ID, 10)
	call("GET", viewPath, "", "", 401)
	viewResponse := call("GET", viewPath, viewerToken, "", 200)
	var view sdk.ExecutionView
	if err := json.Unmarshal(viewResponse.Body.Bytes(), &view); err != nil || view.ID != started.ID ||
		view.Project != "Approved project" || len(view.Hosts) != 1 || view.Log == "" || view.Partial ||
		strings.Contains(viewResponse.Body.String(), "fixture-credential") {
		t.Fatalf("invalid execution details response: %v", err)
	}
	report := call("GET", viewPath+"/report", viewerToken, "", 200)
	if !strings.Contains(report.Body.String(), "Check mode") || !strings.Contains(report.Body.String(), "执行日志") ||
		strings.Contains(report.Body.String(), "fixture-credential") {
		t.Fatal("invalid HTML report")
	}
	log, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(log)), "\n")
	expected := []string{"run_requested", "run_started", "run_finished", "download_report"}
	if len(lines) != len(expected) {
		t.Fatalf("expected ordered audit entries, got %d", len(lines))
	}
	for i, line := range lines {
		var event auditEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil || event.Action != expected[i] || event.Project != allowed {
			t.Fatalf("incorrect audit event %d: %v", i, err)
		}
	}
	for _, secret := range []string{viewerToken, operatorToken, "fixture-credential"} {
		if strings.Contains(string(log), secret) {
			t.Fatal("audit contains a credential")
		}
	}
	if err := audit.Close(); err != nil {
		t.Fatal(err)
	}
	call("POST", route, operatorToken, `{"check_mode":true}`, 503)
	if err := run(ctx, dir, path, "0.0.0.0:0", "", ""); err == nil {
		t.Fatal("a plaintext non-loopback service was accepted")
	}
}
