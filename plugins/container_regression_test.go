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
	t.Setenv("FLEETKITE_DATA_DIR", t.TempDir())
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
			} {
				t.Run(tc.label, func(t *testing.T) {
					conn, commands := newMockSSHServer(t, func(cmd string) (string, string, int) {
						switch {
						case strings.Contains(cmd, "container inspect"):
							return tc.stdout, tc.stderr, tc.code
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

func TestContainerReplacement(t *testing.T) {
	t.Setenv("FLEETKITE_DATA_DIR", t.TempDir())
	old, next := strings.Repeat("a", 64), strings.Repeat("b", 64)
	for _, p := range []plugin.Plugin{&DockerPlugin{}, &PodmanPlugin{}} {
		t.Run(p.Name(), func(t *testing.T) {
			for _, tc := range []struct {
				label, state, fail, reason, steps string
			}{
				{"commit", "running", "", "", "inspect snapshot create recheck backup stop promote start verify commit"},
				{"auto remove", "auto", "", "cannot safely", "inspect snapshot"},
				{"paused", "paused", "", "cannot replace", "inspect snapshot"},
				{"pull failed", "running", "create", "create replacement", "inspect snapshot create"},
				{"unknown candidate", "running", "badID", "invalid replacement ID", "inspect snapshot create"},
				{"concurrent change", "running", "changed", "original changed", "inspect snapshot create recheck discard"},
				{"backup failed", "running", "backup", "rename original", "inspect snapshot create recheck backup discard"},
				{"stop failed", "running", "stop", "stop original", "inspect snapshot create recheck backup stop discard restore restart check"},
				{"name conflict", "running", "promote restore", "rollback rename", "inspect snapshot create recheck backup stop promote discard restore"},
				{"start failed", "running", "start", "original container restored", "inspect snapshot create recheck backup stop promote start discard restore restart check"},
				{"previously stopped", "exited", "start", "original container restored", "inspect snapshot create recheck backup promote start discard restore"},
				{"unhealthy", "running", "unhealthy", "is unhealthy", "inspect snapshot create recheck backup stop promote start verify discard restore restart check"},
				{"early exit", "running", "exited", "verify replacement", "inspect snapshot create recheck backup stop promote start verify discard restore restart check"},
				{"rollback failed", "running", "start restart", "rollback start", "inspect snapshot create recheck backup stop promote start discard restore restart"},
				{"cleanup failed", "running", "start discard restore", "remove replacement", "inspect snapshot create recheck backup stop promote start discard restore"},
				{"commit cleanup failed", "running", "commit", "replacement running", "inspect snapshot create recheck backup stop promote start verify commit"},
			} {
				t.Run(tc.label, func(t *testing.T) {
					commands := map[string]string{
						"stop -- '" + old + "'": "stop", "rename -- '" + next + "' 'demo'": "promote",
						"start -- '" + next + "'": "start", "rm -- '" + old + "'": "commit",
						"rm -f -- '" + next + "'": "discard", "rename -- '" + old + "' 'demo'": "restore",
						"start -- '" + old + "'": "restart",
					}
					var steps []string
					conn, recorded := newMockSSHServer(t, func(raw string) (string, string, int) {
						cmd := strings.TrimPrefix(raw, p.Name()+" ")
						step, out := commands[cmd], ""
						switch {
						case strings.Contains(cmd, "{{.State.Running}}"):
							step, out = "inspect", "true:alpine:3"
							if tc.state == "exited" {
								out = "false:alpine:3"
							}
						case strings.Contains(cmd, "AutoRemove"):
							step, out = "snapshot", old+":/demo:false:"+tc.state+":alpine:3"
							if len(steps) > 1 {
								step = "recheck"
								if tc.fail == "changed" {
									out = strings.Repeat("c", 64) + ":/demo:false:running:alpine:3"
								}
							}
							if tc.state == "auto" {
								out = old + ":/demo:true:running:alpine:3"
							}
						case strings.HasPrefix(cmd, "create --name 'fk-new-") && strings.HasSuffix(cmd, "' -p '127.0.0.1:8080:80' -e 'TIMEOUT'='30' -- 'alpine:4'"):
							step, out = "create", next+"\n"
							if tc.fail == "badID" {
								out = old
							}
						case strings.HasPrefix(cmd, "rename -- '"+old+"' 'fk-old-"):
							step = "backup"
						case strings.HasPrefix(cmd, "container inspect ") && strings.HasSuffix(cmd, "'"+next+"'"):
							step, out = "verify", "\"demo\"\n"+`{"Status":"running","Health":{"Status":"healthy"}}`
							if tc.fail == "unhealthy" {
								out = strings.Replace(out, "healthy", "unhealthy", 1)
							}
							if tc.fail == "exited" {
								out = strings.Replace(out, "running", "exited", 1)
							}
						case strings.HasPrefix(cmd, "container inspect ") && strings.HasSuffix(cmd, "'"+old+"'"):
							step, out = "check", "/demo:running"
						}
						steps = append(steps, step)
						if step == "" || strings.Contains(" "+tc.fail+" ", " "+step+" ") {
							return "", step + " denied", 1
						}
						return out, "", 0
					})
					result, err := p.Execute(context.Background(), conn, map[string]interface{}{
						"name": "demo", "image": "alpine:4", "ports": []interface{}{"127.0.0.1:8080:80"}, "env": map[string]interface{}{"TIMEOUT": 30},
					})
					if strings.Join(steps, " ") != tc.steps {
						t.Fatalf("steps %v; want %s; commands %v", steps, tc.steps, *recorded)
					}
					status := plugin.StatusChanged
					if tc.reason != "" {
						status = plugin.StatusFailed
					}
					assertQueryRegressionResult(t, result, err, status, tc.reason)
					for _, step := range strings.Fields(tc.fail) {
						if step != "changed" && step != "badID" && step != "exited" && step != "unhealthy" && !strings.Contains(err.Error(), step+" denied") {
							t.Fatalf("lost %s error: %v", step, err)
						}
					}
				})
			}
		})
	}
}
