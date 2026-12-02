package fkplugin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testTransport func(context.Context, string, any, any) error

func (t testTransport) CallHost(ctx context.Context, method string, params, out any) error {
	return t(ctx, method, params, out)
}
func (t testTransport) NotifyHost(string, any) error { return errors.New("unexpected notification") }

func TestRoundTripperKeepsJSONAndCheckMode(t *testing.T) {
	const body = `{"value":9007199254740993}`
	h := NewHost(RunMode{Check: true}, []string{"host.http.request"}, testTransport(func(_ context.Context, method string, input, out any) error {
		payload := input.(HTTPRequest)
		if method != "host.http.request" || payload.Alias != "record" || payload.ExpectedMethod != http.MethodPatch ||
			string(payload.Body) != body || payload.Options.PathSegment != "item" || payload.Options.Query["name"] != "a b" {
			t.Fatalf("unexpected host call %s: %+v", method, payload)
		}
		*out.(*HTTPResponse) = HTTPResponse{Skipped: true}
		return nil
	}))
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPatch, "https://fleetkite.invalid/item?name=a%20b", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	_, err = (&http.Client{Transport: h.HTTP().RoundTripper("record")}).Do(req)
	if !errors.Is(err, ErrHTTPSkipped) {
		t.Fatalf("expected skip sentinel, got %v", err)
	}
}

func TestHostFactsCoalesceAndRequireApproval(t *testing.T) {
	var calls atomic.Int32
	transport := testTransport(func(_ context.Context, method string, _ any, out any) error {
		calls.Add(1)
		if method != "host.facts" {
			t.Fatalf("unexpected method %s", method)
		}
		return json.Unmarshal([]byte(`{"osId":"rocky"}`), out)
	})
	host := NewHost(RunMode{}, []string{"host.facts"}, transport)
	var workers sync.WaitGroup
	for range 8 {
		workers.Go(func() {
			out, err := host.Facts(t.Context())
			if err != nil || out.OSID != "rocky" {
				t.Errorf("facts: %+v, %v", out, err)
			}
		})
	}
	workers.Wait()
	if calls.Load() != 1 {
		t.Fatalf("made %d facts calls", calls.Load())
	}
	_, err := host.Pkg().Query(t.Context(), "bash")
	var hostErr *HostRPCError
	if !errors.As(err, &hostErr) || hostErr.Code != ErrCodeMethodNotFound || calls.Load() != 1 {
		t.Fatalf("unapproved call reached transport: %v", err)
	}
}

func TestHostSleepValidationAndTransport(t *testing.T) {
	var seen []int64
	transport := testTransport(func(ctx context.Context, method string, params, out any) error {
		if method != "host.sleep" {
			t.Fatalf("unexpected method %s", method)
		}
		raw, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		var payload struct {
			MS int64 `json:"ms"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatal(err)
		}
		seen = append(seen, payload.MS)
		if err := ctx.Err(); err != nil {
			return err
		}
		return json.Unmarshal([]byte("null"), out)
	})

	host := NewHost(RunMode{Check: true}, []string{"host.sleep"}, transport)
	for _, valid := range []time.Duration{0, 25 * time.Millisecond, 30 * time.Second} {
		if err := host.Sleep(t.Context(), valid); err != nil {
			t.Fatalf("Host.Sleep(%v) failed: %v", valid, err)
		}
	}
	if len(seen) != 3 || seen[0] != 0 || seen[1] != 25 || seen[2] != 30000 {
		t.Fatalf("unexpected sleep payloads: %v", seen)
	}

	for _, invalid := range []time.Duration{
		-time.Millisecond,
		30001 * time.Millisecond,
		500 * time.Microsecond,
		1500 * time.Microsecond,
		time.Nanosecond,
		30*time.Second + time.Nanosecond,
	} {
		if err := host.Sleep(t.Context(), invalid); err == nil {
			t.Fatalf("Host.Sleep(%v) succeeded unexpectedly", invalid)
		}
	}
	if len(seen) != 3 {
		t.Fatalf("invalid durations reached transport: %v", seen)
	}

	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := host.Sleep(canceledCtx, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected Canceled for canceled context, got %v", err)
	}
	if len(seen) != 3 {
		t.Fatalf("canceled context reached transport: %v", seen)
	}

	unapproved := NewHost(RunMode{}, nil, transport)
	err := unapproved.Sleep(t.Context(), 0)
	var hostErr *HostRPCError
	if !errors.As(err, &hostErr) || hostErr.Code != ErrCodeMethodNotFound || len(seen) != 3 {
		t.Fatalf("expected MethodNotFound for unapproved host.sleep, got %v", err)
	}
}

func TestPackageSleepCompatibility(t *testing.T) {
	for _, d := range []time.Duration{0, -time.Millisecond, 500 * time.Microsecond} {
		if err := Sleep(t.Context(), d); err != nil {
			t.Fatalf("Sleep(%v) failed: %v", d, err)
		}
	}
	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Sleep(canceledCtx, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected Canceled, got %v", err)
	}
	shortCtx, cancelShort := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancelShort()
	if err := Sleep(shortCtx, 5*time.Second); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}
}
