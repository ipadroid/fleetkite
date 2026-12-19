package extension

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestGojaWorkerHeapLimit(t *testing.T) {
	// Keep the allocation reachable until the worker is retired. The rest
	// of the suite runs in the parent and must remain usable.
	selected := runtimeFixture(t, `module.exports = () => { const buf = new Uint8Array(130 * 1024 * 1024); for (;;) { buf[0]++ } }`)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	if _, err := selected.Execute(ctx, Invocation{}, nil); err == nil || !strings.Contains(err.Error(), "heap budget") {
		t.Fatalf("heap failure: %v", err)
	}
	good := runtimeFixture(t, `module.exports = () => ({message:"after"})`)
	if out, err := good.Execute(t.Context(), Invocation{}, nil); err != nil || out.Message != "after" {
		t.Fatalf("recovery: %v %v", out, err)
	}
}

func TestGojaWorkerFrames(t *testing.T) {
	var data bytes.Buffer
	for _, size := range []uint32{0, maxWorkerFrame + 1, 100} {
		data.Reset()
		if err := binary.Write(&data, binary.BigEndian, size); err != nil {
			t.Fatal(err)
		}
		var dst workerEvent
		if err := readWorkerFrame(&data, &dst); err == nil {
			t.Fatalf("accepted %d", size)
		}
	}
	data.Reset()
	if err := writeWorkerFrame(&data, strings.Repeat("x", maxWorkerFrame)); err == nil || data.Len() != 0 {
		t.Fatal("partial oversized write")
	}
}

func TestGojaWorkerReusesProcessOnly(t *testing.T) {
	var pool gojaPool
	w, err := pool.take()
	if err != nil {
		t.Fatal(err)
	}
	defer w.stop()
	if w.cmd.Process.Pid == os.Getpid() {
		t.Fatal("guest running inside parent")
	}
	for _, v := range w.cmd.Env {
		if !strings.HasPrefix(v, workerEnv+"=") && !strings.HasPrefix(v, "SYSTEMROOT=") && !strings.HasPrefix(v, "GOMAXPROCS=") && !strings.HasPrefix(v, "GORACE=") {
			t.Fatal("unexpected inherited environment")
		}
	}
	pool.put(w)
	got, err := pool.take()
	if err != nil || got != w {
		t.Fatalf("reuse %p %v", got, err)
	}
}

func TestWasmCanceledQueue(t *testing.T) {
	for i := 0; i < cap(wasmSlots); i++ {
		wasmSlots <- struct{}{}
		defer func() { <-wasmSlots }()
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := runWasm(ctx, guestInvocation{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestGojaWorkerCanceledQueue(t *testing.T) {
	for i := 0; i < cap(workers.slots); i++ {
		workers.slots <- struct{}{}
		defer func() { <-workers.slots }()
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := workers.run(ctx, guestInvocation{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

type lostReplyHost struct {
	testHost
	worker  *gojaProcess
	writes  []TextRequest
	killErr error
}

func (h *lostReplyHost) EnsureText(_ context.Context, req TextRequest) (TextOutcome, error) {
	// Model a committed write whose acknowledgement cannot reach the guest.
	h.writes = append(h.writes, req)
	h.killErr = h.worker.cmd.Process.Kill()
	return TextOutcome{Action: "write", Applied: true}, nil
}

func TestGojaWorkerLostWriteReply(t *testing.T) {
	selected := runtimeFixture(t, `module.exports = h => {
		h.text.ensure({root:"data", path:"file", content:"once"});
		return {message:"committed"};
	}`, TextEnsure)
	selected.Approval.TextRoots = []TextRoots{{
		Target: Target{Address: "example.invalid", User: "test", Port: 22},
		Roots:  map[string]string{"data": "/data"},
	}}
	if _, err := selected.authorizedGuest(t.Context()); err != nil {
		t.Fatal(err)
	}
	write, err := selected.Prepare(Invocation{})
	if err != nil {
		t.Fatal(err)
	}
	probe, err := runtimeFixture(t, `module.exports = () => ({message:"ready"})`).Prepare(Invocation{})
	if err != nil {
		t.Fatal(err)
	}
	pool := gojaPool{slots: make(chan struct{}, 1)}
	w, err := pool.take()
	if err != nil {
		t.Fatal(err)
	}
	pool.put(w)
	t.Cleanup(func() {
		pool.mu.Lock()
		defer pool.mu.Unlock()
		for _, idle := range pool.idle {
			idle.idle.Stop()
			idle.idle = nil
			idle.stop()
		}
		pool.idle = nil
	})
	host := &lostReplyHost{worker: w}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	out, err := write.invoke(ctx, host, pool.run)
	if err == nil || ctx.Err() != nil || out.Message != "" || out.Data != nil || host.killErr != nil {
		t.Fatalf("lost reply: output=%+v err=%v context=%v kill=%v", out, err, ctx.Err(), host.killErr)
	}
	if len(host.writes) != 1 || host.writes[0] != (TextRequest{Root: "data", Path: "file", Content: "once"}) {
		t.Fatalf("unexpected writes: %+v", host.writes)
	}
	if w.cmd.ProcessState == nil || len(pool.slots) != 0 {
		t.Fatal("dead worker was not reaped or slot was not released")
	}
	if out, err = probe.invoke(ctx, nil, pool.run); err != nil || out.Message != "ready" {
		t.Fatalf("pool did not recover: %+v, %v", out, err)
	}
}
