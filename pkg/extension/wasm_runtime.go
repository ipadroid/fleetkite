package extension

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ipadroid/fleetkite/plugin-sdk/protocol"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
)

const (
	wasmMemoryPages    = 2048
	maxWasmDiagnostics = 64 << 10
	maxCompiledWasm    = 8
	maxWasmExecutions  = 4
)

type Wasm struct{}

var sharedWasm = sync.OnceValues(func() (*wasmEngine, error) { return newWasmEngine(context.Background()) })

func (Wasm) Execute(ctx context.Context, selected Selected, input Invocation, host HostAPI) (Output, error) {
	return executeRuntime(ctx, WasmRuntimeType, selected, input, host)
}

// Limit the number of simultaneously live linear memories independently
// of the compilation cache and the Goja process pool.
var wasmSlots = make(chan struct{}, maxWasmExecutions)

func runWasm(ctx context.Context, guest guestInvocation) (result Output, failure error) {
	select {
	case wasmSlots <- struct{}{}:
		defer func() { <-wasmSlots }()
	case <-ctx.Done():
		return Output{}, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	// 先计入累计执行再标记活跃，退出时先计入失败再减少活跃。
	globalWasmMetrics.executions.Add(1)
	globalWasmMetrics.active.Add(1)
	defer func() {
		if failure != nil {
			globalWasmMetrics.failures.Add(1)
		}
		globalWasmMetrics.active.Add(-1)
	}()
	engine, err := sharedWasm()
	if err != nil {
		return Output{}, err
	}
	output, diagnostic, err := engine.execute(ctx, guest.bundle, guest.input, guest.dispatch)
	if diagnostic != "" {
		if sink, ok := guest.host.(hostLog); ok {
			sink.PluginLog(ctx, "debug", diagnostic)
		}
	}
	return output, err
}

type wasmEngine struct {
	runtime wazero.Runtime
	compile chan struct{}
	mu      sync.Mutex
	clock   uint64
	modules map[string]*compiledWasm
}

type compiledWasm struct {
	module  wazero.CompiledModule
	lastUse uint64
	users   int
}

func newWasmEngine(ctx context.Context) (*wasmEngine, error) {
	// Interpreter avoids JIT entitlements in the signed macOS desktop binary.
	cfg := wazero.NewRuntimeConfigInterpreter().
		WithMemoryLimitPages(wasmMemoryPages).
		WithCloseOnContextDone(true).
		WithDebugInfoEnabled(false)
	rt := wazero.NewRuntimeWithConfig(ctx, cfg)
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, rt); err != nil {
		_ = rt.Close(ctx)
		return nil, err
	}
	engine := &wasmEngine{runtime: rt, compile: make(chan struct{}, 1), modules: make(map[string]*compiledWasm)}
	_, err := rt.NewHostModuleBuilder("fleetkite").
		NewFunctionBuilder().WithFunc(wasmGetInput).Export("get_input").
		NewFunctionBuilder().WithFunc(wasmHostCall).Export("host_call").
		NewFunctionBuilder().WithFunc(wasmHostRead).Export("host_read").
		NewFunctionBuilder().WithFunc(wasmSetOutput).Export("set_output").
		Instantiate(ctx)
	if err != nil {
		_ = rt.Close(ctx)
		return nil, err
	}
	return engine, nil
}

