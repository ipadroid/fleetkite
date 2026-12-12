package plugins

import (
	"context"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestContainerRejectsInvalidArgumentsBeforeSSH(t *testing.T) {
	for _, p := range []plugin.Plugin{&DockerPlugin{}, &PodmanPlugin{}} {
		t.Run(p.Name(), func(t *testing.T) {
			conn, commands := newMockSSHServer(t, func(string) (string, string, int) { return "", "", 0 })
			for _, tc := range []struct {
				label string
				args  map[string]interface{}
			}{
				{"missing name", map[string]interface{}{"image": "alpine"}},
				{"missing image", map[string]interface{}{"name": "demo"}},
				{"blank image", map[string]interface{}{"name": "demo", "image": " "}},
				{"nonstring image", map[string]interface{}{"name": "demo", "image": true}},
				{"unknown state", map[string]interface{}{"name": "demo", "state": "restart"}},
				{"nonstring state", map[string]interface{}{"name": "demo", "state": false}},
				{"scalar ports", map[string]interface{}{"name": "demo", "image": "alpine", "ports": "80:80"}},
				{"mixed ports", map[string]interface{}{"name": "demo", "image": "alpine", "ports": []interface{}{"80:80", 42}}},
				{"scalar env", map[string]interface{}{"name": "demo", "state": "stopped", "env": true}},
				{"nested env", map[string]interface{}{"name": "demo", "image": "alpine", "env": map[string]interface{}{"TEST": []string{"x"}}}},
			} {
				t.Run(tc.label, func(t *testing.T) {
					if err := p.Validate(tc.args); err == nil {
						t.Fatal("Validate accepted invalid arguments")
					}
					result, err := p.Execute(context.Background(), conn, tc.args)
					if err == nil || result.Status != plugin.StatusFailed {
						t.Fatalf("Execute = %+v, %v; want failed result and error", result, err)
					}
				})
			}
			if len(*commands) != 0 {
				t.Fatalf("invalid arguments generated SSH commands: %v", *commands)
			}
			if err := p.Validate(map[string]interface{}{
				"name": "{{ name }}", "image": "{{ image }}", "state": "{{ state }}",
				"ports": "{{ ports }}", "env": "{{ env }}",
			}); err != nil {
				t.Fatalf("Validate rejected templated arguments: %v", err)
			}
		})
	}
}

func TestContainerInspectAndRecreateRegression(t *testing.T) {
	for _, engine := range []struct {
		p       plugin.Plugin
		missing string
		code    int
	}{
		{&DockerPlugin{}, "Error: No such container: demo", 1},
		{&PodmanPlugin{}, "Error: no such container demo", 125},
	} {
		t.Run(engine.p.Name(), func(t *testing.T) {
			for _, tc := range []struct {
				label, state, stdout, stderr, mutation, errorText string
				code                                              int
				status                                            string
			}{
				{label: "missing absent", state: "absent", stderr: engine.missing, code: engine.code, status: plugin.StatusOk},
				{label: "missing started", state: "started", stderr: engine.missing, code: engine.code, mutation: " run ", status: plugin.StatusChanged},
				{label: "unavailable engine", state: "absent", stderr: "permission denied", code: engine.code, status: plugin.StatusFailed, errorText: "inspect failed"},
				{label: "mixed error", state: "started", stderr: engine.missing + "\npermission denied", code: engine.code, status: plugin.StatusFailed, errorText: "inspect failed"},
				{label: "malformed inspect", state: "stopped", stdout: "unknown:alpine", status: plugin.StatusFailed, errorText: "unexpected container inspect output"},
				{label: "multiple results", state: "absent", stdout: "false:alpine\nfalse:alpine", status: plugin.StatusFailed, errorText: "unexpected container inspect output"},
				{label: "empty inspected image", state: "absent", stdout: "false:", status: plugin.StatusFailed, errorText: "unexpected container inspect output"},
				{label: "matching running image", state: "started", stdout: "true:registry:5000/alpine:3\n", status: plugin.StatusOk},
				{label: "matching stopped image", state: "started", stdout: "false:registry:5000/alpine:3", mutation: " start ", status: plugin.StatusChanged},
				{label: "stopped without image", state: "stopped", stdout: "true:alpine", mutation: " stop ", status: plugin.StatusChanged},
				{label: "recreate removal fails", state: "started", stdout: "true:busybox", mutation: " rm ", status: plugin.StatusFailed, errorText: "failed to remove before recreating"},
			} {
				t.Run(tc.label, func(t *testing.T) {
					conn, commands := newMockSSHServer(t, func(cmd string) (string, string, int) {
						switch {
						case strings.Contains(cmd, "container inspect"):
							return tc.stdout, tc.stderr, tc.code
						case strings.Contains(cmd, " rm "):
							return "", "removal denied", 1
						default:
							return "", "", 0
						}
					})
					args := map[string]interface{}{"name": "demo", "state": tc.state}
					if tc.state == "started" {
						args["image"] = "registry:5000/alpine:3"
					}
					result, err := engine.p.Execute(context.Background(), conn, args)
					assertQueryRegressionResult(t, result, err, tc.status, tc.errorText)
					if tc.mutation == "" {
						if len(*commands) != 1 {
							t.Fatalf("expected only inspect, got %v", *commands)
						}
					} else if len(*commands) != 2 || !strings.Contains((*commands)[1], tc.mutation) {
						t.Fatalf("expected inspect followed by %q, got %v", tc.mutation, *commands)
					}
				})
			}
		})
	}
}

func TestContainerRecreateWithResolvedArguments(t *testing.T) {
	conn, commands := newMockSSHServer(t, func(cmd string) (string, string, int) {
		if strings.Contains(cmd, "container inspect") {
			return "true:alpine:3", "", 0
		}
		return "", "", 0
	})
	result, err := (&DockerPlugin{}).Execute(context.Background(), conn, map[string]interface{}{
		"name":  "demo",
		"image": "alpine:4",
		"ports": []interface{}{"127.0.0.1:8080:80"},
		"env":   map[string]interface{}{"TIMEOUT": 30},
	})
	assertQueryRegressionResult(t, result, err, plugin.StatusChanged, "")
	if len(*commands) != 3 || !strings.Contains((*commands)[1], " rm ") ||
		(*commands)[2] != "docker run -d --name 'demo' -p '127.0.0.1:8080:80' -e 'TIMEOUT'='30' -- 'alpine:4'" {
		t.Fatalf("expected inspect, remove, and run with resolved arguments, got %v", *commands)
	}
}
