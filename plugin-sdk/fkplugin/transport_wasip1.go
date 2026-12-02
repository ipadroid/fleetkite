//go:build wasip1 && wasm

package fkplugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ipadroid/fleetkite/plugin-sdk/protocol"
)

//go:wasmimport fleetkite get_input
func wasmGetInput() uint32

//go:wasmimport fleetkite host_call
func wasmHostCall(ptr unsafe.Pointer, length uint32) uint32

//go:wasmimport fleetkite host_read
func wasmHostRead(ptr unsafe.Pointer, length uint32) uint32

//go:wasmimport fleetkite set_output
func wasmSetOutput(ptr unsafe.Pointer, length uint32) uint32

// Serve runs one task supplied by the FleetKite Wasm host.
func Serve(handler HandlerFunc, options ...Option) error {
	if handler == nil {
		return errors.New("plugin requires a handler")
	}
	raw, err := wasmRead(wasmGetInput())
	if err != nil {
		return err
	}
	var input protocol.WasmInput
	if err := protocol.DecodeObject(raw, &input); err != nil ||
		input.ProtocolVersion != protocol.WasmVersion || input.ApprovedMethods == nil ||
		input.Deadline.IsZero() || !isJSONObject(input.Args) {
		return wasmFinish(handlerError(ErrCodeInvalidParams, "invalid FleetKite Wasm invocation"))
	}
	// Concurrency options remain valid. WASI serializes each two-part exchange.
	for _, option := range options {
		if option == nil {
			return errors.New("nil plugin option")
		}
		if err := option(&server{}); err != nil {
			return wasmFinish(handlerError(ErrCodeInvalidParams, err.Error()))
		}
	}
	ctx, cancel := context.WithDeadline(context.Background(), input.Deadline)
	defer cancel()
	transport := &wasmTransport{task: ctx}
	reply := invokeHandler(ctx, NewHost(input.Mode, input.ApprovedMethods, transport), input.Args, handler)
	return wasmFinish(reply)
}

func wasmFinish(reply protocol.Reply) error {
	raw, err := json.Marshal(reply)
	if err != nil || len(raw) > MaxFrameBytes {
		raw, _ = json.Marshal(handlerError(ErrCodeInvalidParams, "plugin output exceeds the protocol frame budget"))
	}
	ok := wasmSetOutput(wasmPtr(raw), uint32(len(raw)))
	runtime.KeepAlive(raw)
	if ok != 1 {
		return errors.New("FleetKite rejected plugin output")
	}
	return nil
}

type wasmTransport struct {
	task context.Context
	// Go goroutines can schedule between host_call and host_read.
	exchange sync.Mutex
}

func (t *wasmTransport) CallHost(ctx context.Context, method string, params any, out any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	call := protocol.HostCall{Method: method, Params: raw}
	if deadline, ok := ctx.Deadline(); ok {
		call.Deadline = &deadline
	}
	request, err := json.Marshal(call)
	if err != nil {
		return err
	}
	if len(request) > MaxFrameBytes {
		return ErrFrameTooLarge
	}

	t.exchange.Lock()
	defer t.exchange.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := t.task.Err(); err != nil {
		return err
	}
	size := wasmHostCall(wasmPtr(request), uint32(len(request)))
	runtime.KeepAlive(request)
	raw, err = wasmRead(size)
	if err != nil {
		return err
	}
	var reply protocol.Reply
	if err := protocol.DecodeObject(raw, &reply); err != nil || (reply.Error == nil) == (len(reply.Result) == 0) {
		return &HostRPCError{Code: ErrCodeInternal, Message: "invalid FleetKite Host response"}
	}
	if reply.Error != nil {
		return &HostRPCError{Code: reply.Error.Code, Message: reply.Error.Message}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if out != nil {
		if err := json.Unmarshal(reply.Result, out); err != nil {
			return &HostRPCError{Code: ErrCodeInternal, Message: "invalid FleetKite Host result"}
		}
	}
	return nil
}

func (t *wasmTransport) NotifyHost(method string, params any) error {
	return t.CallHost(t.task, method, params, nil)
}

func wasmRead(size uint32) ([]byte, error) {
	if size == 0 || size > MaxFrameBytes {
		return nil, fmt.Errorf("invalid FleetKite ABI payload size %d", size)
	}
	buffer := make([]byte, size)
	copied := wasmHostRead(wasmPtr(buffer), size)
	runtime.KeepAlive(buffer)
	if copied != size {
		return nil, errors.New("incomplete FleetKite ABI payload")
	}
	return buffer, nil
}

func wasmPtr(value []byte) unsafe.Pointer { return unsafe.Pointer(unsafe.SliceData(value)) }
