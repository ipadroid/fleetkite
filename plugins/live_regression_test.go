package plugins

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestLiveStatUsesFreshChecksumSessions(t *testing.T) {
	conn, _ := newMockSSHServer(t, func(command string) (string, string, int) {
		switch {
		case strings.HasPrefix(command, "stat "):
			return "/tmp/file|4|-rw-------|root|root|1|1|regular file\n", "", 0
		case strings.HasPrefix(command, "md5sum"):
			return "md5-value\n", "", 0
		case strings.HasPrefix(command, "sha256sum"):
			return "sha256-value\n", "", 0
		}
		return "", "", 1
	})
	result, err := (&StatPlugin{}).Execute(context.Background(), conn, map[string]interface{}{"path": "/tmp/file", "get_md5": true, "get_checksum": true})
	if err != nil || result.Data["md5"] != "md5-value" || result.Data["checksum"] != "sha256-value" || result.Data["path"] != "/tmp/file" {
		t.Fatalf("missing requested checksums: %+v %v", result, err)
	}
}
func TestLiveUserMultiAttributeUpdate(t *testing.T) {
	conn, commands := newMockSSHServer(t, func(command string) (string, string, int) {
		if strings.HasPrefix(command, "id ") {
			return "exists\n", "", 0
		}
		if strings.Contains(command, "getent passwd") {
			return "1001:1001:/bin/bash:/home/test:Old:test:test\n", "", 0
		}
		return "", "", 0
	})
	result, err := (&UserPlugin{}).Execute(context.Background(), conn, map[string]interface{}{"name": "test", "shell": "/bin/sh", "comment": "New"})
	if err != nil || result.Status != plugin.StatusChanged {
		t.Fatalf("multi-command update failed: %+v %v", result, err)
	}
	count := 0
	for _, cmd := range *commands {
		if strings.HasPrefix(cmd, "usermod") {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("expected 2 actual attribute changes, got %d", count)
	}
}
func TestLiveUserAbsentIsIdempotent(t *testing.T) {
	conn, commands := newMockSSHServer(t, func(string) (string, string, int) { return "not_exists\n", "", 0 })
	result, err := (&UserPlugin{}).Execute(context.Background(), conn, map[string]interface{}{"name": "missing", "state": "absent"})
	if err != nil || result.Status != plugin.StatusOk {
		t.Fatalf("missing user reports change: %+v %v", result, err)
	}
	for _, cmd := range *commands {
		if strings.HasPrefix(cmd, "userdel") {
			t.Fatal("unnecessary delete")
		}
	}
}
func TestLiveContainerWarningsDoNotChangeInspectState(t *testing.T) {
	conn, commands := newMockSSHServer(t, func(string) (string, string, int) {
		return "true:registry:5000/app:v1\n", "compatibility warning on stderr\n", 0
	})
	result, err := (&DockerPlugin{}).Execute(context.Background(), conn, map[string]interface{}{"name": "test", "image": "registry:5000/app:v1"})
	if err != nil || result.Status != plugin.StatusOk || len(*commands) != 1 {
		t.Fatalf("stderr broke inspect: %+v %v", result, err)
	}
}
func TestLiveWaitForRegexUsesOneCommandPerSession(t *testing.T) {
	conn, _ := newMockSSHServer(t, func(string) (string, string, int) { return "PRESENT\nready\n", "", 0 })
	result, err := (&WaitForPlugin{}).Execute(context.Background(), conn, map[string]interface{}{"path": "/tmp/file", "search_regex": "ready", "timeout": 1})
	if err != nil || result.Status != plugin.StatusOk {
		t.Fatalf("regex wait failed: %+v %v", result, err)
	}
}
func TestLiveWaitForAbsenceDeadlineFails(t *testing.T) {
	conn, _ := newMockSSHServer(t, func(string) (string, string, int) { return "PRESENT\ncontent\n", "", 0 })
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := (&WaitForPlugin{}).Execute(ctx, conn, map[string]interface{}{"path": "/tmp/file", "state": "absent", "timeout": 2})
	if err == nil {
		t.Fatal("timeout falsely reported successful absence")
	}
}
func TestLiveServiceBooleanEnabled(t *testing.T) {
	conn, commands := newMockSSHServer(t, func(cmd string) (string, string, int) {
		if strings.Contains(cmd, "is-enabled") {
			return "disabled\n", "", 1
		}
		return "", "", 0
	})
	result, err := (&ServicePlugin{}).Execute(context.Background(), conn, map[string]interface{}{"name": "test", "enabled": true})
	if err != nil || result.Status != plugin.StatusChanged {
		t.Fatalf("boolean enabled ignored: %+v %v", result, err)
	}
	found := false
	for _, cmd := range *commands {
		found = found || strings.Contains(cmd, "systemctl enable")
	}
	if !found {
		t.Fatal("no enable command")
	}
}

func TestLiveShellPreservesSSHExitStatus(t *testing.T) {
	conn, _ := newMockSSHServer(t, func(string) (string, string, int) { return "expected failure", "", 7 })
	result, err := (&ShellPlugin{}).Execute(context.Background(), conn, map[string]interface{}{"command": "exit 7"})
	if err == nil || result.Data["rc"] != 7 {
		t.Fatalf("SSH exit status lost: %+v %v", result, err)
	}
}
