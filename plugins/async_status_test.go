package plugins

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestAsyncStatusRejectsLinksAndSpecialFiles(t *testing.T) {
	if _, err := exec.LookPath("mkfifo"); err != nil {
		t.Skip("mkfifo unavailable")
	}
	const jid = "fleetkite_async_123"
	for _, name := range []string{"directory link", "rc link", "dangling rc link", "stdout link", "stdout fifo"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, jid)
			realDir := dir
			if name == "directory link" {
				realDir = filepath.Join(root, "real")
			}
			if err := os.Mkdir(realDir, 0700); err != nil {
				t.Fatal(err)
			}
			for _, file := range []string{"rc", "stdout"} {
				if err := os.WriteFile(filepath.Join(realDir, file), []byte("0\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var err error
			if name == "directory link" {
				err = os.Symlink(realDir, dir)
			} else {
				file := filepath.Join(dir, strings.Fields(strings.TrimPrefix(name, "dangling "))[0])
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
				switch name {
				case "stdout fifo":
					err = exec.Command("mkfifo", file).Run()
				case "dangling rc link":
					err = os.Symlink(filepath.Join(root, "missing"), file)
				default:
					err = os.Symlink(filepath.Join(root, "other"), file)
					if err == nil {
						err = os.WriteFile(filepath.Join(root, "other"), []byte("0\n"), 0600)
					}
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			conn, _ := newMockSSHServer(t, func(command string) (string, string, int) {
				local := strings.ReplaceAll(command, "/tmp/"+jid, dir)
				out, err := exec.CommandContext(ctx, "sh", "-c", local).CombinedOutput()
				if err != nil {
					return "", string(out), 1
				}
				return string(out), "", 0
			})
			result, err := (&AsyncStatusPlugin{}).Execute(ctx, conn, map[string]interface{}{"jid": jid})
			if err == nil || result.Status != plugin.StatusFailed || ctx.Err() != nil {
				t.Fatalf("expected prompt rejection of %s, got result=%+v error=%v context=%v", name, result, err, ctx.Err())
			}
		})
	}
}

func TestAsyncStatusPlugin_RegistrationAndCheckMode(t *testing.T) {
	p, ok := plugin.GetPlugin("async_status")
	if !ok {
		t.Fatal("async_status plugin is not registered")
	}
	if p.Name() != "async_status" {
		t.Fatalf("expected name 'async_status', got %q", p.Name())
	}
	if !plugin.SupportsCheckMode(p) {
		t.Fatal("async_status must support check mode")
	}
}

func TestAsyncStatusPlugin_Validate(t *testing.T) {
	p := &AsyncStatusPlugin{}

	invalidCases := []struct {
		name string
		args map[string]interface{}
	}{
		{"missing jid", map[string]interface{}{}},
		{"empty jid", map[string]interface{}{"jid": ""}},
		{"non-string jid", map[string]interface{}{"jid": 12345}},
		{"path traversal", map[string]interface{}{"jid": "../fleetkite_async_123"}},
		{"missing digits", map[string]interface{}{"jid": "fleetkite_async_"}},
		{"non-digit suffix", map[string]interface{}{"jid": "fleetkite_async_123abc"}},
		{"shell metacharacter", map[string]interface{}{"jid": "fleetkite_async_123;id"}},
		{"trailing newline", map[string]interface{}{"jid": "fleetkite_async_123\n"}},
		{"non-ascii digits", map[string]interface{}{"jid": "fleetkite_async_١٢٣"}},
		{"wrong prefix", map[string]interface{}{"jid": "ansible_async_123"}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := p.Validate(tc.args); err == nil {
				t.Fatalf("expected validation error for %v", tc.args)
			}
		})
	}

	validCases := []map[string]interface{}{
		{"jid": "fleetkite_async_1700000000000000000"},
		{"jid": "{{ job.fleetkite_job_id }}"},
		{"jid": "fleetkite_async_{{ ts }}"},
	}
	for _, args := range validCases {
		if err := p.Validate(args); err != nil {
			t.Fatalf("expected %v to be valid, got %v", args, err)
		}
	}
}

func TestAsyncStatusPlugin_MalformedOrUnresolvedJIDSkipsSSH(t *testing.T) {
	p := &AsyncStatusPlugin{}

	vs := plugin.NewVariableStore()
	vs.Set("bad_jid", "fleetkite_async_123/../../etc/passwd")
	ctx := context.WithValue(context.Background(), plugin.ContextKeyVars, vs)

	for _, args := range []map[string]interface{}{
		{},
		{"jid": ""},
		{"jid": 123},
		{"jid": "../etc/passwd"},
		{"jid": "fleetkite_async_123\n"},
		{"jid": "fleetkite_async_١٢٣"},
		{"jid": "{{ missing.fleetkite_job_id }}"},
		{"jid": "{{ bad_jid }}"},
	} {
		// conn=nil 验证在任何 SSH 操作前就会拦截非法 jid。
		res, err := p.Execute(ctx, nil, args)
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected pre-SSH failure for %v, got res=%+v err=%v", args, res, err)
		}

		if strings.Contains(err.Error(), "passwd") {
			t.Fatalf("invalid jid echoed in diagnostic: %v", err)
		}

		// 再用 mock SSH 确认不会发起任何 SSH 命令。
		conn, recorded := newMockSSHServer(t, func(cmd string) (string, string, int) {
			return "", "", 0
		})
		res, err = p.Execute(ctx, conn, args)
		if err == nil || res.Status != plugin.StatusFailed {
			t.Fatalf("expected pre-SSH failure with conn for %v, got res=%+v err=%v", args, res, err)
		}
		if len(*recorded) != 0 {
			t.Fatalf("expected zero SSH commands for invalid jid %v, got %v", args, *recorded)
		}
	}
}

