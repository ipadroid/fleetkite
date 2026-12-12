package fkplugin

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ipadroid/fleetkite/plugin-sdk/protocol"
)

type HandlerFunc func(context.Context, *Host, json.RawMessage) (Output, error)
type TypedHandlerFunc[A any] func(context.Context, *Host, A) (Output, error)

type Option func(*server) error

func WithMaxInFlightHostCalls(limit int) Option {
	return func(s *server) error {
		if limit < 1 || limit > protocol.MaxInFlight {
			return fmt.Errorf("Host concurrency must be between 1 and %d", protocol.MaxInFlight)
		}
		s.slots = make(chan struct{}, limit)
		return nil
	}
}

func ServeTyped[A any](handler TypedHandlerFunc[A], options ...Option) error {
	return Serve(typedHandler(handler), options...)
}

func ServeIOTyped[A any](ctx context.Context, in io.Reader, out io.Writer, handler TypedHandlerFunc[A], options ...Option) error {
	return ServeIO(ctx, in, out, typedHandler(handler), options...)
}

func typedHandler[A any](handler TypedHandlerFunc[A]) HandlerFunc {
	return func(ctx context.Context, host *Host, raw json.RawMessage) (Output, error) {
		var args A
		if err := json.Unmarshal(raw, &args); err != nil {
			return Output{}, &invalidParamsError{err}
		}
		return handler(ctx, host, args)
	}
}

type invalidParamsError struct{ error }

