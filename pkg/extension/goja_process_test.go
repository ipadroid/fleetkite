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
	if _, err := isolatedGoja(ctx, guestInvocation{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}