func TestAsyncStatusPlugin_TemplateAndRunningToCompleted(t *testing.T) {
	p := &AsyncStatusPlugin{}
	const jid = "fleetkite_async_1700000000000000123"

	var probeCount int
	conn, recorded := newMockSSHServer(t, func(cmd string) (string, string, int) {
		switch {
		case strings.Contains(cmd, "if [ ! -d '/tmp/"+jid+"' ]"):
			probeCount++
			if probeCount == 1 {
				return "running\n", "", 0
			}
			return "done\n", "", 0
		case strings.HasSuffix(cmd, "cat '/tmp/"+jid+"/rc'"):
			return "0\n", "", 0
		case strings.HasSuffix(cmd, "cat '/tmp/"+jid+"/stdout'"):
			return "  line1\nline2  \n", "", 0
		default:
			t.Fatalf("unexpected SSH command: %s", cmd)
			return "", "", 1
		}
	})

	vs := plugin.NewVariableStore()
	vs.Set("job", map[string]interface{}{"fleetkite_job_id": jid})
	ctx := context.WithValue(context.Background(), plugin.ContextKeyVars, vs)

	// 第一次查询：作业仍在运行。
	res1, err := p.Execute(ctx, conn, map[string]interface{}{"jid": "{{ job.fleetkite_job_id }}"})
	if err != nil {
		t.Fatalf("running query failed: %v", err)
	}
	if res1.Status != plugin.StatusOk {
		t.Fatalf("expected StatusOk while running, got %q", res1.Status)
	}
	if res1.Data["fleetkite_job_id"] != jid || res1.Data["finished"] != false {
		t.Fatalf("unexpected running data: %+v", res1.Data)
	}

	// 第二次查询：作业已完成。
	res2, err := p.Execute(ctx, conn, map[string]interface{}{"jid": "{{ job.fleetkite_job_id }}"})
	if err != nil {
		t.Fatalf("finished query failed: %v", err)
	}
	if res2.Status != plugin.StatusOk {
		t.Fatalf("expected StatusOk when finished, got %q", res2.Status)
	}
	rc, ok := res2.Data["rc"].(int)
	if !ok || rc != 0 {
		t.Fatalf("expected integer rc=0, got %#v", res2.Data["rc"])
	}
	if res2.Data["fleetkite_job_id"] != jid || res2.Data["finished"] != true || res2.Data["stdout"] != "line1\nline2" {
		t.Fatalf("unexpected finished data: %+v", res2.Data)
	}

	// 第三次重复查询：仍可读出相同结果，且不执行清理或杀进程命令。
	res3, err := p.Execute(ctx, conn, map[string]interface{}{"jid": jid})
	if err != nil {
		t.Fatalf("repeat query failed: %v", err)
	}
	if res3.Data["finished"] != true || res3.Data["rc"] != 0 || res3.Data["stdout"] != "line1\nline2" {
		t.Fatalf("unexpected repeat data: %+v", res3.Data)
	}
	for _, cmd := range *recorded {
		if strings.Contains(cmd, "rm ") || strings.Contains(cmd, "kill ") {
			t.Fatalf("async_status must not mutate or clean up remote job: %s", cmd)
		}
	}
}