// ServeIO serves one task. It owns closable input and output for the session.
// For custom streams that do not implement io.Closer, the caller is responsible
// for unblocking any read or write on cancellation.
func ServeIO(ctx context.Context, in io.Reader, out io.Writer, handler HandlerFunc, options ...Option) error {
	if handler == nil || in == nil || out == nil {
		return fmt.Errorf("plugin requires a handler, input and output")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	ioCtx, cancelIO := context.WithCancel(context.Background())
	defer cancelIO()
	s := &server{
		ioCtx: ioCtx, in: in, out: out, handler: handler, slots: make(chan struct{}, protocol.MaxInFlight),
		pending:   make(map[string]chan protocol.Message),
		abandoned: make(map[string]struct{}),
		progress:  make(chan struct{}, 1),
		finished:  make(chan protocol.Message, 1),
	}
	for _, option := range options {
		if option == nil {
			return fmt.Errorf("nil plugin option")
		}
		if err := option(s); err != nil {
			return err
		}
	}
	var closeOnce sync.Once
	closeStreams := func() {
		closeOnce.Do(func() {
			if closer, ok := in.(io.Closer); ok {
				_ = closer.Close()
			}
			if closer, ok := out.(io.Closer); ok {
				_ = closer.Close()
			}
		})
	}
	defer closeStreams()
	stopClose := context.AfterFunc(ioCtx, closeStreams)
	defer stopClose()

	// Give a cooperative handler a short window to report task cancellation.
	stopGrace := context.AfterFunc(ctx, func() {
		timer := time.NewTimer(cancelGrace)
		defer timer.Stop()
		select {
		case <-timer.C:
			cancelIO()
		case <-ioCtx.Done():
		}
	})
	defer stopGrace()
	return s.run(ctx)
}

const cancelGrace = 250 * time.Millisecond

type server struct {
	ioCtx   context.Context
	in      io.Reader
	out     io.Writer
	writeMu sync.Mutex
	handler HandlerFunc
	slots   chan struct{}

	mu            sync.Mutex
	accepting     bool
	runCtx        context.Context
	calls         uint64
	sequence      uint64
	pending       map[string]chan protocol.Message
	abandoned     map[string]struct{}
	notifications int

	progress chan struct{}
	finished chan protocol.Message
}

type incoming struct {
	message protocol.Message
	err     error
}

func (s *server) read(inbox chan<- incoming) {
	reader := bufio.NewReaderSize(s.in, 32<<10)
	for {
		message, err := protocol.Read(reader)
		select {
		case inbox <- incoming{message, err}:
		case <-s.ioCtx.Done():
			return
		}
		if err != nil {
			return
		}
	}
}

func (s *server) run(parent context.Context) error {
	inbox := make(chan incoming)
	go s.read(inbox)
	var approved []string
	var initialized bool
	var runCancel context.CancelFunc
	parentDone := parent.Done()
	var cancelled <-chan time.Time
	var timer *time.Timer
	var result *protocol.Message
	defer func() {
		if runCancel != nil {
			runCancel()
		}
		if timer != nil {
			timer.Stop()
		}
	}()
	cancelRun := func() {
		if runCancel != nil {
			runCancel()
		}
		if timer == nil {
			timer = time.NewTimer(cancelGrace)
			cancelled = timer.C
		}
	}
	for {
		if result != nil && (s.idle() || (result.Error != nil && result.Error.Code == ErrCodeCancelled)) {
			return s.send(*result)
		}
		select {
		case <-s.ioCtx.Done():
			if err := parent.Err(); err != nil {
				return err
			}
			return s.ioCtx.Err()
		case <-parentDone:
			parentDone = nil
			if runCancel == nil {
				return parent.Err()
			}
			cancelRun()
		case <-cancelled:
			if err := parent.Err(); err != nil {
				return err
			}
			return context.Canceled
		case finished := <-s.finished:
			s.mu.Lock()
			s.accepting = false
			s.mu.Unlock()
			result = &finished
		case <-s.progress:
		case event := <-inbox:
			if event.err != nil {
				if errors.Is(event.err, io.EOF) && runCancel != nil {
					return io.ErrUnexpectedEOF
				}
				if errors.Is(event.err, io.EOF) {
					return nil
				}
				return event.err
			}
			message := event.message
			if message.Method == "" {
				if err := s.receive(message); err != nil {
					return err
				}
				continue
			}
			switch message.Method {
			case "plugin.initialize":
				if len(message.ID) == 0 {
					return errors.New("plugin.initialize requires a request ID")
				}
				if initialized {
					if err := s.send(errorReply(message.ID, ErrCodeInvalidRequest, "plugin already initialized")); err != nil {
						return err
					}
					continue
				}
				params, err := initialize(message.Params)
				if err != nil {
					if err := s.send(errorReply(message.ID, ErrCodeInvalidParams, err.Error())); err != nil {
						return err
					}
					continue
				}
				raw, _ := json.Marshal(protocol.InitializeResult{ProtocolVersion: ProtocolVersion, Ready: true})
				if err := s.send(protocol.Message{JSONRPC: "2.0", ID: message.ID, Result: raw}); err != nil {
					return err
				}
				approved, initialized = params.ApprovedMethods, true
			case "plugin.run":
				if len(message.ID) == 0 {
					return errors.New("plugin.run requires a request ID")
				}
				if !initialized || runCancel != nil {
					code, messageText := ErrCodeInvalidRequest, "only one plugin.run per process is allowed"
					if !initialized {
						code, messageText = ErrCodeNotInitialized, "plugin.initialize must complete first"
					}
					if err := s.send(errorReply(message.ID, code, messageText)); err != nil {
						return err
					}
					continue
				}
				var params protocol.RunParams
				if err := protocol.DecodeObject(message.Params, &params); err != nil || !isJSONObject(params.Args) {
					if err := s.send(errorReply(message.ID, ErrCodeInvalidParams, "plugin.run requires an args object")); err != nil {
						return err
					}
					continue
				}
				runCtx, cancel := context.WithCancel(parent)
				runCancel = cancel
				s.mu.Lock()
				s.runCtx, s.accepting = runCtx, true
				s.mu.Unlock()
				host := NewHost(params.Mode, approved, s)
				go s.invoke(runCtx, host, message.ID, params.Args)
			case "plugin.cancel":
				if len(message.ID) > 0 || runCancel == nil {
					return errors.New("plugin.cancel requires an active run and no request ID")
				}
				cancelRun()
			default:
				if len(message.ID) == 0 {
					return errors.New("unknown JSON-RPC notification")
				}
				if err := s.send(errorReply(message.ID, ErrCodeMethodNotFound, "method not found")); err != nil {
					return err
				}
			}
		}
	}
}

func initialize(raw json.RawMessage) (InitializeParams, error) {
	var params InitializeParams
	if err := protocol.DecodeObject(raw, &params); err != nil {
		return params, fmt.Errorf("invalid plugin.initialize parameters")
	}
	if params.ProtocolVersion != ProtocolVersion {
		return params, fmt.Errorf("unsupported protocol version, expected %s", ProtocolVersion)
	}
	if params.ApprovedMethods == nil || len(params.ApprovedMethods) > protocol.MaxHostCalls {
		return params, fmt.Errorf("invalid approvedMethods list")
	}
	seen := make(map[string]bool, len(params.ApprovedMethods))
	for _, method := range params.ApprovedMethods {
		if !strings.HasPrefix(method, "host.") || len(method) <= len("host.") || len(method) > 128 || seen[method] {
			return params, fmt.Errorf("invalid approved Host method")
		}
		seen[method] = true
	}
	return params, nil
}

func isJSONObject(raw json.RawMessage) bool {
	text := strings.TrimSpace(string(raw))
	return strings.HasPrefix(text, "{") && json.Valid(raw)
}

func (s *server) invoke(ctx context.Context, host *Host, id json.RawMessage, args json.RawMessage) {
	reply := invokeHandler(ctx, host, args, s.handler)
	message := protocol.Message{JSONRPC: "2.0", ID: id, Result: reply.Result, Error: reply.Error}
	if _, err := protocol.Encode(message); err != nil {
		message = errorReply(id, ErrCodeInvalidParams, "plugin output exceeds the protocol frame budget")
	}
	s.finished <- message
}

func invokeHandler(ctx context.Context, host *Host, args json.RawMessage, handler HandlerFunc) (reply protocol.Reply) {
	defer func() {
		if recover() != nil {
			reply = handlerError(ErrCodePluginPanic, "plugin handler panicked")
		}
	}()
	if err := ctx.Err(); err != nil {
		return handlerError(ErrCodeCancelled, err.Error())
	}
	output, err := handler(ctx, host, args)
	if ctx.Err() != nil {
		return handlerError(ErrCodeCancelled, ctx.Err().Error())
	}
	if err != nil {
		message := err.Error()
		if len(message) > 64<<10 {
			message = "plugin error message exceeds the protocol limit"
		}
		return handlerError(classifyError(err), message)
	}
	for _, key := range []string{"status", "msg", "diff", "host_operations"} {
		if _, ok := output.Data[key]; ok {
			return handlerError(ErrCodeInvalidParams, "plugin output uses a reserved data key")
		}
	}
	raw, err := json.Marshal(output)
	if err != nil {
		return handlerError(ErrCodeInvalidParams, "plugin output is not valid JSON")
	}
	return protocol.Reply{Result: raw}
}

func handlerError(code int, message string) protocol.Reply {
	if message == "" {
		message = "plugin failed"
	}
	return protocol.Reply{Error: &protocol.Error{Code: code, Message: message}}
}

func classifyError(err error) int {
	var invalid *invalidParamsError
	if errors.As(err, &invalid) {
		return ErrCodeInvalidParams
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return ErrCodeCancelled
	}
	var host *HostRPCError
	if errors.As(err, &host) {
		switch host.Code {
		case ErrCodeParseError, ErrCodeInvalidRequest, ErrCodeMethodNotFound, ErrCodeInvalidParams,
			ErrCodeInternal, ErrCodePluginPanic, ErrCodeCancelled, ErrCodeNotInitialized:
			return host.Code
		default:
			return ErrCodeInternal
		}
	}
	return ErrCodeBusinessFailure
}

func errorReply(id json.RawMessage, code int, text string) protocol.Message {
	if text == "" {
		text = "plugin failed"
	}
	return protocol.Message{JSONRPC: "2.0", ID: id, Error: &protocol.Error{Code: code, Message: text}}
}

func (s *server) send(message protocol.Message) error {
	frame, err := protocol.Encode(message)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.ioCtx.Err(); err != nil {
		return err
	}
	n, err := s.out.Write(frame)
	if err == nil && n != len(frame) {
		return io.ErrShortWrite
	}
	return err
}

func (s *server) idle() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.pending) == 0 && s.notifications == 0
}

