package plugins

import (
	"context"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestGetUrlPlugin_Validate(t *testing.T) {
	p := &GetUrlPlugin{}

	if err := p.Validate(map[string]interface{}{}); err == nil {
		t.Error("expected error for missing url and dest")
	}

	if err := p.Validate(map[string]interface{}{"url": "https://example.com/file.tar.gz"}); err == nil {
		t.Error("expected error for missing dest")
	}

	if err := p.Validate(map[string]interface{}{"dest": "/tmp/file.tar.gz"}); err == nil {
		t.Error("expected error for missing url")
	}

	if err := p.Validate(map[string]interface{}{"url": "https://example.com/file.tar.gz", "dest": "/tmp/file.tar.gz"}); err != nil {
		t.Errorf("expected no error, got: %v", err)
	}
}

func TestGetUrlPlugin_ParseChecksum(t *testing.T) {
	cases := []struct {
		input string
		algo  string
		hash  string
	}{
		{"sha256:abcdef123456", "sha256", "abcdef123456"},
		{"md5:0123456789abcdef0123456789abcdef", "md5", "0123456789abcdef0123456789abcdef"},
		{"0123456789abcdef0123456789abcdef", "md5", "0123456789abcdef0123456789abcdef"},
		{"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", "sha256", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},
	}

	for _, c := range cases {
		algo, hash := parseChecksum(c.input)
		if algo != c.algo || hash != c.hash {
			t.Errorf("input '%s': expected (%s, %s), got (%s, %s)", c.input, c.algo, c.hash, algo, hash)
		}
	}
}

func TestGetUrlPlugin_Idempotency_FileExists(t *testing.T) {
	p := &GetUrlPlugin{}

	conn, recordedCmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
		if strings.Contains(cmd, "[ -f") {
			return "", "", 0 // 文件已存在
		}
		if strings.Contains(cmd, "sha256sum") {
			return "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855  /opt/app.tar.gz\n", "", 0
		}
		return "", "", 0
	})

	res, err := p.Execute(context.Background(), conn, map[string]interface{}{
		"url":      "https://example.com/app.tar.gz",
		"dest":     "/opt/app.tar.gz",
		"checksum": "sha256:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if res.Status != plugin.StatusOk {
		t.Errorf("expected StatusOk when file exists and checksum matches, got: %v", res.Status)
	}

	for _, cmd := range *recordedCmds {
		if strings.Contains(cmd, "curl") || strings.Contains(cmd, "wget") {
			t.Errorf("idempotent check should not download: %s", cmd)
		}
	}
}

func TestGetUrlPlugin_CheckMode(t *testing.T) {
	p := &GetUrlPlugin{}

	conn, recordedCmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
		if strings.Contains(cmd, "[ -d") || strings.Contains(cmd, "[ -f") {
			return "", "", 1 // 文件与目录均不存在
		}
		return "", "", 0
	})

	ctx := withCheckMode(context.Background(), true)
	res, err := p.Execute(ctx, conn, map[string]interface{}{
		"url":  "https://example.com/tool.bin",
		"dest": "/usr/local/bin/tool",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if res.Status != plugin.StatusChanged {
		t.Errorf("expected StatusChanged in check mode, got: %v", res.Status)
	}

	if !strings.Contains(res.Msg, "[check mode]") {
		t.Errorf("expected [check mode] message, got: %s", res.Msg)
	}

	for _, cmd := range *recordedCmds {
		if strings.Contains(cmd, "curl") || strings.Contains(cmd, "wget") {
			t.Errorf("check mode must not download: %s", cmd)
		}
	}
}

func TestGetUrlPlugin_Download_Execution(t *testing.T) {
	p := &GetUrlPlugin{}

	conn, recordedCmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
		if strings.Contains(cmd, "[ -d") || strings.Contains(cmd, "[ -f") {
			return "", "", 1 // 目标既非已存在目录，也非已存在文件
		}
		return "download complete", "", 0
	})

	res, err := p.Execute(context.Background(), conn, map[string]interface{}{
		"url":   "https://example.com/agent.sh",
		"dest":  "/opt/scripts/agent.sh",
		"mode":  "0755",
		"owner": "deploy",
		"group": "deploy",
		"headers": map[string]interface{}{
			"Authorization": "Bearer secret_token",
		},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if res.Status != plugin.StatusChanged {
		t.Errorf("expected StatusChanged, got: %v", res.Status)
	}

	hasDownloadCmd := false
	for _, cmd := range *recordedCmds {
		if strings.Contains(cmd, "curl") &&
			strings.Contains(cmd, "Authorization: Bearer secret_token") &&
			strings.Contains(cmd, "chmod '0755' '/opt/scripts/agent.sh'") &&
			strings.Contains(cmd, "chown 'deploy:deploy' '/opt/scripts/agent.sh'") {
			hasDownloadCmd = true
			break
		}
	}

	if !hasDownloadCmd {
		t.Errorf("download command was not constructed properly, recorded cmds: %v", *recordedCmds)
	}
}