func TestAsyncStatusPlugin_NonZeroRCQuerySucceeds(t *testing.T) {
	p := &AsyncStatusPlugin{}
	const jid = "fleetkite_async_1700000000000000456"

	conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
		switch {
		case strings.Contains(cmd, "if [ ! -d '/tmp/"+jid+"' ]"):
			return "done\n", "", 0
		case strings.HasSuffix(cmd, "cat '/tmp/"+jid+"/rc'"):
			return "7\n", "", 0
		case strings.HasSuffix(cmd, "cat '/tmp/"+jid+"/stdout'"):
			return "partial failure\n", "", 0
		default:
			return "", "", 1
		}
	})

	res, err := p.Execute(context.Background(), conn, map[string]interface{}{"jid": jid})
	if err != nil {
		t.Fatalf("query with non-zero job rc must succeed, got err: %v", err)
	}
	if res.Status != plugin.StatusOk {
		t.Fatalf("expected StatusOk, got %q", res.Status)
	}
	rc, ok := res.Data["rc"].(int)
	if !ok || rc != 7 {
		t.Fatalf("expected integer rc=7, got %#v", res.Data["rc"])
	}
	if res.Data["fleetkite_job_id"] != jid || res.Data["finished"] != true || res.Data["stdout"] != "partial failure" {
		t.Fatalf("unexpected result data: %+v", res.Data)
	}
}

func TestAsyncStatusPlugin_UnknownDirectoryAndReadErrors(t *testing.T) {
	p := &AsyncStatusPlugin{}
	const jid = "fleetkite_async_1700000000000000789"

	cases := []struct {
		name    string
		handler func(cmd string) (string, string, int)
	}{
		{
			name: "missing directory",
			handler: func(cmd string) (string, string, int) {
				return "missing\n", "", 0
			},
		},
		{
			name: "unreadable directory",
			handler: func(cmd string) (string, string, int) {
				return "unreadable\n", "", 0
			},
		},
		{
			name: "invalid rc path type",
			handler: func(cmd string) (string, string, int) {
				return "invalid_rc\n", "", 0
			},
		},
		{
			name: "probe command exit failure",
			handler: func(cmd string) (string, string, int) {
				return "", "shell error", 1
			},
		},
		{
			name: "probe unexpected output",
			handler: func(cmd string) (string, string, int) {
				return "unexpected-token\n", "", 0
			},
		},
		{
			name: "rc read IO error",
			handler: func(cmd string) (string, string, int) {
				if strings.Contains(cmd, "cat '/tmp/"+jid+"/rc'") {
					return "", "permission denied", 1
				}
				return "done\n", "", 0
			},
		},
		{
			name: "empty rc file",
			handler: func(cmd string) (string, string, int) {
				if strings.Contains(cmd, "cat '/tmp/"+jid+"/rc'") {
					return "\n", "", 0
				}
				return "done\n", "", 0
			},
		},
		{
			name: "malformed rc file",
			handler: func(cmd string) (string, string, int) {
				if strings.Contains(cmd, "cat '/tmp/"+jid+"/rc'") {
					return "not-an-int\n", "", 0
				}
				return "done\n", "", 0
			},
		},
		{
			name: "stdout read IO error",
			handler: func(cmd string) (string, string, int) {
				if strings.Contains(cmd, "cat '/tmp/"+jid+"/rc'") {
					return "0\n", "", 0
				}
				if strings.Contains(cmd, "cat '/tmp/"+jid+"/stdout'") {
					return "", "no such file", 1
				}
				return "done\n", "", 0
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn, _ := newMockSSHServer(t, tc.handler)
			res, err := p.Execute(context.Background(), conn, map[string]interface{}{"jid": jid})
			if err == nil {
				t.Fatalf("expected error for %s, got res=%+v", tc.name, res)
			}
			if res.Status != plugin.StatusFailed {
				t.Fatalf("expected StatusFailed for %s, got %q", tc.name, res.Status)
			}
			if strings.Contains(err.Error(), "unexpected-token") || strings.Contains(err.Error(), "not-an-int") {
				t.Fatalf("remote response echoed in diagnostic: %v", err)
			}
			if res.Data["finished"] == false {
				t.Fatalf("error must never be disguised as finished=false: %+v", res.Data)
			}
		})
	}
}