func (e *wasmEngine) acquire(ctx context.Context, bundle VerifiedBundle) (wazero.CompiledModule, func(), error) {
	acquireCached := func() *compiledWasm {
		e.mu.Lock()
		defer e.mu.Unlock()
		cached := e.modules[bundle.Digest]
		if cached != nil {
			e.clock++
			cached.lastUse = e.clock
			cached.users++
		}
		return cached
	}
	if cached := acquireCached(); cached != nil {
		return cached.module, func() { e.release(cached) }, nil
	}
	select {
	case e.compile <- struct{}{}:
		defer func() { <-e.compile }()
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	if cached := acquireCached(); cached != nil {
		return cached.module, func() { e.release(cached) }, nil
	}
	data, err := prepareWasmBinary(bundle.files[bundle.Manifest.Runtime.Entry])
	if err != nil {
		return nil, nil, err
	}
	module, err := e.runtime.CompileModule(ctx, data)
	if err != nil {
		return nil, nil, fmt.Errorf("compile Wasm plugin: %w", err)
	}
	entry := module.ExportedFunctions()["_start"]
	if entry == nil || len(entry.ParamTypes()) != 0 || len(entry.ResultTypes()) != 0 {
		_ = module.Close(context.Background())
		return nil, nil, errors.New("Wasm plugin requires a WASI command entry point _start")
	}
	e.mu.Lock()
	if len(e.modules) >= maxCompiledWasm {
		var oldestKey string
		var oldest *compiledWasm
		for key, cached := range e.modules {
			if cached.users == 0 && (oldest == nil || cached.lastUse < oldest.lastUse) {
				oldestKey, oldest = key, cached
			}
		}
		if oldest == nil {
			e.mu.Unlock()
			return module, func() { _ = module.Close(context.Background()) }, nil
		}
		delete(e.modules, oldestKey)
		_ = oldest.module.Close(context.Background())
	}
	e.clock++
	cached := &compiledWasm{module: module, lastUse: e.clock, users: 1}
	e.modules[bundle.Digest] = cached
	e.mu.Unlock()
	return module, func() { e.release(cached) }, nil
}

func (e *wasmEngine) release(cached *compiledWasm) {
	e.mu.Lock()
	cached.users--
	e.mu.Unlock()
}

type wasmTaskKey struct{}

type wasmTask struct {
	dispatch  hostDispatcher
	input     []byte
	pending   []byte
	output    []byte
	active    bool
	inputRead bool
	calls     int
	fatal     error
}

func wasmTaskFrom(ctx context.Context) *wasmTask {
	task, _ := ctx.Value(wasmTaskKey{}).(*wasmTask)
	return task
}

func (t *wasmTask) fail(err error) uint32 {
	if t.fatal == nil {
		t.fatal = err
	}
	return 0
}

func wasmGetInput(ctx context.Context) uint32 {
	task := wasmTaskFrom(ctx)
	if task == nil {
		return 0
	}
	if task.fatal != nil || !task.active || task.inputRead || len(task.pending) != 0 || task.output != nil {
		return task.fail(errors.New("invalid Wasm get_input sequence"))
	}
	task.pending = task.input
	task.input = nil
	task.inputRead = true
	return uint32(len(task.pending))
}

func wasmHostCall(ctx context.Context, module api.Module, ptr, size uint32) uint32 {
	task := wasmTaskFrom(ctx)
	if task == nil {
		return 0
	}
	if task.fatal != nil || !task.active || !task.inputRead || len(task.pending) != 0 || task.output != nil {
		return task.fail(errors.New("invalid Wasm host_call sequence"))
	}
	task.calls++
	if task.calls > protocol.MaxHostCalls {
		return task.fail(errors.New("Wasm plugin exceeded the Host call budget"))
	}
	raw, err := readWasmMemory(module, ptr, size)
	if err != nil {
		return task.fail(err)
	}
	var call protocol.HostCall
	if err := readJSON(bytes.NewReader(raw), &call); err != nil || len(call.Params) == 0 || len(call.Method) > 128 || !strings.HasPrefix(call.Method, "host.") {
		return task.fail(errors.New("invalid Wasm Host request"))
	}
	if call.Deadline != nil {
		callCtx, cancel := context.WithDeadline(ctx, *call.Deadline)
		defer cancel()
		ctx = callCtx
	}
	value, err := task.dispatch.call(ctx, call.Method, call.Params)
	var reply protocol.Reply
	if err != nil {
		task.fail(err)
		// The executor records and redacts the underlying failure.
		reply.Error = &protocol.Error{Code: protocol.Internal, Message: "FleetKite Host call failed"}
	} else {
		reply.Result, err = json.Marshal(value)
		if err != nil {
			return task.fail(errors.New("encode Wasm Host result"))
		}
	}
	result, err := json.Marshal(reply)
	if err != nil || len(result) > protocol.MaxFrameBytes {
		return task.fail(errors.New("Wasm Host response exceeds the payload budget"))
	}
	task.pending = result
	return uint32(len(result))
}

func wasmHostRead(ctx context.Context, module api.Module, ptr, size uint32) uint32 {
	task := wasmTaskFrom(ctx)
	if task == nil {
		return 0
	}
	if !task.active || len(task.pending) == 0 || size != uint32(len(task.pending)) {
		return task.fail(errors.New("invalid Wasm host_read sequence or buffer length"))
	}
	memory := module.ExportedMemory("memory")
	if memory == nil || !memory.Write(ptr, task.pending) {
		return task.fail(errors.New("invalid Wasm response memory range"))
	}
	task.pending = nil
	return size
}

func wasmSetOutput(ctx context.Context, module api.Module, ptr, size uint32) uint32 {
	task := wasmTaskFrom(ctx)
	if task == nil {
		return 0
	}
	if !task.active || !task.inputRead || len(task.pending) != 0 || task.output != nil {
		return task.fail(errors.New("invalid Wasm set_output sequence"))
	}
	raw, err := readWasmMemory(module, ptr, size)
	if err != nil {
		return task.fail(err)
	}
	task.output = bytes.Clone(raw)
	return 1
}

func readWasmMemory(module api.Module, ptr, size uint32) ([]byte, error) {
	if size == 0 || size > protocol.MaxFrameBytes {
		return nil, errors.New("invalid Wasm payload size")
	}
	memory := module.ExportedMemory("memory")
	if memory == nil {
		return nil, errors.New("Wasm module has no linear memory")
	}
	raw, ok := memory.Read(ptr, size)
	if !ok {
		return nil, errors.New("invalid Wasm request memory range")
	}
	return raw, nil
}

// Execute starts a fresh instance after validating its WASI command entry point.
func (e *wasmEngine) execute(ctx context.Context, bundle VerifiedBundle, invocation protocol.RunParams, dispatch hostDispatcher) (Output, string, error) {
	deadline, ok := ctx.Deadline()
	if !ok {
		return Output{}, "", errors.New("missing Wasm task deadline")
	}
	input, err := json.Marshal(protocol.WasmInput{
		ProtocolVersion: protocol.WasmVersion, ApprovedMethods: dispatch.names(), Args: invocation.Args,
		Mode: invocation.Mode, Deadline: deadline,
	})
	if err != nil || len(input) > protocol.MaxFrameBytes {
		return Output{}, "", errors.New("Wasm invocation exceeds the payload budget")
	}
	compiled, release, err := e.acquire(ctx, bundle)
	if err != nil {
		return Output{}, "", err
	}
	defer release()
	task := &wasmTask{dispatch: dispatch, input: input}
	ctx = context.WithValue(ctx, wasmTaskKey{}, task)
	diagnostics := &wasmDiagnostics{}
	config := wazero.NewModuleConfig().WithName("").WithStartFunctions().
		WithStdout(diagnostics).WithStderr(diagnostics).
		WithRandSource(rand.Reader).WithSysWalltime().WithSysNanotime().
		WithNanosleep(func(ns int64) {
			if ns <= 0 {
				return
			}
			timer := time.NewTimer(time.Duration(ns))
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-ctx.Done():
			}
		})
	// A Wasm start section can run during instantiation. The bridge is enabled
	// only for the explicit WASI command entry point.
	module, err := e.runtime.InstantiateModule(ctx, compiled, config)
	if module != nil {
		defer module.Close(context.Background())
	}
	if err == nil && task.fatal == nil {
		task.active = true
		_, err = module.ExportedFunction("_start").Call(ctx)
		task.active = false
	}
	log := diagnostics.String()
	if ctx.Err() != nil {
		return Output{}, log, ctx.Err()
	}
	if task.fatal != nil {
		return Output{}, log, task.fatal
	}
	var exit *sys.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 0) {
		return Output{}, log, fmt.Errorf("Wasm guest execution failed: %w", err)
	}
	output, err := decodeWasmOutput(task.output)
	return output, log, err
}

