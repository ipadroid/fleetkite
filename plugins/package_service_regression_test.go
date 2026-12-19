package plugins

import (
	"context"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func assertQueryRegressionResult(t *testing.T, result plugin.Result, err error, status, errorText string) {
	t.Helper()
	if result.Status != status {
		t.Fatalf("Execute = %+v, %v; want status %s", result, err, status)
	}
	if errorText == "" && err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if errorText != "" && (err == nil || !strings.Contains(err.Error(), errorText)) {
		t.Fatalf("error = %v; want %q", err, errorText)
	}
}

func TestPackageStateAndQueryRegression(t *testing.T) {
	for _, manager := range []struct {
		p                         plugin.WriteAwarePlugin
		query, installed, missing string
		install, remove           string
	}{
		{&AptPlugin{}, "dpkg -s --", "Package: demo\nStatus: install ok installed\n",
			"dpkg-query: package 'demo' is not installed and no information is available\nUse dpkg --info (= dpkg-deb --info) to examine archive files.",
			"apt-get install", "apt-get remove"},
		{&YumPlugin{}, "rpm -q --", "demo-1.0", "package demo is not installed", "manager install", "manager remove"},
		{&DNFPlugin{}, "rpm -q --", "demo-1.0", "package demo is not installed", "manager install", "manager remove"},
	} {
		t.Run(manager.p.Name(), func(t *testing.T) {
			for _, tc := range []struct {
				label, stdout, stderr, mutation, status, errorText string
				state                                              interface{}
				code                                               int
			}{
				{label: "invalid state", state: "unknown", status: plugin.StatusFailed, errorText: "invalid"},
				{label: "nonstring state", state: false, status: plugin.StatusFailed, errorText: "must be a string"},
				{label: "installed present", state: "present", stdout: manager.installed, status: plugin.StatusOk},
				{label: "installed absent", state: "absent", stdout: manager.installed, mutation: manager.remove, status: plugin.StatusChanged},
				{label: "missing present", state: "present", stderr: manager.missing, code: 1, mutation: manager.install, status: plugin.StatusChanged},
				{label: "missing absent", state: "absent", stdout: manager.missing, code: 1, status: plugin.StatusOk},
				{label: "database error present", state: "present", stderr: "package database is unreadable", code: 1, status: plugin.StatusFailed, errorText: "query failed"},
				{label: "database error absent", state: "absent", stderr: "dpkg-query: package database is unreadable", code: 1, status: plugin.StatusFailed, errorText: "query failed"},
				{label: "mixed error", state: "present", stderr: manager.missing + "\ndatabase is unreadable", code: 1, status: plugin.StatusFailed, errorText: "query failed"},
				{label: "command not found", state: "absent", stderr: "command not found", code: 127, status: plugin.StatusFailed, errorText: "query failed"},
			} {
				t.Run(tc.label, func(t *testing.T) {
					conn, commands := newMockSSHServer(t, func(cmd string) (string, string, int) {
						if strings.Contains(cmd, manager.query) {
							return tc.stdout, tc.stderr, tc.code
						}
						return "", "", 0
					})
					args := map[string]interface{}{"name": "demo", "state": tc.state, "update_cache": true}
					result, writes, err := manager.p.ExecuteWithWriteOutcome(context.Background(), conn, args)
					assertQueryRegressionResult(t, result, err, tc.status, tc.errorText)
					if writes != (plugin.WriteOutcome{Applied: tc.mutation != ""}) {
						t.Fatalf("writes = %+v", writes)
					}
					switch tc.label {
					case "invalid state", "nonstring state":
						if err := manager.p.Validate(args); err == nil || len(*commands) != 0 {
							t.Fatalf("expected validation failure before SSH, got %v and %v", err, *commands)
						}
					default:
						wantCommands := 1
						if tc.mutation != "" {
							wantCommands++
						}
						if len(*commands) != wantCommands || !strings.Contains((*commands)[0], manager.query) ||
							(tc.mutation != "" && !strings.Contains((*commands)[1], tc.mutation)) {
							t.Fatalf("unexpected commands: %v", *commands)
						}
					}
				})
			}
			if err := manager.p.Validate(map[string]interface{}{
				"name": "{{ package_name }}", "state": "{{ package_state }}", "update_cache": "{{ refresh }}",
			}); err != nil {
				t.Fatalf("Validate rejected templated arguments: %v", err)
			}
		})
	}
}

func TestAptInstallsLocalDeb(t *testing.T) {
	conn, commands := newMockSSHServer(t, func(string) (string, string, int) { return "", "", 0 })
	result, err := (&AptPlugin{}).Execute(context.Background(), conn, map[string]interface{}{"name": "/tmp/fixture.deb"})
	assertQueryRegressionResult(t, result, err, plugin.StatusChanged, "")
	if len(*commands) != 1 || (*commands)[0] != "apt-get install -y -- '/tmp/fixture.deb'" {
		t.Fatalf("unexpected commands for local package: %v", *commands)
	}
}

func TestServiceQueryRegression(t *testing.T) {
	for _, p := range []plugin.Plugin{&ServicePlugin{}, &SystemdPlugin{}} {
		t.Run(p.Name(), func(t *testing.T) {
			testServiceQueries(t, p)
		})
	}
}

func testServiceQueries(t *testing.T, p plugin.Plugin) {
	for _, tc := range []struct {
		label, state, active, enabled, mutation, status, errorText string
		wantEnabled                                                string
		activeCode, enabledCode                                    int
	}{
		{label: "inactive start", state: "started", active: "inactive", activeCode: 3, mutation: "systemctl start", status: plugin.StatusChanged},
		{label: "inactive stop", state: "stopped", active: "inactive", activeCode: 3, status: plugin.StatusOk},
		{label: "missing unit", state: "started", active: "inactive", activeCode: 4, status: plugin.StatusFailed, errorText: "service unit not found"},
		{label: "bus error start", state: "started", active: "Failed to connect to bus", activeCode: 1, status: plugin.StatusFailed, errorText: "is-active failed"},
		{label: "bus error stop", state: "stopped", active: "Failed to connect to bus", activeCode: 1, status: plugin.StatusFailed, errorText: "is-active failed"},
		{label: "unexpected success output", state: "started", active: "unknown status", status: plugin.StatusFailed, errorText: "unexpected systemctl"},
		{label: "disabled enable", wantEnabled: "true", enabled: "disabled", enabledCode: 1, mutation: "systemctl enable", status: plugin.StatusChanged},
		{label: "disabled disable", wantEnabled: "false", enabled: "disabled", enabledCode: 1, status: plugin.StatusOk},
		{label: "enabled disable", wantEnabled: "false", enabled: "enabled", mutation: "systemctl disable", status: plugin.StatusChanged},
		{label: "missing enable", wantEnabled: "true", enabled: "not-found", enabledCode: 1, status: plugin.StatusFailed, errorText: "service unit not found"},
		{label: "failed enable after inactive", state: "started", active: "inactive", activeCode: 3, wantEnabled: "true", enabled: "Access denied", enabledCode: 1, status: plugin.StatusFailed, errorText: "is-enabled failed"},
		{label: "failed disable", wantEnabled: "false", enabled: "Access denied", enabledCode: 1, status: plugin.StatusFailed, errorText: "is-enabled failed"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			conn, commands := newMockSSHServer(t, func(cmd string) (string, string, int) {
				switch {
				case strings.Contains(cmd, "is-active"):
					return tc.active, "", tc.activeCode
				case strings.Contains(cmd, "is-enabled"):
					return tc.enabled, "", tc.enabledCode
				default:
					return "", "", 0
				}
			})
			args := map[string]interface{}{"name": "demo", "state": tc.state}
			var wantCommands []string
			if tc.state != "" {
				wantCommands = append(wantCommands, "systemctl is-active")
			}
			if tc.wantEnabled != "" {
				args["enabled"] = tc.wantEnabled
				wantCommands = append(wantCommands, "systemctl is-enabled")
			}
			if tc.mutation != "" {
				wantCommands = append(wantCommands, tc.mutation)
			}
			result, err := p.Execute(context.Background(), conn, args)
			assertQueryRegressionResult(t, result, err, tc.status, tc.errorText)
			if len(*commands) != len(wantCommands) {
				t.Fatalf("commands = %v, want %v", *commands, wantCommands)
			}
			for i, expected := range wantCommands {
				if !strings.Contains((*commands)[i], expected) {
					t.Fatalf("commands = %v, want %v", *commands, wantCommands)
				}
			}
		})
	}
}

