package executor

import (
	"context"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func newManageTestHost(conn plugin.ServerConnection, check bool) *extensionHost {
	return &extensionHost{
		conn:     conn,
		roots:    map[string]string{"app": "/srv/app"},
		security: &config.TransferSecurityConfig{AllowedDirectories: []string{"/srv/app"}},
		check:    check,
	}
}

func manageTestRequest(method string) extension.FileRequest {
	req := extension.FileRequest{Root: "app", Path: "item"}
	if method == "symlink" {
		req.Target = "target.conf"
	}
	return req
}

func TestExtensionManageFileReceiptsAndOutcomes(t *testing.T) {
	for _, method := range []string{"mkdir", "absent", "symlink"} {
		for _, tc := range []struct {
			name, reply   string
			check, preset bool
			status        extension.OperationStatus
		}{
			{"changed", "changed\n", false, false, extension.OperationApplied},
			{"unchanged", "unchanged\n", false, false, extension.OperationUnchanged},
			{"retain earlier uncertainty", "changed\n", false, true, extension.OperationApplied},
			{"no change after lost reply", "unchanged\n", false, true, extension.OperationUnchanged},
			{"preview", "changed\n", true, false, extension.OperationWouldChange},
			{"invalid preview", "bad\n", true, false, ""},
			{"remote failure", "", false, false, ""},
			{"empty", "", false, false, ""},
			{"incomplete", "changed", false, false, ""},
			{"incomplete unchanged", "unchanged", false, false, ""},
			{"unexpected", "ok\n", false, false, ""},
			{"extra", "changed\nextra\n", false, false, ""},
		} {
			t.Run(method+"/"+tc.name, func(t *testing.T) {
				conn, _ := newStubDirectorySSH(t, func(cmd string, _ []byte) stubDirectoryExecResult {
					if strings.Contains(cmd, "'stat'") {
						if method == "symlink" {
							return stubDirectoryExecResult{stdout: "file 12\n"}
						}
						return stubDirectoryExecResult{stdout: "missing 0\n"}
					}
					op := "manage"
					if method == "symlink" {
						op = "link"
					}
					if tc.check {
						op = "preview"
						if method == "symlink" {
							op = "preview-link"
						}
					}
					if !strings.Contains(cmd, "'"+op+"'") {
						t.Errorf("expected %s", op)
					}
					if tc.name == "remote failure" {
						return stubDirectoryExecResult{status: 1}
					}
					return stubDirectoryExecResult{stdout: tc.reply}
				})
				host := newManageTestHost(conn, tc.check)
				host.writes.Unconfirmed = tc.preset
				got, err := host.ManageFile(t.Context(), method, manageTestRequest(method))
				fail := tc.status == ""
				want := plugin.WriteOutcome{Applied: tc.status == extension.OperationApplied, Unconfirmed: tc.preset || (fail && !tc.check)}
				if (err != nil) != fail || host.writes != want || host.changed != (want.Applied || tc.status == extension.OperationWouldChange) {
					t.Fatalf("err=%v writes=%+v changed=%v", err, host.writes, host.changed)
				}
				if fail {
					if len(host.operations) != 0 || (tc.name != "remote failure" && !strings.Contains(err.Error(), "invalid privileged file change receipt")) {
						t.Fatalf("err=%v ops=%v", err, host.operations)
					}
				} else if got.Capability != "fs."+method || got.Status != tc.status || len(host.operations) != 1 || host.operations[0] != got {
					t.Fatalf("outcome=%+v ops=%v", got, host.operations)
				}
			})
		}
		t.Run(method+"/before_dispatch", func(t *testing.T) {
			host := newManageTestHost(&stubDirectoryConn{}, false)
			if _, err := host.ManageFile(t.Context(), method, manageTestRequest(method)); err == nil || host.writes != (plugin.WriteOutcome{}) {
				t.Fatalf("err=%v writes=%+v", err, host.writes)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			host.writes.Applied = true
			if _, err := host.ManageFile(ctx, method, manageTestRequest(method)); err != context.Canceled || host.writes != (plugin.WriteOutcome{Applied: true}) {
				t.Fatalf("err=%v writes=%+v", err, host.writes)
			}
		})
	}
}

func TestExtensionManageFileSymlinkPreWriteStatFailure(t *testing.T) {
	conn, commands := newStubDirectorySSH(t, func(cmd string, _ []byte) stubDirectoryExecResult {
		if strings.Contains(cmd, "'stat'") {
			return stubDirectoryExecResult{stderr: "stat failed", status: 1}
		}
		t.Errorf("unexpected mutation after stat failure: %s", cmd)
		return stubDirectoryExecResult{}
	})
	host := newManageTestHost(conn, false)
	if _, err := host.ManageFile(t.Context(), "symlink", manageTestRequest("symlink")); err == nil {
		t.Fatal("expected symlink stat failure")
	}
	if host.writes.Unconfirmed || host.writes.Applied || len(*commands) != 1 {
		t.Fatalf("unconfirmed=%v applied=%v commands=%d", host.writes.Unconfirmed, host.writes.Applied, len(*commands))
	}
}

func TestExtensionManageFileCheckModeUsesExistingContextFlag(t *testing.T) {
	conn, _ := newStubDirectorySSH(t, func(cmd string, _ []byte) stubDirectoryExecResult {
		if strings.Contains(cmd, "'manage'") {
			t.Errorf("unexpected manage when context is check mode: %s", cmd)
		}
		return stubDirectoryExecResult{stdout: "unchanged\n"}
	})
	ctx := context.WithValue(t.Context(), plugin.ContextKeyCheckMode, true)
	host := newManageTestHost(conn, true)
	outcome, err := host.ManageFile(ctx, "mkdir", manageTestRequest("mkdir"))
	if err != nil || outcome.Status != extension.OperationUnchanged || host.writes.Unconfirmed || host.writes.Applied {
		t.Fatalf("outcome=%+v err=%v unconfirmed=%v applied=%v", outcome, err, host.writes.Unconfirmed, host.writes.Applied)
	}
}