func decodeWasmOutput(raw []byte) (Output, error) {
	var reply protocol.Reply
	if len(raw) == 0 || raw[0] != '{' || readJSON(bytes.NewReader(raw), &reply) != nil ||
		(reply.Error != nil) == (len(reply.Result) != 0) {
		return Output{}, errors.New("Wasm plugin did not submit a valid terminal result")
	}
	if reply.Error != nil {
		failure := fmt.Errorf("Wasm plugin [%d]: %s", reply.Error.Code, reply.Error.Message)
		if reply.Error.Code == protocol.BusinessFailure {
			return Output{}, &ScriptError{cause: failure}
		}
		return Output{}, failure
	}
	var output Output
	if reply.Result[0] != '{' || readJSON(bytes.NewReader(reply.Result), &output) != nil {
		return Output{}, errors.New("invalid Wasm plugin result object")
	}
	for _, key := range []string{"status", "msg", "diff", "host_operations"} {
		if _, exists := output.Data[key]; exists {
			return Output{}, fmt.Errorf("Wasm output data uses reserved key %q", key)
		}
	}
	if _, err := inJSONDomain(output.Data); err != nil {
		return Output{}, err
	}
	return output, nil
}

type wasmDiagnostics struct {
	buffer    bytes.Buffer
	truncated bool
}

func (w *wasmDiagnostics) Write(p []byte) (int, error) {
	if !w.truncated {
		if len(p) > maxWasmDiagnostics-w.buffer.Len() {
			w.truncated = true
			w.buffer.Reset()
		} else {
			_, _ = w.buffer.Write(p)
		}
	}
	return len(p), nil
}
func (w *wasmDiagnostics) String() string {
	if w.truncated {
		return "Wasm diagnostics omitted because output exceeded 64 KiB"
	}
	return w.buffer.String()
}
