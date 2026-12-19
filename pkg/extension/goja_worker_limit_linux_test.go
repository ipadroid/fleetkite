//go:build linux

package extension

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func parseProcLimitsAddressSpace(limits string) (cur, max uint64, err error) {
	for _, line := range strings.Split(limits, "\n") {
		if !strings.HasPrefix(line, "Max address space") {
			continue
		}
		rest := strings.TrimPrefix(line, "Max address space")
		fields := strings.Fields(rest)
		if len(fields) < 2 {
			return 0, 0, fmt.Errorf("unexpected Max address space line: %q", line)
		}
		parseField := func(s string) (uint64, error) {
			if s == "unlimited" {
				return unix.RLIM_INFINITY, nil
			}
			return strconv.ParseUint(s, 10, 64)
		}
		cur, err = parseField(fields[0])
		if err != nil {
			return 0, 0, err
		}
		max, err = parseField(fields[1])
		if err != nil {
			return 0, 0, err
		}
		return cur, max, nil
	}
	return 0, 0, fmt.Errorf("Max address space line not found")
}

func TestGojaWorkerSubprocessAddressSpaceLimit(t *testing.T) {
	var hostBefore unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_AS, &hostBefore); err != nil {
		t.Fatalf("get host RLIMIT_AS before: %v", err)
	}

	pool := gojaPool{slots: make(chan struct{}, 1)}
	w, err := pool.take()
	if err != nil {
		t.Fatalf("start worker: %v", err)
	}
	t.Cleanup(func() {
		pool.mu.Lock()
		defer pool.mu.Unlock()
		for _, idle := range pool.idle {
			if idle.idle != nil {
				idle.idle.Stop()
				idle.idle = nil
			}
			idle.stop()
		}
		pool.idle = nil
	})
	pool.put(w)

	// 先完成一次极简请求，确保子进程 init() 中的 applyWorkerAddressSpaceLimit 已执行完毕。
	selected := runtimeFixture(t, `module.exports = () => ({message:"ok"})`)
	prepared, err := selected.Prepare(Invocation{})
	if err != nil {
		t.Fatalf("prepare fixture: %v", err)
	}
	if out, err := prepared.invoke(t.Context(), nil, pool.run); err != nil || out.Message != "ok" {
		t.Fatalf("worker invoke failed: out=%+v err=%v", out, err)
	}

	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/limits", w.cmd.Process.Pid))
	if err != nil {
		t.Fatalf("read worker /proc/limits: %v", err)
	}
	workerCur, workerMax, err := parseProcLimitsAddressSpace(string(raw))
	if err != nil {
		t.Fatalf("parse worker /proc/limits: %v", err)
	}
	t.Logf("worker RLIMIT_AS soft=%d hard=%d, parent=%+v", workerCur, workerMax, hostBefore)
	if workerCur > workerMax || workerMax == unix.RLIM_INFINITY {
		t.Fatalf("expected finite worker RLIMIT_AS limits, got %d/%d", workerCur, workerMax)
	}
	if hostBefore.Cur != unix.RLIM_INFINITY && workerCur > hostBefore.Cur {
		t.Fatalf("worker soft limit %d raised above host soft limit %d", workerCur, hostBefore.Cur)
	}
	if hostBefore.Max != unix.RLIM_INFINITY && (workerMax == unix.RLIM_INFINITY || workerMax > hostBefore.Max) {
		t.Fatalf("worker hard limit %d raised above host hard limit %d", workerMax, hostBefore.Max)
	}

	var hostAfter unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_AS, &hostAfter); err != nil {
		t.Fatalf("get host RLIMIT_AS after: %v", err)
	}
	if hostAfter != hostBefore {
		t.Fatalf("host RLIMIT_AS changed: before=%+v after=%+v", hostBefore, hostAfter)
	}
}

func TestGojaWorkerLowerInheritedAddressSpaceLimit(t *testing.T) {
	if os.Getenv("FLEETKITE_TEST_LOWER_RLIMIT_CHILD") == "1" {
		raw, err := os.ReadFile("/proc/self/statm")
		if err != nil {
			t.Fatalf("read child statm: %v", err)
		}
		baseline, err := parseProcStatmVirtualBytes(string(raw), uint64(os.Getpagesize()))
		if err != nil {
			t.Fatalf("parse child statm: %v", err)
		}
		// 仅在隔离子进程内设置一个低于 baseline + 512 MiB 的继承限制。
		lower := baseline + (64 << 20)
		var cur unix.Rlimit
		if err := unix.Getrlimit(unix.RLIMIT_AS, &cur); err != nil {
			t.Fatalf("get child RLIMIT_AS: %v", err)
		}
		lower = min(lower, cur.Cur, cur.Max)
		preset := unix.Rlimit{Cur: lower, Max: lower}
		if err := unix.Setrlimit(unix.RLIMIT_AS, &preset); err != nil {
			t.Fatalf("set child lower RLIMIT_AS: %v", err)
		}
		if err := applyWorkerAddressSpaceLimit(); err != nil {
			t.Fatalf("applyWorkerAddressSpaceLimit under lower limit: %v", err)
		}
		var after unix.Rlimit
		if err := unix.Getrlimit(unix.RLIMIT_AS, &after); err != nil {
			t.Fatalf("get child RLIMIT_AS after: %v", err)
		}
		if after != preset {
			t.Fatalf("lower inherited RLIMIT_AS was modified: preset=%+v after=%+v", preset, after)
		}
		return
	}

	var hostBefore unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_AS, &hostBefore); err != nil {
		t.Fatalf("get host RLIMIT_AS before: %v", err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestGojaWorkerLowerInheritedAddressSpaceLimit$")
	cmd.Env = append(os.Environ(), "FLEETKITE_TEST_LOWER_RLIMIT_CHILD=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("isolated child test failed: %v\n%s", err, out)
	}
	var hostAfter unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_AS, &hostAfter); err != nil {
		t.Fatalf("get host RLIMIT_AS after: %v", err)
	}
	if hostAfter != hostBefore {
		t.Fatalf("host RLIMIT_AS changed after child test: before=%+v after=%+v", hostBefore, hostAfter)
	}
}
