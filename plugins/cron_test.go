package plugins

import (
	"context"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestCronPlugin_Validate(t *testing.T) {
	p := &CronPlugin{}

	// 缺少 name
	if err := p.Validate(map[string]interface{}{"job": "echo 1"}); err == nil {
		t.Error("expected error for missing name")
	}

	// present 缺少 job
	if err := p.Validate(map[string]interface{}{"name": "backup"}); err == nil {
		t.Error("expected error for missing job when state is present")
	}

	// absent 无需 job
	if err := p.Validate(map[string]interface{}{"name": "backup", "state": "absent"}); err != nil {
		t.Errorf("expected no error for absent state without job, got: %v", err)
	}

	// 非法 state
	if err := p.Validate(map[string]interface{}{"name": "backup", "state": "invalid"}); err == nil {
		t.Error("expected error for invalid state")
	}
}

func TestCronPlugin_ProcessCrontab(t *testing.T) {
	t.Run("Add new job to empty crontab", func(t *testing.T) {
		newContent, changed, msg := processCrontab("", "backup", "/opt/backup.sh", "0", "2", "*", "*", "*", "present", false)
		if !changed {
			t.Error("expected changed=true")
		}
		if !strings.Contains(newContent, "# FleetKite: backup") {
			t.Errorf("missing tag in: %s", newContent)
		}
		if !strings.Contains(newContent, "0 2 * * * /opt/backup.sh") {
			t.Errorf("missing job line in: %s", newContent)
		}
		if !strings.Contains(msg, "added") {
			t.Errorf("expected added message, got: %s", msg)
		}
	})

	t.Run("Existing same job returns changed=false", func(t *testing.T) {
		existing := "# FleetKite: backup\n0 2 * * * /opt/backup.sh\n"
		newContent, changed, msg := processCrontab(existing, "backup", "/opt/backup.sh", "0", "2", "*", "*", "*", "present", false)
		if changed {
			t.Error("expected changed=false for identical job")
		}
		if !strings.Contains(msg, "already up to date") {
			t.Errorf("expected already up to date message, got: %s", msg)
		}
		_ = newContent
	})

	t.Run("Existing job updated when schedule changes", func(t *testing.T) {
		existing := "# FleetKite: backup\n0 2 * * * /opt/backup.sh\n"
		// 调度从 0 2 改为 30 3
		newContent, changed, msg := processCrontab(existing, "backup", "/opt/backup.sh", "30", "3", "*", "*", "*", "present", false)
		if !changed {
			t.Error("expected changed=true for updated schedule")
		}
		if !strings.Contains(newContent, "30 3 * * * /opt/backup.sh") {
			t.Errorf("expected updated schedule line, got: %s", newContent)
		}
		if strings.Contains(newContent, "0 2 * * *") {
			t.Errorf("old schedule should not remain in: %s", newContent)
		}
		if !strings.Contains(msg, "updated") {
			t.Errorf("expected updated message, got: %s", msg)
		}
	})

	t.Run("Disabled job prefixes line with #", func(t *testing.T) {
		newContent, changed, _ := processCrontab("", "backup", "/opt/backup.sh", "0", "2", "*", "*", "*", "present", true)
		if !changed {
			t.Error("expected changed=true")
		}
		if !strings.Contains(newContent, "#0 2 * * * /opt/backup.sh") {
			t.Errorf("expected commented line for disabled job, got: %s", newContent)
		}
	})

	t.Run("Remove existing job returns changed=true", func(t *testing.T) {
		existing := "0 1 * * * other_job\n# FleetKite: backup\n0 2 * * * /opt/backup.sh\n0 5 * * * third_job\n"
		newContent, changed, msg := processCrontab(existing, "backup", "", "*", "*", "*", "*", "*", "absent", false)
		if !changed {
			t.Error("expected changed=true for removed job")
		}
		if strings.Contains(newContent, "backup") {
			t.Errorf("backup job should be completely removed, got: %s", newContent)
		}
		if !strings.Contains(newContent, "other_job") || !strings.Contains(newContent, "third_job") {
			t.Errorf("other jobs should be preserved: %s", newContent)
		}
		if !strings.Contains(msg, "removed") {
			t.Errorf("expected removed message, got: %s", msg)
		}
	})

	t.Run("Remove non-existing job returns changed=false", func(t *testing.T) {
		existing := "0 1 * * * other_job\n"
		_, changed, msg := processCrontab(existing, "nonexistent", "", "*", "*", "*", "*", "*", "absent", false)
		if changed {
			t.Error("expected changed=false for removing non-existing job")
		}
		if !strings.Contains(msg, "already absent") {
			t.Errorf("expected already absent message, got: %s", msg)
		}
	})
}

func TestCronPlugin_Execute_CheckMode(t *testing.T) {
	p := &CronPlugin{}

	conn, recordedCmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
		if strings.Contains(cmd, "crontab -l") {
			return "", "", 0 // 空 crontab
		}
		return "", "", 0
	})

	ctx := withCheckMode(context.Background(), true)
	res, err := p.Execute(ctx, conn, map[string]interface{}{
		"name":   "sync_time",
		"job":    "ntpdate pool.ntp.org",
		"minute": "*/10",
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

	// 确认 check mode 没有执行写命令 (crontab -)
	for _, cmd := range *recordedCmds {
		if strings.Contains(cmd, "crontab -") && !strings.Contains(cmd, "-l") {
			t.Errorf("check mode must not execute crontab write: %s", cmd)
		}
	}
}

func TestCronPlugin_Execute_Idempotent(t *testing.T) {
	p := &CronPlugin{}

	conn, recordedCmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
		if strings.Contains(cmd, "crontab -l") {
			return "# FleetKite: sync_time\n*/10 * * * * ntpdate pool.ntp.org\n", "", 0
		}
		return "", "", 0
	})

	res, err := p.Execute(context.Background(), conn, map[string]interface{}{
		"name":   "sync_time",
		"job":    "ntpdate pool.ntp.org",
		"minute": "*/10",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if res.Status != plugin.StatusOk {
		t.Errorf("expected StatusOk when crontab is already matching, got: %v", res.Status)
	}

	// 确认没有写操作
	for _, cmd := range *recordedCmds {
		if strings.Contains(cmd, "crontab -") && !strings.Contains(cmd, "-l") {
			t.Errorf("idempotent check must not execute crontab write: %s", cmd)
		}
	}
}
