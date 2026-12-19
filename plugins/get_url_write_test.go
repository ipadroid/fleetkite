package plugins

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

type failingSessionConn struct{}

func (failingSessionConn) NewSession() (*ssh.Session, error) {
	return nil, errors.New("session open failed")
}
func (failingSessionConn) IsAlive() bool          { return false }
func (failingSessionConn) Address() string        { return "127.0.0.1:0" }
func (failingSessionConn) GetClient() *ssh.Client { return nil }

func TestGetUrlPlugin_WriteOutcome_PreflightAndIdempotent(t *testing.T) {
	p := &GetUrlPlugin{}

	// 校验接口实现
	var _ plugin.WriteAwarePlugin = p

	t.Run("invalid url", func(t *testing.T) {
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), failingSessionConn{}, map[string]any{
			"url":  "ftp://example.com/file.bin",
			"dest": "/opt/file.bin",
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failure, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
	})

	t.Run("invalid checksum", func(t *testing.T) {
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), failingSessionConn{}, map[string]any{
			"url":      "https://example.com/file.bin",
			"dest":     "/opt/file.bin",
			"checksum": "sha256:not-hex",
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failure, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
	})

	t.Run("exec session creation failed", func(t *testing.T) {
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), failingSessionConn{}, map[string]any{
			"url":  "https://example.com/file.bin",
			"dest": "/opt/file.bin",
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failure, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
	})

	t.Run("unchanged with matching checksum", func(t *testing.T) {
		sum := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.Contains(cmd, "[ -f") {
				return "", "", 0
			}
			if strings.Contains(cmd, "sha256sum") {
				return sum + "  /opt/app.tar.gz\n", "", 0
			}
			return "", "", 1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{
			"url":      "https://example.com/app.tar.gz",
			"dest":     "/opt/app.tar.gz",
			"checksum": "sha256:" + sum,
		})
		if err != nil || res.Status != plugin.StatusOk {
			t.Fatalf("expected StatusOk, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
	})

	t.Run("unchanged without checksum", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.Contains(cmd, "[ -f") {
				return "", "", 0
			}
			return "", "", 1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{
			"url":  "https://example.com/app.tar.gz",
			"dest": "/opt/app.tar.gz",
		})
		if err != nil || res.Status != plugin.StatusOk {
			t.Fatalf("expected StatusOk, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
	})

	t.Run("check mode", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			return "", "", 1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(withCheckMode(context.Background(), true), conn, map[string]any{
			"url":  "https://example.com/tool.bin",
			"dest": "/usr/local/bin/tool",
		})
		if err != nil || res.Status != plugin.StatusChanged {
			t.Fatalf("expected StatusChanged, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome in check mode, got %+v", writes)
		}
	})
}

