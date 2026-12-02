package plugins

import (
	"context"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func withCheckMode(ctx context.Context, check bool) context.Context {
	return context.WithValue(ctx, plugin.ContextKeyCheckMode, check)
}

func TestCheckMode_ServicePlugin(t *testing.T) {
	p := &ServicePlugin{}

	t.Run("Already in target state returns StatusOk in check mode", func(t *testing.T) {
		conn, recordedCmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.Contains(cmd, "systemctl is-active") {
				return "active\n", "", 0
			}
			return "", "", 0
		})

		ctx := withCheckMode(context.Background(), true)
		res, err := p.Execute(ctx, conn, map[string]interface{}{
			"name":  "nginx",
			"state": "started",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Status != plugin.StatusOk {
			t.Errorf("expected StatusOk, got %v", res.Status)
		}
		for _, cmd := range *recordedCmds {
			if strings.Contains(cmd, "systemctl start") {
				t.Errorf("should not execute systemctl start, got: %s", cmd)
			}
		}
	})

	t.Run("Needs change returns StatusChanged without writing in check mode", func(t *testing.T) {
		conn, recordedCmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.Contains(cmd, "systemctl is-active") {
				return "inactive\n", "", 3
			}
			return "", "", 0
		})

		ctx := withCheckMode(context.Background(), true)
		res, err := p.Execute(ctx, conn, map[string]interface{}{
			"name":  "nginx",
			"state": "started",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Status != plugin.StatusChanged {
			t.Errorf("expected StatusChanged, got %v", res.Status)
		}
		if !strings.Contains(res.Msg, "[check mode]") {
			t.Errorf("expected [check mode] message, got: %s", res.Msg)
		}
		for _, cmd := range *recordedCmds {
			if strings.Contains(cmd, "systemctl start") {
				t.Errorf("check mode must not execute systemctl start, got: %s", cmd)
			}
		}
	})
}

func TestCheckMode_AptPlugin(t *testing.T) {
	p := &AptPlugin{}

	t.Run("Package already installed returns StatusOk", func(t *testing.T) {
		conn, recordedCmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.Contains(cmd, "dpkg -s") {
				return "Package: nginx\nStatus: install ok installed\n", "", 0
			}
			return "", "", 0
		})

		ctx := withCheckMode(context.Background(), true)
		res, err := p.Execute(ctx, conn, map[string]interface{}{
			"name":  "nginx",
			"state": "present",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Status != plugin.StatusOk {
			t.Errorf("expected StatusOk, got %v", res.Status)
		}
		for _, cmd := range *recordedCmds {
			if strings.Contains(cmd, "apt-get install") {
				t.Errorf("should not execute apt-get install, got: %s", cmd)
			}
		}
	})

	t.Run("Package not installed returns StatusChanged without install in check mode", func(t *testing.T) {
		conn, recordedCmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.Contains(cmd, "dpkg -s") {
				return "dpkg-query: package 'nginx' is not installed\n", "", 1
			}
			return "", "", 0
		})

		ctx := withCheckMode(context.Background(), true)
		res, err := p.Execute(ctx, conn, map[string]interface{}{
			"name":  "nginx",
			"state": "present",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Status != plugin.StatusChanged {
			t.Errorf("expected StatusChanged, got %v", res.Status)
		}
		if !strings.Contains(res.Msg, "[check mode]") {
			t.Errorf("expected [check mode] message, got: %s", res.Msg)
		}
		for _, cmd := range *recordedCmds {
			if strings.Contains(cmd, "apt-get install") {
				t.Errorf("check mode must not execute apt-get install, got: %s", cmd)
			}
		}
	})
}

func TestCheckMode_YumPlugin(t *testing.T) {
	p := &YumPlugin{}

	t.Run("Package already installed returns StatusOk", func(t *testing.T) {
		conn, recordedCmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.Contains(cmd, "rpm -q") {
				return "nginx-1.20.1\n", "", 0
			}
			return "", "", 0
		})

		ctx := withCheckMode(context.Background(), true)
		res, err := p.Execute(ctx, conn, map[string]interface{}{
			"name":  "nginx",
			"state": "present",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Status != plugin.StatusOk {
			t.Errorf("expected StatusOk, got %v", res.Status)
		}
		for _, cmd := range *recordedCmds {
			if strings.Contains(cmd, "yum install") {
				t.Errorf("should not execute yum install, got: %s", cmd)
			}
		}
	})

	t.Run("Package not installed returns StatusChanged without install in check mode", func(t *testing.T) {
		conn, recordedCmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.Contains(cmd, "rpm -q") {
				return "package nginx is not installed\n", "", 1
			}
			return "", "", 0
		})

		ctx := withCheckMode(context.Background(), true)
		res, err := p.Execute(ctx, conn, map[string]interface{}{
			"name":  "nginx",
			"state": "present",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Status != plugin.StatusChanged {
			t.Errorf("expected StatusChanged, got %v", res.Status)
		}
		if !strings.Contains(res.Msg, "[check mode]") {
			t.Errorf("expected [check mode] message, got: %s", res.Msg)
		}
		for _, cmd := range *recordedCmds {
			if strings.Contains(cmd, "yum install") {
				t.Errorf("check mode must not execute yum install, got: %s", cmd)
			}
		}
	})
}

func TestCheckMode_FilePlugin(t *testing.T) {
	p := &FilePlugin{}

	t.Run("Directory already exists returns StatusOk", func(t *testing.T) {
		conn, recordedCmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.Contains(cmd, "[ -d '/opt/data' ]") {
				return "", "", 0
			}
			return "", "", 0
		})

		ctx := withCheckMode(context.Background(), true)
		res, err := p.Execute(ctx, conn, map[string]interface{}{
			"path":  "/opt/data",
			"state": "directory",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Status != plugin.StatusOk {
			t.Errorf("expected StatusOk, got %v", res.Status)
		}
		for _, cmd := range *recordedCmds {
			if strings.Contains(cmd, "mkdir") {
				t.Errorf("should not execute mkdir, got: %s", cmd)
			}
		}
	})

	t.Run("Directory absent returns StatusChanged without mkdir in check mode", func(t *testing.T) {
		conn, recordedCmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.Contains(cmd, "[ -d '/opt/data' ]") {
				return "", "", 1
			}
			return "", "", 0
		})

		ctx := withCheckMode(context.Background(), true)
		res, err := p.Execute(ctx, conn, map[string]interface{}{
			"path":  "/opt/data",
			"state": "directory",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Status != plugin.StatusChanged {
			t.Errorf("expected StatusChanged, got %v", res.Status)
		}
		if !strings.Contains(res.Msg, "[check mode]") {
			t.Errorf("expected [check mode] message, got: %s", res.Msg)
		}
		for _, cmd := range *recordedCmds {
			if strings.Contains(cmd, "mkdir") {
				t.Errorf("check mode must not execute mkdir, got: %s", cmd)
			}
		}
	})

	t.Run("File present with absent state returns StatusChanged without rm in check mode", func(t *testing.T) {
		conn, recordedCmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if strings.Contains(cmd, "[ -e /tmp/test.txt ]") {
				return "", "", 0
			}
			return "", "", 0
		})

		ctx := withCheckMode(context.Background(), true)
		res, err := p.Execute(ctx, conn, map[string]interface{}{
			"path":  "/tmp/test.txt",
			"state": "absent",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Status != plugin.StatusChanged {
			t.Errorf("expected StatusChanged, got %v", res.Status)
		}
		if !strings.Contains(res.Msg, "[check mode]") {
			t.Errorf("expected [check mode] message, got: %s", res.Msg)
		}
		for _, cmd := range *recordedCmds {
			if strings.Contains(cmd, "rm -rf") {
				t.Errorf("check mode must not execute rm -rf, got: %s", cmd)
			}
		}
	})
}