func TestQuerySessionFailureStopsPlugin(t *testing.T) {
	t.Setenv("FLEETKITE_DATA_DIR", t.TempDir())
	conn, commands := newMockSSHServer(t, func(string) (string, string, int) { return "", "", 0 })
	if err := conn.GetClient().Close(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []plugin.Plugin{&DockerPlugin{}, &PodmanPlugin{}, &AptPlugin{}, &YumPlugin{}, &DNFPlugin{}, &ServicePlugin{}, &SystemdPlugin{}} {
		t.Run(p.Name(), func(t *testing.T) {
			args := map[string]interface{}{"name": "demo"}
			expectedError := "failed to create session"
			switch p.Name() {
			case "docker", "podman":
				args["image"] = "alpine"
				expectedError = "inspect failed"
			case "service", "systemd":
				args["state"] = "started"
			}
			result, err := p.Execute(context.Background(), conn, args)
			assertQueryRegressionResult(t, result, err, plugin.StatusFailed, expectedError)
		})
	}
	if len(*commands) != 0 {
		t.Fatalf("closed connection executed commands: %v", *commands)
	}
}

func TestPackageMutationDispatch(t *testing.T) {
	for _, p := range []plugin.WriteAwarePlugin{&AptPlugin{}, &DNFPlugin{}, &YumPlugin{}} {
		t.Run(p.Name(), func(t *testing.T) {
			for _, tc := range []struct {
				name               string
				check, failSession bool
				exit               int
			}{
				{"preview", true, false, 0},
				{"session-failed", false, true, 0},
				{"nonzero-after-refresh", false, false, 1},
				{"lost-reply", false, false, -1},
			} {
				t.Run(tc.name, func(t *testing.T) {
					conn, commands := newMockSSHServer(t, func(cmd string) (string, string, int) {
						if strings.Contains(cmd, "dpkg -s") {
							return "Status: install ok installed", "", 0
						}
						if strings.Contains(cmd, "rpm -q") {
							return "demo-1.0", "", 0
						}
						return "", "", tc.exit
					})
					if tc.failSession {
						conn = &failNthSessionConn{ServerConnection: conn, failAt: 2}
					}
					res, writes, err := p.ExecuteWithWriteOutcome(withCheckMode(t.Context(), tc.check), conn, map[string]any{"name": "demo", "state": "absent", "update_cache": true})
					dispatched := !tc.check && !tc.failSession
					if writes != (plugin.WriteOutcome{Unconfirmed: dispatched}) || (err == nil) != tc.check || (res.Status == plugin.StatusChanged) != tc.check || (len(*commands) == 2) != dispatched {
						t.Fatalf("result=%+v writes=%+v err=%v commands=%v", res, writes, err, *commands)
					}
				})
			}
		})
	}
}