func TestGetUrlPlugin_WriteOutcome_RemoteShellPhases(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX shell")
	}
	payload := []byte("hello-fleetkite")
	validSum := fmt.Sprintf("%x", sha256.Sum256(payload))
	wrongSum := strings.Repeat("0", 64)

	writeStub := func(binDir, name, script string) {
		t.Helper()
		full := filepath.Join(binDir, name)
		if err := os.WriteFile(full, []byte("#!/bin/sh\n"+script+"\n"), 0755); err != nil {
			t.Fatalf("write stub %s: %v", name, err)
		}
	}

	runCase := func(t *testing.T, name string, args map[string]any, setup func(binDir string), wantErr bool, wantStatus string, wantWrites plugin.WriteOutcome) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			tmpDir := t.TempDir()
			binDir := filepath.Join(tmpDir, "bin")
			if err := os.MkdirAll(binDir, 0755); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(tmpDir, "sub", "target.bin")

			// 默认桩命令
			writeStub(binDir, "curl", fmt.Sprintf(`out=""
while [ $# -gt 0 ]; do
  if [ "$1" = "-o" ]; then out="$2"; shift 2; continue; fi
  shift
done
printf '%%s' %q > "$out"`, string(payload)))
			writeStub(binDir, "sha256sum", fmt.Sprintf(`printf '%%s  %%s\n' %q "$1"`, validSum))
			writeStub(binDir, "chown", "exit 0")
			writeStub(binDir, "chmod", "exit 0")
			if setup != nil {
				setup(binDir)
			}

			conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
				if strings.Contains(cmd, "[ -d") || strings.Contains(cmd, "[ -f") {
					return "", "", 1
				}
				if strings.HasPrefix(cmd, "rm -f ") {
					return "", "", 0
				}
				c := exec.Command("sh", "-c", cmd)
				c.Env = append(os.Environ(), "PATH="+binDir+":"+os.Getenv("PATH"))
				out, err := c.CombinedOutput()
				if err != nil {
					var exitErr *exec.ExitError
					if errors.As(err, &exitErr) {
						return string(out), "", exitErr.ExitCode()
					}
					return string(out), "", 1
				}
				return string(out), "", 0
			})

			callArgs := map[string]any{
				"url":  "https://example.com/target.bin",
				"dest": dest,
			}
			for k, v := range args {
				callArgs[k] = v
			}

			p := &GetUrlPlugin{}
			res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, callArgs)
			if (err != nil) != wantErr {
				t.Fatalf("wantErr=%v, got err=%v (res=%+v)", wantErr, err, res)
			}
			if res.Status != wantStatus {
				t.Fatalf("want status=%s, got %s", wantStatus, res.Status)
			}
			if writes != wantWrites {
				t.Fatalf("want writes=%+v, got %+v", wantWrites, writes)
			}
		})
	}

	runCase(t, "download and attrs succeed", map[string]any{
		"checksum": "sha256:" + validSum,
		"owner":    "root",
		"group":    "root",
		"mode":     "0644",
	}, nil, false, plugin.StatusChanged, plugin.WriteOutcome{Applied: true})

	runCase(t, "curl fails with exit 22", nil, func(binDir string) {
		writeStub(binDir, "curl", "echo 'http 404' >&2; exit 22")
	}, true, plugin.StatusFailed, plugin.WriteOutcome{})

	runCase(t, "checksum mismatch before mv", map[string]any{
		"checksum": "sha256:" + wrongSum,
	}, nil, true, plugin.StatusFailed, plugin.WriteOutcome{})

	runCase(t, "mv fails with same code as pre-write", nil, func(binDir string) {
		writeStub(binDir, "mv", fmt.Sprintf("echo 'mv failed'; exit %d", getURLPreWriteExitCode))
	}, true, plugin.StatusFailed, plugin.WriteOutcome{Unconfirmed: true})

	runCase(t, "chown fails after mv", map[string]any{
		"owner": "nobody",
	}, func(binDir string) {
		writeStub(binDir, "chown", "echo 'chown failed'; exit 1")
	}, true, plugin.StatusFailed, plugin.WriteOutcome{Applied: true})

	runCase(t, "chmod fails after mv with same code as pre-write", map[string]any{
		"mode": "0755",
	}, func(binDir string) {
		writeStub(binDir, "chmod", fmt.Sprintf("echo 'chmod failed'; exit %d", getURLPreWriteExitCode))
	}, true, plugin.StatusFailed, plugin.WriteOutcome{Applied: true})
}

func TestGetUrlPlugin_WriteOutcome_UnknownAndMissingExit(t *testing.T) {
	p := &GetUrlPlugin{}

	t.Run("unknown exit code becomes unconfirmed", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.Contains(cmd, "[ -d") || strings.Contains(cmd, "[ -f") {
				return "", "", 1
			}
			if strings.HasPrefix(cmd, "rm -f ") {
				return "", "", 0
			}
			return "sudo failed", "", 1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{
			"url":             "https://example.com/a.bin",
			"dest":            "/opt/a.bin",
			"_become_enabled": true,
			"_become_method":  "sudo",
			"_become_user":    "root",
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failure, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{Unconfirmed: true}) {
			t.Fatalf("expected Unconfirmed, got %+v", writes)
		}
	})

	t.Run("missing exit status becomes unconfirmed", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.HasPrefix(cmd, "[ ") {
				return "", "", 1
			}
			return "", "", -1
		})
		res, writes, err := p.ExecuteWithWriteOutcome(t.Context(), conn, map[string]any{
			"url":  "https://example.com/a.bin",
			"dest": "/opt/a.bin",
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failure, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{Unconfirmed: true}) {
			t.Fatalf("expected Unconfirmed, got %+v", writes)
		}
	})
}

