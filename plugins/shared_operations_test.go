package plugins

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestServiceOperationBoundaries(t *testing.T) {
	for _, p := range []plugin.Plugin{&ServicePlugin{}, &SystemdPlugin{}} {
		t.Run(p.Name(), func(t *testing.T) {
			conn, commands := newMockSSHServer(t, func(cmd string) (string, string, int) {
				switch {
				case strings.Contains(cmd, "is-active"):
					return "inactive\n", "", 3
				case strings.Contains(cmd, "is-enabled"):
					return "disabled\n", "", 1
				}
				return "", "", 0
			})
			args := map[string]interface{}{"name": "demo", "enabled": true, "state": "started", "daemon_reload": true, "_become_enabled": true}
			result, err := p.Execute(context.Background(), conn, args)
			assertQueryRegressionResult(t, result, err, plugin.StatusChanged, "")
			probes := []string{"LC_ALL=C systemctl is-active -- 'demo'", "LC_ALL=C systemctl is-enabled -- 'demo'"}
			if p.Name() == "service" {
				write := plugin.WrapWithBecome("systemctl start -- 'demo' && systemctl enable -- 'demo'", plugin.GetBecomeConfigFromArgs(args))
				if !slices.Equal(*commands, append(probes, write)) {
					t.Fatalf("service commands %v", *commands)
				}
			} else {
				want := append([]string{"systemctl daemon-reload"}, probes...)
				want = append(want, "systemctl start -- 'demo'", "systemctl enable -- 'demo'")
				if !slices.Equal(*commands, want) {
					t.Fatalf("systemd commands %v", *commands)
				}
			}
		})
	}
}

func TestSystemdValidateBeforeReload(t *testing.T) {
	p := &SystemdPlugin{}
	for _, args := range []map[string]interface{}{
		{"name": "demo", "daemon_reload": true, "state": "bad"},
		{"name": "demo", "daemon_reload": true, "enabled": 42},
		{"name": "demo", "daemon_reload": "unexpected"},
		{"daemon_reload": true, "state": "started"},
	} {
		if p.Validate(args) == nil {
			t.Fatalf("accepted %v", args)
		}
		result, err := p.Execute(context.Background(), nil, args)
		if err == nil || result.Status != plugin.StatusFailed {
			t.Fatalf("args %v: %+v %v", args, result, err)
		}
	}
	if err := p.Validate(map[string]interface{}{"name": "demo", "enabled": "{{ flag }}", "state": "{{ state }}", "daemon_reload": "{{ reload }}"}); err != nil {
		t.Fatal(err)
	}
	conn, commands := newMockSSHServer(t, func(string) (string, string, int) { return "", "", 0 })
	result, err := p.Execute(context.Background(), conn, map[string]interface{}{"daemon_reload": true})
	assertQueryRegressionResult(t, result, err, plugin.StatusChanged, "")
	if !slices.Equal(*commands, []string{"systemctl daemon-reload"}) {
		t.Fatal(*commands)
	}
}

func TestPackageRefreshAndBecome(t *testing.T) {
	for _, p := range []plugin.Plugin{&AptPlugin{}, &YumPlugin{}, &DNFPlugin{}} {
		t.Run(p.Name(), func(t *testing.T) {
			conn, commands := newMockSSHServer(t, func(cmd string) (string, string, int) {
				if strings.Contains(cmd, "dpkg -s") {
					return "Status: install ok installed", "", 0
				}
				if strings.Contains(cmd, "rpm -q") {
					return "demo-1", "", 0
				}
				return "", "write denied", 7
			})
			args := map[string]interface{}{"name": "demo", "state": "absent", "update_cache": true, "_become_enabled": true}
			result, err := p.Execute(withCheckMode(context.Background(), true), conn, args)
			assertQueryRegressionResult(t, result, err, plugin.StatusChanged, "")
			if len(*commands) != 1 {
				t.Fatal(*commands)
			}
			result, err = p.Execute(context.Background(), conn, args)
			assertQueryRegressionResult(t, result, err, plugin.StatusFailed, "write denied")
			if !hasRemoteExitStatus(err, 7) {
				t.Fatal(err)
			}
			cmd := "apt-get update && apt-get remove -y -- 'demo'"
			if p.Name() != "apt" {
				cmd = "fleetkite_pkg_manager=yum; if command -v dnf >/dev/null 2>&1; then fleetkite_pkg_manager=dnf; fi; $fleetkite_pkg_manager makecache && $fleetkite_pkg_manager remove -y -- 'demo'"
			}
			if len(*commands) != 3 || (*commands)[2] != plugin.WrapWithBecome(cmd, plugin.GetBecomeConfigFromArgs(args)) {
				t.Fatal(*commands)
			}
		})
	}
}

func TestGitFailedProbeDoesNotClone(t *testing.T) {
	for _, code := range []int{0, 1, 127} {
		conn, commands := newMockSSHServer(t, func(string) (string, string, int) { return "unexpected output", "", code })
		result, err := (&GitPlugin{}).Execute(context.Background(), conn, map[string]interface{}{"repo": "origin", "dest": "demo"})
		assertQueryRegressionResult(t, result, err, plugin.StatusFailed, "destination probe")
		if len(*commands) != 1 {
			t.Fatal(*commands)
		}
	}
}

func TestRemoteCommandOutput(t *testing.T) {
	conn, _ := newMockSSHServer(t, func(string) (string, string, int) { return "  demo\n", "", 3 })
	raw, err := runRemote(conn, "raw")
	if raw != "  demo\n" || !hasRemoteExitStatus(err, 3) {
		t.Fatalf("%q %v", raw, err)
	}
	trimmed, err := queryRemote(conn, "query")
	if trimmed != "demo" || !hasRemoteExitStatus(err, 3) {
		t.Fatalf("%q %v", trimmed, err)
	}
}

func TestGitProbeFallbacks(t *testing.T) {
	for _, tc := range []struct {
		version     string
		expectedRef string
	}{
		{"HEAD", "refs/remotes/origin/HEAD"},
		{"v1", "v1"},
	} {
		t.Run(tc.version, func(t *testing.T) {
			conn, commands := newMockSSHServer(t, func(cmd string) (string, string, int) {
				switch {
				case strings.HasPrefix(cmd, "test -d "), strings.Contains(cmd, "git symbolic-ref"), strings.Contains(cmd, "git show-ref"):
					return "", "", 1
				case strings.HasPrefix(cmd, "git clone -- "):
					return "", "", 0
				case strings.Contains(cmd, "git rev-parse"):
					return "abcd\n", "", 0
				default:
					return "", "unexpected command", 2
				}
			})
			result, err := (&GitPlugin{}).Execute(context.Background(), conn, map[string]interface{}{
				"repo": "origin", "dest": "demo", "version": tc.version,
			})
			assertQueryRegressionResult(t, result, err, plugin.StatusChanged, "")
			if len(*commands) != 5 || !strings.Contains((*commands)[3], "'"+tc.expectedRef+"^{commit}'") {
				t.Fatal(*commands)
			}
		})
	}
}
