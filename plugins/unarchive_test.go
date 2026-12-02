package plugins

import (
	"context"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestUnarchivePlugin_Validate(t *testing.T) {
	p := &UnarchivePlugin{}

	if err := p.Validate(map[string]interface{}{}); err == nil {
		t.Error("expected error for missing src and dest")
	}

	if err := p.Validate(map[string]interface{}{"src": "app.tar.gz"}); err == nil {
		t.Error("expected error for missing dest")
	}

	if err := p.Validate(map[string]interface{}{"dest": "/opt/app"}); err == nil {
		t.Error("expected error for missing src")
	}

	if err := p.Validate(map[string]interface{}{"src": "app.tar.gz", "dest": "/opt/app"}); err != nil {
		t.Errorf("expected no error, got: %v", err)
	}
}

func TestUnarchivePlugin_CommandGeneration(t *testing.T) {
	cases := []struct {
		archive  string
		dest     string
		extra    string
		contains string
	}{
		{"/tmp/test.tar.gz", "/opt/app", "", "tar -zxvf '/tmp/test.tar.gz' -C '/opt/app'"},
		{"/tmp/test.tgz", "/opt/app", "", "tar -zxvf '/tmp/test.tgz' -C '/opt/app'"},
		{"/tmp/test.zip", "/opt/app", "", "unzip -q -o '/tmp/test.zip' -d '/opt/app'"},
		{"/tmp/test.tar.bz2", "/opt/app", "", "tar -jxvf '/tmp/test.tar.bz2' -C '/opt/app'"},
		{"/tmp/test.tar.xz", "/opt/app", "", "tar -Jxvf '/tmp/test.tar.xz' -C '/opt/app'"},
		{"/tmp/test.tar", "/opt/app", "--strip-components=1", "tar -xvf '/tmp/test.tar' -C '/opt/app' --strip-components=1"},
	}

	for _, c := range cases {
		cmd, err := buildExtractCommand(c.archive, c.dest, c.extra)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cmd != c.contains {
			t.Errorf("expected '%s', got '%s'", c.contains, cmd)
		}
	}
}

func TestUnarchivePlugin_Idempotency_Creates(t *testing.T) {
	p := &UnarchivePlugin{}

	conn, recordedCmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
		if strings.Contains(cmd, "[ -e") {
			// 模拟目标路径已存在
			return "", "", 0
		}
		return "", "", 0
	})

	res, err := p.Execute(context.Background(), conn, map[string]interface{}{
		"src":        "/tmp/app.tar.gz",
		"dest":       "/opt/app",
		"creates":    "/opt/app/bin/server",
		"remote_src": true,
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if res.Status != plugin.StatusOk {
		t.Errorf("expected StatusOk when creates path exists, got: %v", res.Status)
	}

	// 确认没有执行解压命令
	for _, cmd := range *recordedCmds {
		if strings.Contains(cmd, "tar -") || strings.Contains(cmd, "unzip") {
			t.Errorf("should not execute extract command when creates exists: %s", cmd)
		}
	}
}

func TestUnarchivePlugin_CheckMode(t *testing.T) {
	p := &UnarchivePlugin{}

	conn, recordedCmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
		if strings.Contains(cmd, "[ -e") {
			// 模拟 creates 路径不存在，需要解压
			return "", "", 1
		}
		return "", "", 0
	})

	ctx := withCheckMode(context.Background(), true)
	res, err := p.Execute(ctx, conn, map[string]interface{}{
		"src":        "/tmp/app.tar.gz",
		"dest":       "/opt/app",
		"creates":    "/opt/app/bin/server",
		"remote_src": true,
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

	// 验证绝对未执行解压写命令
	for _, cmd := range *recordedCmds {
		if strings.Contains(cmd, "tar -") || strings.Contains(cmd, "mkdir") {
			t.Errorf("check mode must not execute extract or mkdir command: %s", cmd)
		}
	}
}

func TestUnarchivePlugin_RemoteSrc_Execution(t *testing.T) {
	p := &UnarchivePlugin{}

	conn, recordedCmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
		if strings.Contains(cmd, "[ -e") {
			return "", "", 1 // 不存在
		}
		return "extracted successfully", "", 0
	})

	res, err := p.Execute(context.Background(), conn, map[string]interface{}{
		"src":        "/var/pkg/app.tar.gz",
		"dest":       "/opt/app",
		"remote_src": true,
		"owner":      "deploy",
		"group":      "deploy",
		"mode":       "0755",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if res.Status != plugin.StatusChanged {
		t.Errorf("expected StatusChanged, got: %v", res.Status)
	}

	executedExtract := false
	for _, cmd := range *recordedCmds {
		if strings.Contains(cmd, "mkdir -p '/opt/app'") &&
			strings.Contains(cmd, "tar -zxvf '/var/pkg/app.tar.gz'") &&
			strings.Contains(cmd, "chown -R 'deploy:deploy' '/opt/app'") &&
			strings.Contains(cmd, "chmod -R '0755' '/opt/app'") {
			executedExtract = true
			break
		}
	}

	if !executedExtract {
		t.Errorf("extract command was not executed correctly, recorded cmds: %v", *recordedCmds)
	}
}