func TestGetUrlPlugin_WriteOutcome_BecomeWrap(t *testing.T) {
	p := &GetUrlPlugin{}
	conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
		if strings.Contains(cmd, "[ -d") || strings.Contains(cmd, "[ -f") {
			return "", "", 1
		}
		return "", "", 0
	})
	res, writes, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{
		"url":             "https://example.com/a.bin",
		"dest":            "/opt/a.bin",
		"mode":            "0755",
		"_become_enabled": true,
		"_become_method":  "sudo",
		"_become_user":    "root",
	})
	if err != nil || res.Status != plugin.StatusChanged {
		t.Fatalf("expected success, got res=%+v err=%v", res, err)
	}
	if writes != (plugin.WriteOutcome{Applied: true}) {
		t.Fatalf("expected Applied, got %+v", writes)
	}
	found := false
	for _, c := range *cmds {
		if strings.HasPrefix(c, "sudo -u 'root' sh -c ") &&
			strings.Contains(c, fmt.Sprintf("exit %d", getURLPreWriteExitCode)) &&
			strings.Contains(c, fmt.Sprintf("exit %d", getURLMoveFailExitCode)) &&
			strings.Contains(c, fmt.Sprintf("exit %d", getURLPostMoveExitCode)) {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected wrapped become command with phase exit codes, got %v", *cmds)
	}
}