func (s *server) wake() {
	select {
	case s.progress <- struct{}{}:
	default:
	}
}

func (s *server) receive(message protocol.Message) error {
	key, err := protocol.IDKey(message.ID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	response, ok := s.pending[key]
	if ok {
		delete(s.pending, key)
	} else if _, late := s.abandoned[key]; late {
		delete(s.abandoned, key)
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("unexpected Host response ID")
	}
	response <- message
	<-s.slots
	s.wake()
	return nil
}

func (s *server) task() (context.Context, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.accepting {
		return nil, &HostRPCError{Code: ErrCodeInvalidRequest, Message: "Host call outside plugin.run"}
	}
	return s.runCtx, s.runCtx.Err()
}

func (s *server) reserve() error {
	// Caller holds s.mu.
	if !s.accepting {
		return &HostRPCError{Code: ErrCodeInvalidRequest, Message: "Host call outside plugin.run"}
	}
	if err := s.runCtx.Err(); err != nil {
		return err
	}
	if s.calls >= protocol.MaxHostCalls {
		return &HostRPCError{Code: ErrCodeInvalidRequest, Message: "Host call budget exceeded"}
	}
	s.calls++
	return nil
}

func (s *server) CallHost(ctx context.Context, method string, params any, out any) error {
	task, err := s.task()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	select {
	case s.slots <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	case <-task.Done():
		return task.Err()
	case <-s.ioCtx.Done():
		return s.ioCtx.Err()
	}
	s.mu.Lock()
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		<-s.slots
		return err
	}
	// A cancelled caller no longer occupies a local slot, but the peer may
	// still be processing its request. Never exceed the wire limit.
	if len(s.pending)+len(s.abandoned) >= protocol.MaxInFlight {
		s.mu.Unlock()
		<-s.slots
		return &HostRPCError{Code: ErrCodeInvalidRequest, Message: "too many unanswered Host requests"}
	}
	if err := s.reserve(); err != nil {
		s.mu.Unlock()
		<-s.slots
		return err
	}
	s.sequence++
	name := "h-" + strconv.FormatUint(s.sequence, 10)
	id := json.RawMessage(strconv.Quote(name))
	response := make(chan protocol.Message, 1)
	key := "s:" + name
	s.pending[key] = response
	s.mu.Unlock()
	sent := false
	defer func() {
		s.mu.Lock()
		_, pending := s.pending[key]
		if pending {
			delete(s.pending, key)
			if sent {
				// Each abandoned ID corresponds to one of the bounded run calls.
				s.abandoned[key] = struct{}{}
			}
		}
		s.mu.Unlock()
		if pending {
			<-s.slots
			s.wake()
		}
	}()
	if err := s.send(protocol.Message{JSONRPC: "2.0", ID: id, Method: method, Params: raw}); err != nil {
		return err
	}
	sent = true
	select {
	case reply := <-response:
		if reply.Error != nil {
			return &HostRPCError{Code: reply.Error.Code, Message: reply.Error.Message}
		}
		if out != nil {
			return json.Unmarshal(reply.Result, out)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-task.Done():
		return task.Err()
	case <-s.ioCtx.Done():
		return s.ioCtx.Err()
	}
}

func (s *server) NotifyHost(method string, params any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if err := s.reserve(); err != nil {
		s.mu.Unlock()
		return err
	}
	s.notifications++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.notifications--
		s.mu.Unlock()
		s.wake()
	}()
	return s.send(protocol.Message{JSONRPC: "2.0", Method: method, Params: raw})
}
