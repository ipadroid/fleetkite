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
	methods := []string{"mkdir", "absent", "symlink"}
	for _, method := range methods {
		t.Run(method+"/changed_and_unchanged", func(t *testing.T) {
			for _, tc := range []struct {
				name       string
				receipt    string
				wantStatus extension.OperationStatus
				wantChange bool
				presetLost bool
			}{
				{name: "changed", receipt: "changed\n", wantStatus: extension.OperationApplied, wantChange: true},
				{name: "unchanged", receipt: "unchanged\n", wantStatus: extension.OperationUnchanged},
				{name: "changed_keeps_unconfirmed", receipt: "changed\n", wantStatus: extension.OperationApplied, wantChange: true, presetLost: true},
				{name: "unchanged_keeps_unconfirmed", receipt: "unchanged\n", wantStatus: extension.OperationUnchanged, presetLost: true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					conn, _ := newStubDirectorySSH(t, func(cmd string, _ []byte) stubDirectoryExecResult {
						if strings.Contains(cmd, "'stat'") {
							return stubDirectoryExecResult{stdout: "file 12\n"}
						}
						return stubDirectoryExecResult{stdout: tc.receipt}
					})
					host := newManageTestHost(conn, false)
					host.writes.Unconfirmed = tc.presetLost
					outcome, err := host.ManageFile(t.Context(), method, manageTestRequest(method))
					if err != nil {
						t.Fatalf("ManageFile(%s) unexpected error: %v", method, err)
					}
					if outcome.Capability != "fs."+method || outcome.Status != tc.wantStatus {
						t.Fatalf("unexpected outcome: %+v", outcome)
					}
					if len(host.operations) != 1 || host.operations[0] != outcome {
						t.Fatalf("expected one recorded operation matching %+v, got %+v", outcome, host.operations)
					}
					if host.changed != tc.wantChange || host.writes.Applied != tc.wantChange {
						t.Fatalf("changed=%v applied=%v, want %v", host.changed, host.writes.Applied, tc.wantChange)
					}
					if host.writes.Unconfirmed != tc.presetLost {
						t.Fatalf("writeUnconfirmed=%v, want %v", host.writes.Unconfirmed, tc.presetLost)
					}
				})
			}
		})

		t.Run(method+"/malformed_receipt_marks_unconfirmed", func(t *testing.T) {
			for _, bad := range []string{"", "changed", "unchanged", "ok\n", "changed\nextra\n"} {
				conn, _ := newStubDirectorySSH(t, func(cmd string, _ []byte) stubDirectoryExecResult {
					if strings.Contains(cmd, "'stat'") {
						return stubDirectoryExecResult{stdout: "file 12\n"}
					}
					return stubDirectoryExecResult{stdout: bad}
				})
				host := newManageTestHost(conn, false)
				if _, err := host.ManageFile(t.Context(), method, manageTestRequest(method)); err == nil || !strings.Contains(err.Error(), "invalid privileged file change receipt") {
					t.Fatalf("receipt %q: expected invalid receipt error, got %v", bad, err)
				}
				if !host.writes.Unconfirmed || host.writes.Applied || len(host.operations) != 0 {
					t.Fatalf("receipt %q: unconfirmed=%v applied=%v ops=%d", bad, host.writes.Unconfirmed, host.writes.Applied, len(host.operations))
				}
			}
		})

		t.Run(method+"/dispatched_failure_marks_unconfirmed", func(t *testing.T) {
			conn, _ := newStubDirectorySSH(t, func(cmd string, _ []byte) stubDirectoryExecResult {
				if strings.Contains(cmd, "'stat'") {
					return stubDirectoryExecResult{stdout: "file 12\n"}
				}
				return stubDirectoryExecResult{stderr: "remote write error", status: 1}
			})
			host := newManageTestHost(conn, false)
			if _, err := host.ManageFile(t.Context(), method, manageTestRequest(method)); err == nil {
				t.Fatalf("expected dispatched failure for %s", method)
			}
			if !host.writes.Unconfirmed || host.writes.Applied || len(host.operations) != 0 {
				t.Fatalf("unconfirmed=%v applied=%v ops=%d", host.writes.Unconfirmed, host.writes.Applied, len(host.operations))
			}
		})

		t.Run(method+"/pre_dispatch_failure_does_not_mark_unconfirmed", func(t *testing.T) {
			// NewSession 失败（尚未派发）。
			host := newManageTestHost(&stubDirectoryConn{}, false)
			if _, err := host.ManageFile(t.Context(), method, manageTestRequest(method)); err == nil {
				t.Fatalf("expected session error for %s", method)
			}
			if host.writes.Unconfirmed || host.writes.Applied || len(host.operations) != 0 {
				t.Fatalf("unconfirmed=%v applied=%v ops=%d", host.writes.Unconfirmed, host.writes.Applied, len(host.operations))
			}

			// 派发前已取消的 context，且保留已有 writeUnconfirmed 标记。
			conn, commands := newStubDirectorySSH(t, func(string, []byte) stubDirectoryExecResult {
				t.Error("cancelled context must not dispatch remote command")
				return stubDirectoryExecResult{}
			})
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			host = newManageTestHost(conn, false)
			host.writes.Unconfirmed = true
			if _, err := host.ManageFile(ctx, method, manageTestRequest(method)); err == nil {
				t.Fatalf("expected context cancellation error for %s", method)
			}
			if len(*commands) != 0 || !host.writes.Unconfirmed {
				t.Fatalf("commands=%d unconfirmed=%v", len(*commands), host.writes.Unconfirmed)
			}
		})

		t.Run(method+"/check_mode_preview_and_errors", func(t *testing.T) {
			// 预览模式即使调用方未在 ctx 中设置 ContextKeyCheckMode，也必须发送 preview/preview-link。
			conn, commands := newStubDirectorySSH(t, func(cmd string, _ []byte) stubDirectoryExecResult {
				if strings.Contains(cmd, "'stat'") {
					return stubDirectoryExecResult{stdout: "missing 0\n"}
				}
				return stubDirectoryExecResult{stdout: "changed\n"}
			})
			// symlink 目标需要先通过 stat 校验为普通文件。
			if method == "symlink" {
				conn, commands = newStubDirectorySSH(t, func(cmd string, _ []byte) stubDirectoryExecResult {
					if strings.Contains(cmd, "'stat'") {
						return stubDirectoryExecResult{stdout: "file 12\n"}
					}
					return stubDirectoryExecResult{stdout: "changed\n"}
				})
			}
			host := newManageTestHost(conn, true)
			outcome, err := host.ManageFile(t.Context(), method, manageTestRequest(method))
			if err != nil {
				t.Fatalf("preview %s failed: %v", method, err)
			}
			if outcome.Status != extension.OperationWouldChange || host.writes.Applied || host.writes.Unconfirmed || len(host.operations) != 1 {
				t.Fatalf("outcome=%+v applied=%v unconfirmed=%v ops=%d", outcome, host.writes.Applied, host.writes.Unconfirmed, len(host.operations))
			}
			wantOp := "'preview'"
			if method == "symlink" {
				wantOp = "'preview-link'"
			}
			sawPreview := false
			for _, cmd := range *commands {
				if strings.Contains(cmd, wantOp) {
					sawPreview = true
				}
				if strings.Contains(cmd, "'manage'") || strings.Contains(cmd, "'link'") {
					t.Fatalf("check mode dispatched mutating op: %s", cmd)
				}
			}
			if !sawPreview {
				t.Fatalf("expected %s command in %v", wantOp, *commands)
			}

			// 预览模式下畸形回执与远端失败都不置 writeUnconfirmed。
			conn, _ = newStubDirectorySSH(t, func(cmd string, _ []byte) stubDirectoryExecResult {
				if strings.Contains(cmd, "'stat'") {
					return stubDirectoryExecResult{stdout: "file 12\n"}
				}
				return stubDirectoryExecResult{stdout: "bad\n"}
			})
			host = newManageTestHost(conn, true)
			if _, err := host.ManageFile(t.Context(), method, manageTestRequest(method)); err == nil || host.writes.Unconfirmed {
				t.Fatalf("preview malformed receipt: err=%v unconfirmed=%v", err, host.writes.Unconfirmed)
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
