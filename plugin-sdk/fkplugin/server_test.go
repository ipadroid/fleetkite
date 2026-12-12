package fkplugin

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/plugin-sdk/protocol"
)

func TestServeIOCancelledHostCallsReleaseSlots(t *testing.T) {
	for _, name := range []string{"no reply", "late reply", "duplicate late reply"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			pluginIn, hostOut := io.Pipe()
			hostIn, pluginOut := io.Pipe()
			defer hostOut.Close()
			defer hostIn.Close()
			reader := bufio.NewReader(hostIn)

			cancelFirst := make(chan context.CancelFunc, 1)
			serverDone := make(chan error, 1)
			go func() {
				serverDone <- ServeIO(ctx, pluginIn, pluginOut, func(task context.Context, host *Host, _ json.RawMessage) (Output, error) {
					child, cancel := context.WithCancel(task)
					defer cancel()
					cancelFirst <- cancel
					first, second := make(chan error, 1), make(chan error, 1)
					go func() { first <- host.Sleep(child, time.Millisecond) }()
					go func() { second <- host.Sleep(child, 2*time.Millisecond) }()
					if err := <-first; !errors.Is(err, context.Canceled) {
						return Output{}, fmt.Errorf("first call did not return cancellation: %v", err)
					}
					// Cancellation and a reply can race on the second call.
					if err := <-second; err != nil && !errors.Is(err, context.Canceled) {
						return Output{}, err
					}
					if err := host.Sleep(task, 3*time.Millisecond); err != nil {
						return Output{}, err
					}
					return Output{Message: "done"}, nil
				}, WithMaxInFlightHostCalls(2))
			}()

			send := func(msg protocol.Message) {
				t.Helper()
				msg.JSONRPC = "2.0"
				frame, err := protocol.Encode(msg)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := hostOut.Write(frame); err != nil {
					t.Fatalf("write to plugin: %v", err)
				}
			}
			read := func() protocol.Message {
				t.Helper()
				msg, err := protocol.Read(reader)
				if err != nil {
					t.Fatalf("read from plugin: %v (context: %v)", err, ctx.Err())
				}
				return msg
			}
			send(protocol.Message{ID: json.RawMessage("1"), Method: "plugin.initialize",
				Params: json.RawMessage(fmt.Sprintf(`{"protocolVersion":%q,"approvedMethods":["host.sleep"]}`, ProtocolVersion))})
			if msg := read(); string(msg.ID) != "1" || msg.Error != nil {
				t.Fatalf("initialize failed: %+v", msg)
			}
			send(protocol.Message{ID: json.RawMessage("2"), Method: "plugin.run", Params: json.RawMessage(`{"args":{},"mode":{}}`)})
			var ids [2]json.RawMessage
			for range ids {
				msg := read()
				var req sleepRequest
				if err := protocol.DecodeObject(msg.Params, &req); err != nil || msg.Method != "host.sleep" || req.MS < 1 || req.MS > 2 || ids[req.MS-1] != nil {
					t.Fatalf("unexpected concurrent Host request: %+v, %v", msg, err)
				}
				ids[req.MS-1] = msg.ID
			}
			(<-cancelFirst)()
			if name != "no reply" {
				send(protocol.Message{ID: ids[1], Result: json.RawMessage("{}")})
			}

			msg := read()
			if msg.Method != "host.sleep" || string(msg.Params) != `{"ms":3}` {
				t.Fatalf("expected subsequent Host request, got %+v", msg)
			}
			late := protocol.Message{ID: ids[0], Result: json.RawMessage("{}")}
			if name != "no reply" {
				send(late)
			}
			if name == "duplicate late reply" {
				send(late)
				if err := <-serverDone; err == nil || err.Error() != "unexpected Host response ID" {
					t.Fatalf("duplicate Host reply was accepted: %v", err)
				}
				return
			}
			send(protocol.Message{ID: msg.ID, Result: json.RawMessage("{}")})
			final := read()
			var out Output
			if err := json.Unmarshal(final.Result, &out); err != nil || string(final.ID) != "2" || final.Error != nil || out.Message != "done" {
				t.Fatalf("run failed: %+v, %v", final, err)
			}
			if err := <-serverDone; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestUnansweredCallsRespectWireLimit(t *testing.T) {
	s := &server{ioCtx: t.Context(), runCtx: t.Context(), accepting: true, out: io.Discard, slots: make(chan struct{}, 1), abandoned: make(map[string]struct{}), pending: make(map[string]chan protocol.Message)}
	for i := range protocol.MaxInFlight {
		s.abandoned[fmt.Sprintf("s:h-%d", i)] = struct{}{}
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	var rpcErr *HostRPCError
	if err := s.CallHost(ctx, "host.facts", struct{}{}, nil); !errors.As(err, &rpcErr) || rpcErr.Code != ErrCodeInvalidRequest || len(s.slots) != 0 || s.calls != 0 {
		t.Fatalf("wire limit did not reject cleanly: %v", err)
	}
}