func TestGetUrlPlugin_WriteOutcome_LocalMode(t *testing.T) {
	body := []byte("local-body-data")
	sum := fmt.Sprintf("sha256:%x", sha256.Sum256(body))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	ctx := plugin.WithLocalConnection(context.Background(), dir)
	p := &GetUrlPlugin{}

	t.Run("check mode", func(t *testing.T) {
		res, writes, err := p.ExecuteWithWriteOutcome(withCheckMode(ctx, true), nil, map[string]any{
			"url":  srv.URL + "/ok",
			"dest": "check.bin",
		})
		if err != nil || res.Status != plugin.StatusChanged {
			t.Fatalf("expected StatusChanged, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
	})

	t.Run("preflight permission error", func(t *testing.T) {
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, nil, map[string]any{
			"url":   srv.URL + "/ok",
			"dest":  "perm.bin",
			"owner": "root",
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failure, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
	})

	t.Run("http 404 failure", func(t *testing.T) {
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, nil, map[string]any{
			"url":  srv.URL + "/missing",
			"dest": "missing.bin",
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failure, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
	})

	t.Run("checksum mismatch", func(t *testing.T) {
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, nil, map[string]any{
			"url":      srv.URL + "/ok",
			"dest":     "badsum.bin",
			"checksum": "sha256:" + strings.Repeat("a", 64),
		})
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected failure, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
	})

	dest := "downloaded.bin"
	t.Run("initial download applied", func(t *testing.T) {
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, nil, map[string]any{
			"url":      srv.URL + "/ok",
			"dest":     dest,
			"checksum": sum,
			"mode":     "0600",
		})
		if err != nil || res.Status != plugin.StatusChanged {
			t.Fatalf("expected StatusChanged, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{Applied: true}) {
			t.Fatalf("expected Applied, got %+v", writes)
		}
	})

	t.Run("unchanged zero", func(t *testing.T) {
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, nil, map[string]any{
			"url":      srv.URL + "/ok",
			"dest":     dest,
			"checksum": sum,
			"mode":     "0600",
		})
		if err != nil || res.Status != plugin.StatusOk {
			t.Fatalf("expected StatusOk, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero WriteOutcome, got %+v", writes)
		}
	})

	t.Run("mode change applied", func(t *testing.T) {
		res, writes, err := p.ExecuteWithWriteOutcome(ctx, nil, map[string]any{
			"url":      srv.URL + "/ok",
			"dest":     dest,
			"checksum": sum,
			"mode":     "0644",
		})
		if err != nil || res.Status != plugin.StatusChanged {
			t.Fatalf("expected StatusChanged, got res=%+v err=%v", res, err)
		}
		if writes != (plugin.WriteOutcome{Applied: true}) {
			t.Fatalf("expected Applied, got %+v", writes)
		}
	})
}

func TestGetUrlPlugin_OptionValidation(t *testing.T) {
	p := &GetUrlPlugin{}
	var none plugin.WriteOutcome
	base := func(k string, v any) map[string]any {
		args := map[string]any{
			"url":  "https://example.com/file.bin",
			"dest": "/opt/file.bin",
		}
		args[k] = v
		return args
	}

	without := func(k string) map[string]any {
		args := map[string]any{
			"url":  "https://example.com/file.bin",
			"dest": "/opt/file.bin",
		}
		delete(args, k)
		return args
	}

	cases := []struct {
		name      string
		args      map[string]any
		wantSub   string
		forbidden string
		allowVal  bool
		isDest    bool
	}{
		{"url missing", without("url"), "url", "", false, false},
		{"url null", base("url", nil), "url", "", false, false},
		{"url wrong type", base("url", 12345), "url", "12345", false, false},
		{"url invalid scheme", base("url", "ftp://secret-host/file.bin"), "HTTP(S) URL", "secret-host", false, false},
		{"url template", base("url", "{{ download_url }}"), "HTTP(S) URL", "download_url", true, false},

		{"dest missing", without("dest"), "dest", "", false, true},
		{"dest null", base("dest", nil), "dest", "", false, true},
		{"dest wrong type", base("dest", true), "dest", "true", false, true},

		{"checksum null", base("checksum", nil), "checksum", "", false, false},
		{"checksum wrong type", base("checksum", 999), "checksum", "999", false, false},
		{"checksum malformed", base("checksum", "sha256:secret-not-hex"), "checksum", "secret-not-hex", false, false},
		{"checksum template", base("checksum", "sha256:{{ expected_sum }}"), "checksum", "expected_sum", true, false},

		{"owner null", base("owner", nil), "owner", "", false, false},
		{"owner wrong type", base("owner", 1001), "owner", "1001", false, false},
		{"group null", base("group", nil), "group", "", false, false},
		{"group wrong type", base("group", 1002), "group", "1002", false, false},
		{"mode null", base("mode", nil), "mode", "", false, false},
		{"mode wrong type", base("mode", 755), "mode", "755", false, false},

		{"force null", base("force", nil), "force", "", false, false},
		{"force wrong type", base("force", 222), "force", "222", false, false},
		{"force invalid string", base("force", "secret-maybe"), "force", "secret-maybe", false, false},
		{"force template", base("force", "{{ force_download }}"), "force", "force_download", true, false},

		{"timeout null", base("timeout", nil), "timeout", "", false, false},
		{"timeout wrong type", base("timeout", true), "timeout", "true", false, false},
		{"timeout zero", base("timeout", 0), "timeout", "", false, false},
		{"timeout negative", base("timeout", -5), "timeout", "-5", false, false},
		{"timeout int64 overflow", base("timeout", maxGetURLTimeoutSeconds+1), "timeout", strconv.FormatInt(maxGetURLTimeoutSeconds+1, 10), false, false},
		{"timeout float fractional", base("timeout", 1.5), "timeout", "1.5", false, false},
		{"timeout float nan", base("timeout", math.NaN()), "timeout", "NaN", false, false},
		{"timeout float inf", base("timeout", math.Inf(1)), "timeout", "Inf", false, false},
		{"timeout float overflow", base("timeout", float64(maxGetURLTimeoutSeconds+1)), "timeout", strconv.FormatInt(maxGetURLTimeoutSeconds+1, 10), false, false},
		{"timeout string empty", base("timeout", ""), "timeout", "", false, false},
		{"timeout string unit", base("timeout", "30s"), "timeout", "30s", false, false},
		{"timeout string plus", base("timeout", "+30"), "timeout", "+30", false, false},
		{"timeout string space", base("timeout", " 30"), "timeout", " 30", false, false},
		{"timeout string decimal", base("timeout", "1.5"), "timeout", "1.5", false, false},
		{"timeout string zero", base("timeout", "0"), "timeout", "", false, false},
		{"timeout string overflow", base("timeout", strconv.FormatInt(maxGetURLTimeoutSeconds+1, 10)), "timeout", strconv.FormatInt(maxGetURLTimeoutSeconds+1, 10), false, false},
		{"timeout template", base("timeout", "{{ dl_timeout }}"), "timeout", "dl_timeout", true, false},

		{"headers invalid name", base("headers", map[string]any{"bad key": "private"}), "headers", "private", false, false},
		{"headers invalid line", base("headers", "private"), "headers", "private", false, false},
		{"headers unresolved", base("headers", "{{ missing }}"), "headers", "missing", true, false},
		{"headers null", base("headers", nil), "headers", "", false, false},
		{"headers wrong type", base("headers", 777), "headers", "777", false, false},
		{"headers slice", base("headers", []string{"X-A: secret-a"}), "headers", "secret-a", false, false},
		{"headers map null value", base("headers", map[string]any{"Authorization": nil}), "headers", "Authorization", false, false},
		{"headers map int value", base("headers", map[string]any{"Authorization": 4321}), "headers", "4321", false, false},
		{"headers map key newline", base("headers", map[string]any{"X-Key\nBad": "val"}), "headers", "X-Key", false, false},
		{"headers map key cr", base("headers", map[string]any{"X-Key\rBad": "val"}), "headers", "X-Key", false, false},
		{"headers map value newline", base("headers", map[string]any{"X-Key": "secret\nInjected"}), "headers", "secret", false, false},
		{"headers map value cr", base("headers", map[string]any{"X-Key": "secret\rInjected"}), "headers", "secret", false, false},
		{"headers string newline", base("headers", "X-Key: secret\nInjected"), "headers", "secret", false, false},
		{"headers string cr", base("headers", "X-Key: secret\rInjected"), "headers", "secret", false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			valErr := p.Validate(tc.args)
			if tc.allowVal {
				if valErr != nil {
					t.Fatalf("Validate unexpected error: %v", valErr)
				}
			} else {
				if valErr == nil || !strings.Contains(valErr.Error(), tc.wantSub) {
					t.Fatalf("Validate err=%v, want substring %q", valErr, tc.wantSub)
				}
				if tc.forbidden != "" && strings.Contains(valErr.Error(), tc.forbidden) {
					t.Fatalf("Validate err leaked value %q: %v", tc.forbidden, valErr)
				}
			}

			renErr := p.ValidateRendered(tc.args)
			if renErr == nil || !strings.Contains(renErr.Error(), tc.wantSub) {
				t.Fatalf("ValidateRendered err=%v, want substring %q", renErr, tc.wantSub)
			}
			if tc.forbidden != "" && strings.Contains(renErr.Error(), tc.forbidden) {
				t.Fatalf("ValidateRendered err leaked value %q: %v", tc.forbidden, renErr)
			}

			// 传入 nil 连接，证明参数错误在任何连接、探测与写入前返回。
			res, w, err := p.ExecuteWithWriteOutcome(t.Context(), nil, tc.args)
			if res.Status != plugin.StatusFailed || w != none || err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("remote Execute: res=%+v writes=%+v err=%v", res, w, err)
			}
			if tc.forbidden != "" && strings.Contains(err.Error(), tc.forbidden) {
				t.Fatalf("remote Execute err leaked value %q: %v", tc.forbidden, err)
			}

			// 本地模式同样在任何 I/O 前拒绝。
			root := t.TempDir()
			localArgs := make(map[string]any, len(tc.args))
			for k, v := range tc.args {
				localArgs[k] = v
			}
			if !tc.isDest {
				localArgs["dest"] = filepath.Join(root, "out.bin")
			}
			res, w, err = p.ExecuteWithWriteOutcome(plugin.WithLocalConnection(t.Context(), root), nil, localArgs)
			if res.Status != plugin.StatusFailed || w != none || err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("local Execute: res=%+v writes=%+v err=%v", res, w, err)
			}
			if tc.forbidden != "" && strings.Contains(err.Error(), tc.forbidden) {
				t.Fatalf("local Execute err leaked value %q: %v", tc.forbidden, err)
			}
			if _, statErr := os.Stat(filepath.Join(root, "out.bin")); !os.IsNotExist(statErr) {
				t.Fatalf("local Execute created dest: %v", statErr)
			}
		})
	}

	// 合法的 force / timeout / headers 格式应通过 Validate 与 ValidateRendered，并在远端命令中正确生效。
	validTimeouts := []struct {
		name string
		val  any
		want string
	}{
		{"int", 12, "12"},
		{"int64", int64(18), "18"},
		{"float64 integer", float64(25), "25"},
		{"decimal string", "45", "45"},
		{"max boundary", maxGetURLTimeoutSeconds, strconv.FormatInt(maxGetURLTimeoutSeconds, 10)},
	}
	for _, tc := range validTimeouts {
		t.Run("valid timeout "+tc.name, func(t *testing.T) {
			args := base("timeout", tc.val)
			if err := p.Validate(args); err != nil {
				t.Fatalf("Validate(%#v) failed: %v", tc.val, err)
			}
			if err := p.ValidateRendered(args); err != nil {
				t.Fatalf("ValidateRendered(%#v) failed: %v", tc.val, err)
			}
			conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
				if strings.Contains(cmd, "[ -d") || strings.Contains(cmd, "[ -f") {
					return "", "", 1
				}
				return "", "", 0
			})
			res, w, err := p.ExecuteWithWriteOutcome(t.Context(), conn, args)
			if err != nil || res.Status != plugin.StatusChanged || w != (plugin.WriteOutcome{Applied: true}) {
				t.Fatalf("Execute(%#v): res=%+v writes=%+v err=%v", tc.val, res, w, err)
			}
			found := false
			for _, c := range *cmds {
				if strings.Contains(c, "curl -fsSL -m "+tc.want+" ") && strings.Contains(c, "wget -q -T "+tc.want+" ") {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected timeout %s in command, got %v", tc.want, *cmds)
			}
		})
	}

	validHeaders := []struct {
		name string
		val  any
		want string
	}{
		{"map", map[string]any{"X-Test": "ok"}, "X-Test: ok"},
		{"string", "X-Custom: ok", "X-Custom: ok"},
		{"empty string", "", ""},
	}
	for _, tc := range validHeaders {
		t.Run("valid headers "+tc.name, func(t *testing.T) {
			args := base("headers", tc.val)
			if err := p.Validate(args); err != nil {
				t.Fatalf("Validate(%#v) failed: %v", tc.val, err)
			}
			if err := p.ValidateRendered(args); err != nil {
				t.Fatalf("ValidateRendered(%#v) failed: %v", tc.val, err)
			}
			conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
				if strings.Contains(cmd, "[ -d") || strings.Contains(cmd, "[ -f") {
					return "", "", 1
				}
				return "", "", 0
			})
			res, w, err := p.ExecuteWithWriteOutcome(t.Context(), conn, args)
			if err != nil || res.Status != plugin.StatusChanged || w != (plugin.WriteOutcome{Applied: true}) {
				t.Fatalf("Execute(%#v): res=%+v writes=%+v err=%v", tc.val, res, w, err)
			}
			if tc.want != "" {
				found := false
				for _, c := range *cmds {
					if strings.Contains(c, tc.want) {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("expected header %q in command, got %v", tc.want, *cmds)
				}
			}
		})
	}
}

func TestGetURLLocalHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Test") != "a:b" {
			t.Error("missing header or truncated value")
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	for _, header := range []any{"X-Test: a:b", map[string]any{"X-Test": "a:b"}} {
		ctx := plugin.WithLocalConnection(t.Context(), t.TempDir())
		_, writes, err := (&GetUrlPlugin{}).ExecuteWithWriteOutcome(ctx, nil, map[string]any{"url": srv.URL, "dest": "file", "headers": header})
		if err != nil || !writes.Applied {
			t.Fatal(writes, err)
		}
	}
}
