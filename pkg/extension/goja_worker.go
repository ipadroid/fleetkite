package extension

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"runtime/metrics"
	"time"

	"github.com/ipadroid/fleetkite/plugin-sdk/protocol"
)

// Private protocol between two copies of the same executable. No plugin
// executable, approval scopes, host credentials or paths cross the pipe.
const (
	workerArg              = "--fleetkite-internal-goja-worker"
	workerEnv              = "FLEETKITE_INTERNAL_GOJA"
	workerMemoryExit       = 79
	workerAddressSpaceExit = 80
	workerHeapBudget       = 128 << 20
	maxWorkerFrame         = 2 << 20 // 1 MiB args plus base64-encoded 512 KiB entry
)

type workerRequest struct {
	Version, Entry       string
	Source               []byte
	Permissions, Methods []string
	Input                protocol.RunParams
}

type workerEvent struct {
	Method string          `json:",omitempty"`
	Params json.RawMessage `json:",omitempty"`
	Error  string          `json:",omitempty"`
	Script bool            `json:",omitempty"`
	Output json.RawMessage `json:",omitempty"`
}

// Reject oversized frames before allocation. Framing avoids buffering a
// second request when a guest fails or the host aborts the current call.
func readWorkerFrame(r io.Reader, dst any) error {
	var size uint32
	if err := binary.Read(r, binary.BigEndian, &size); err != nil {
		return err
	}
	if size == 0 || size > maxWorkerFrame {
		return errors.New("invalid Goja worker frame size")
	}
	raw := make([]byte, size)
	if _, err := io.ReadFull(r, raw); err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}

func writeWorkerFrame(w io.Writer, value any) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return err
	}
	if b.Len() > maxWorkerFrame {
		return errors.New("Goja worker frame too large")
	}
	if err := binary.Write(w, binary.BigEndian, uint32(b.Len())); err != nil {
		return err
	}
	_, err := b.WriteTo(w)
	return err
}

// The library is also embedded in other binaries. Re-enter only on the
// private child invocation, before running the embedding application's main.
func init() {
	if len(os.Args) != 2 || os.Args[1] != workerArg || os.Getenv(workerEnv) != "1" {
		return
	}
	debug.SetMemoryLimit(96 << 20)
	// 已确认 worker 身份且尚未读取任何插件前，应用 OS 级虚拟地址空间上限（Linux）。
	if err := applyWorkerAddressSpaceLimit(); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "goja worker address-space limit failed: %v\n", err)
		os.Exit(workerAddressSpaceExit)
	}

	if err := serveGoja(os.Stdin, os.Stdout); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

// This is a sampled limit, not an OS address-space quota. Only the disposable
// worker adjusts GC policy or exits on excess heap usage.
func checkWorkerHeap() {
	samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(samples)
	if samples[0].Value.Uint64() > workerHeapBudget {
		os.Exit(workerMemoryExit)
	}
}

func runWorkerRequest(req workerRequest, in io.Reader, out io.Writer) workerEvent {
	// Stop the watchdog before returning to the idle pool. A worker that
	// exceeds its budget must not publish a result or fail the next caller.
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				checkWorkerHeap()
			case <-done:
				return
			}
		}
	}()
	event := req.execute(in, out)
	close(done)
	<-stopped
	checkWorkerHeap()
	return event
}

func serveGoja(in io.Reader, out io.Writer) error {
	for {
		var req workerRequest
		if err := readWorkerFrame(in, &req); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		// Even if the parent goes away during guest execution, the worker expires.
		expiry := time.AfterFunc(MaxInvocationDuration+time.Second, func() { os.Exit(1) })
		event := runWorkerRequest(req, in, out)
		expiry.Stop()
		if err := writeWorkerFrame(out, event); err != nil {
			return err
		}
	}
}

func (req workerRequest) execute(in io.Reader, out io.Writer) workerEvent {
	dispatch := make(hostDispatcher)
	for _, name := range req.Methods {
		dispatch[name] = func(_ context.Context, raw json.RawMessage) (any, error) {
			checkWorkerHeap()
			if len(raw) > maxJSValue {
				return nil, errors.New("Goja Host request too large")
			}
			if err := writeWorkerFrame(out, workerEvent{Method: name, Params: raw}); err != nil {
				return nil, err
			}
			var reply json.RawMessage
			if err := readWorkerFrame(in, &reply); err != nil {
				return nil, err
			}
			return reply, nil
		}
	}
	bundle := VerifiedBundle{
		Manifest: Manifest{APIVersion: req.Version, Runtime: RuntimeSpec{Type: "goja", Entry: req.Entry}, Permissions: req.Permissions},
		files:    map[string][]byte{req.Entry: req.Source},
	}
	result, err := runGoja(context.Background(), guestInvocation{bundle: bundle, input: req.Input, dispatch: dispatch})
	if err != nil {
		var script *ScriptError
		return workerEvent{Error: fmt.Sprintf("%.16384s", err.Error()), Script: errors.As(err, &script)}
	}
	return workerEvent{Output: result}
}