func TestAsyncStatusPlugin_CheckModeNoWrites(t *testing.T) {
	p := &AsyncStatusPlugin{}
	const jid = "fleetkite_async_1700000000000000999"

	conn, recorded := newMockSSHServer(t, func(cmd string) (string, string, int) {
		switch {
		case strings.Contains(cmd, "if [ ! -d '/tmp/"+jid+"' ]"):
			return "done\n", "", 0
		case strings.HasSuffix(cmd, "cat '/tmp/"+jid+"/rc'"):
			return "0\n", "", 0
		case strings.HasSuffix(cmd, "cat '/tmp/"+jid+"/stdout'"):
			return "check output\n", "", 0
		default:
			return "", "", 1
		}
	})

	ctx := withCheckMode(context.Background(), true)
	res, err := p.Execute(ctx, conn, map[string]interface{}{"jid": jid})
	if err != nil {
		t.Fatalf("check mode query failed: %v", err)
	}
	if res.Status != plugin.StatusOk || res.Data["finished"] != true || res.Data["rc"] != 0 || res.Data["stdout"] != "check output" {
		t.Fatalf("unexpected check mode result: %+v", res)
	}
	for _, cmd := range *recorded {
		if strings.Contains(cmd, "rm ") || strings.Contains(cmd, "mkdir ") || strings.Contains(cmd, "mv ") || strings.Contains(cmd, "kill ") || strings.Contains(cmd, ">") {
			t.Fatalf("check mode executed write-like command: %s", cmd)
		}
	}
}

func TestAsyncStatusPlugin_RespectsContext(t *testing.T) {
	p := &AsyncStatusPlugin{}
	const jid = "fleetkite_async_1700000000000000321"

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if res, err := p.Execute(canceledCtx, nil, map[string]interface{}{"jid": jid}); err == nil || res.Status != plugin.StatusFailed {
		t.Fatalf("expected error for canceled context, got res=%+v err=%v", res, err)
	}

	started := make(chan struct{})
	var once sync.Once
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })

	conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
		once.Do(func() { close(started) })
		<-release
		return "running\n", "", 0
	})

	timeoutCtx, timeoutCancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer timeoutCancel()

	done := make(chan error, 1)
	go func() {
		_, err := p.Execute(timeoutCtx, conn, map[string]interface{}{"jid": jid})
		done <- err
	}()

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("SSH probe did not start")
	}

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected context deadline error")
		}
	case <-time.After(time.Second):
		t.Fatal("async_status did not unblock on context deadline")
	}
}
