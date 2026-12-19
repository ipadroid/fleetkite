package extension

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ipadroid/fleetkite/plugin-sdk/protocol"
)

// A worker owns at most one VM at a time. Retain compiled code between
// invocations, never a host dispatcher or VM. Stop idle workers promptly.
type gojaProcess struct {
	cmd    *exec.Cmd
	input  io.WriteCloser
	output io.ReadCloser
	idle   *time.Timer
}

type gojaPool struct {
	slots   chan struct{}
	metrics *gojaPoolMetrics
	mu      sync.Mutex
	idle    []*gojaProcess
}

// maxGojaWorkers 限制进程内同时执行的隔离 Goja 子进程调用数。
const maxGojaWorkers = 4

var workers = gojaPool{
	slots:   make(chan struct{}, maxGojaWorkers),
	metrics: &globalGojaMetrics,
}

func (p *gojaPool) take() (*gojaProcess, error) {
	p.mu.Lock()
	if n := len(p.idle); n > 0 {
		w := p.idle[n-1]
		p.idle = p.idle[:n-1]
		w.idle.Stop()
		w.idle = nil
		p.mu.Unlock()
		return w, nil
	}
	p.mu.Unlock()
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, workerArg)
	cmd.Env = []string{workerEnv + "=1", "GOMAXPROCS=2", "GORACE=atexit_sleep_ms=0"}
	if runtime.GOOS == "windows" {
		cmd.Env = append(cmd.Env, "SYSTEMROOT="+os.Getenv("SYSTEMROOT"))
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &gojaProcess{cmd: cmd, input: in, output: out}, nil
}

func (p *gojaPool) put(w *gojaProcess) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.idle = append(p.idle, w)
	var timer *time.Timer
	timer = time.AfterFunc(30*time.Second, func() {
		p.mu.Lock()
		if w.idle != timer {
			p.mu.Unlock()
			return
		}
		i := slices.Index(p.idle, w)
		p.idle = slices.Delete(p.idle, i, i+1)
		p.mu.Unlock()
		w.stop()
	})
	w.idle = timer
}

func (w *gojaProcess) stop() {
	_ = w.cmd.Process.Kill()
	_ = w.cmd.Wait()
}

func (p *gojaPool) run(ctx context.Context, guest guestInvocation) (result Output, failure error) {
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	case <-ctx.Done():
		return Output{}, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	// 先计入累计执行再标记活跃，退出时先计入失败再减少活跃，避免快照出现反向瞬态。
	if p.metrics != nil {
		p.metrics.executions.Add(1)
		p.metrics.active.Add(1)
		defer func() {
			if failure != nil {
				p.metrics.failures.Add(1)
			}
			p.metrics.active.Add(-1)
		}()
	}
	w, err := p.take()
	if err != nil {
		return Output{}, fmt.Errorf("start isolated Goja worker: %w", err)
	}
	// Never put a canceled worker back into the pool. Join the cancellation
	// callback before Wait so a late kill cannot affect a later invocation.
	killed := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { defer close(killed); _ = w.cmd.Process.Kill() })
	reusable := false
	defer func() {
		if !stop() {
			<-killed
			reusable = false
		}
		if reusable {
			p.put(w)
		} else {
			w.stop()
			if w.cmd.ProcessState != nil {
				switch w.cmd.ProcessState.ExitCode() {
				case workerMemoryExit:
					failure = fmt.Errorf("isolated Goja worker exceeded the heap budget: %w", failure)
					if p.metrics != nil {
						p.metrics.memoryLimitExits.Add(1)
					}
				case workerAddressSpaceExit:
					failure = fmt.Errorf("isolated Goja worker failed to apply virtual address space limit: %w", failure)
					if p.metrics != nil {
						p.metrics.addressSpaceExits.Add(1)
					}
				}
			}
		}
	}()
	event, err := w.invoke(ctx, guest)
	if err != nil {
		return Output{}, err
	}
	if event.Error != "" {
		reusable = true
		err = errors.New(event.Error)
		if event.Script {
			err = &ScriptError{err}
		}
		return Output{}, err
	}
	if len(event.Output) == 0 || event.Output[0] != '{' {
		return Output{}, errors.New("missing Goja worker output")
	}
	output, err := decodeGojaOutput(string(event.Output), guest.bundle.Manifest.APIVersion)
	reusable = err == nil
	return output, err
}

func (w *gojaProcess) invoke(ctx context.Context, guest guestInvocation) (workerEvent, error) {
	manifest := guest.bundle.Manifest
	entry := manifest.Runtime.Entry
	// std is evaluated in the worker and never forwarded to the parent.
	methods := slices.DeleteFunc(guest.dispatch.names(), func(s string) bool { return strings.HasPrefix(s, "host.std.") })
	req := workerRequest{Version: manifest.APIVersion, Entry: entry, Source: guest.bundle.files[entry], Permissions: manifest.Permissions, Methods: methods, Input: guest.input}
	if err := writeWorkerFrame(w.input, req); err != nil {
		return workerEvent{}, fmt.Errorf("send Goja invocation: %w", err)
	}
	for calls := 0; ; calls++ {
		var event workerEvent
		if err := readWorkerFrame(w.output, &event); err != nil {
			return workerEvent{}, fmt.Errorf("isolated Goja worker failed: %w", err)
		}
		if event.Method == "" {
			return event, nil
		}
		if calls >= protocol.MaxHostCalls || len(event.Params) > maxJSValue || !slices.Contains(methods, event.Method) {
			return workerEvent{}, errors.New("invalid or over-budget Goja Host call")
		}
		// Treat Host failure as terminal. Keep the original error identity and
		// do not replay a request whose side effects may already have happened.
		value, err := guest.dispatch.call(ctx, event.Method, event.Params)
		if err != nil {
			return workerEvent{}, err
		}
		if event.Method == "host.bundle.readAsset" {
			asset, ok := value.(map[string]string)
			if !ok {
				return workerEvent{}, errors.New("invalid asset response")
			}
			value = asset["content"]
		}
		raw, err := json.Marshal(value)
		if err != nil {
			return workerEvent{}, err
		}
		if len(raw) > maxJSValue {
			return workerEvent{}, fmt.Errorf("plugin value exceeds %d bytes", maxJSValue)
		}
		if err := writeWorkerFrame(w.input, json.RawMessage(raw)); err != nil {
			return workerEvent{}, fmt.Errorf("send Goja Host response: %w", err)
		}
	}
}
