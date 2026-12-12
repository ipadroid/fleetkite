package config

import (
	"fmt"
	"math"
	"slices"
	"testing"
)

func makeTestServers(count int) []Server {
	servers := make([]Server, count)
	for i := 0; i < count; i++ {
		servers[i] = Server{
			IP: fmt.Sprintf("192.168.1.%d", i+1),
		}
	}
	return servers
}

func TestSerial_CalculateBatches(t *testing.T) {
	t.Run("nil serial places all servers in single batch", func(t *testing.T) {
		servers := makeTestServers(5)
		batches := CalculateBatches(servers, nil)
		if len(batches) != 1 {
			t.Fatalf("expected 1 batch, got %d", len(batches))
		}
		if len(batches[0]) != 5 {
			t.Errorf("expected 5 servers in batch, got %d", len(batches[0]))
		}
	})

	t.Run("empty servers returns empty batches", func(t *testing.T) {
		batches := CalculateBatches([]Server{}, 2)
		if len(batches) != 0 {
			t.Fatalf("expected 0 batches, got %d", len(batches))
		}
	})

	t.Run("integer serial fixed batch size", func(t *testing.T) {
		servers := makeTestServers(5)
		batches := CalculateBatches(servers, 2)
		if len(batches) != 3 {
			t.Fatalf("expected 3 batches, got %d", len(batches))
		}
		if len(batches[0]) != 2 || len(batches[1]) != 2 || len(batches[2]) != 1 {
			t.Errorf("unexpected batch sizes: [%d, %d, %d]", len(batches[0]), len(batches[1]), len(batches[2]))
		}
	})

	t.Run("percentage serial calculation", func(t *testing.T) {
		servers := makeTestServers(10)
		batches := CalculateBatches(servers, "30%")
		// 10 * 30% = 3 per batch -> 3, 3, 3, 1 (4 batches)
		if len(batches) != 4 {
			t.Fatalf("expected 4 batches, got %d", len(batches))
		}
		if len(batches[0]) != 3 || len(batches[1]) != 3 || len(batches[2]) != 3 || len(batches[3]) != 1 {
			t.Errorf("unexpected batch sizes: [%d, %d, %d, %d]",
				len(batches[0]), len(batches[1]), len(batches[2]), len(batches[3]))
		}
	})

	t.Run("percentage serial minimum 1 host", func(t *testing.T) {
		servers := makeTestServers(5)
		// 5 * 10% = 0.5 -> minimum 1 host per batch -> 5 batches of 1
		batches := CalculateBatches(servers, "10%")
		if len(batches) != 5 {
			t.Fatalf("expected 5 batches, got %d", len(batches))
		}
		for i, b := range batches {
			if len(b) != 1 {
				t.Errorf("batch %d: expected 1 server, got %d", i, len(b))
			}
		}
	})

	t.Run("list serial progression with last item repeating", func(t *testing.T) {
		servers := makeTestServers(10)
		// [1, 2, 5]: batch 1 has 1, batch 2 has 2, batch 3 has 5, batch 4 has remaining 2 (capped at 5)
		batches := CalculateBatches(servers, []interface{}{1, 2, 5})
		if len(batches) != 4 {
			t.Fatalf("expected 4 batches, got %d", len(batches))
		}
		if len(batches[0]) != 1 || len(batches[1]) != 2 || len(batches[2]) != 5 || len(batches[3]) != 2 {
			t.Errorf("unexpected batch sizes: [%d, %d, %d, %d]",
				len(batches[0]), len(batches[1]), len(batches[2]), len(batches[3]))
		}
	})

	t.Run("list serial with percentage", func(t *testing.T) {
		servers := makeTestServers(10)
		// ["10%", "30%"]: 1st batch is 1 (10%), subsequent batches are 3 (30%) -> 1, 3, 3, 3
		batches := CalculateBatches(servers, []interface{}{"10%", "30%"})
		if len(batches) != 4 {
			t.Fatalf("expected 4 batches, got %d", len(batches))
		}
		if len(batches[0]) != 1 || len(batches[1]) != 3 || len(batches[2]) != 3 || len(batches[3]) != 3 {
			t.Errorf("unexpected batch sizes: [%d, %d, %d, %d]",
				len(batches[0]), len(batches[1]), len(batches[2]), len(batches[3]))
		}
	})

	t.Run("invalid serial falls back to single batch", func(t *testing.T) {
		servers := makeTestServers(4)
		batches := CalculateBatches(servers, "invalid_value")
		if len(batches) != 1 {
			t.Fatalf("expected 1 batch for invalid serial, got %d", len(batches))
		}
		if len(batches[0]) != 4 {
			t.Errorf("expected 4 servers in batch, got %d", len(batches[0]))
		}
	})

	t.Run("large batch after first batch takes all remaining servers", func(t *testing.T) {
		servers := makeTestServers(4)
		for _, serial := range []any{[]int{1, math.MaxInt}, []any{1, math.MaxInt}} {
			batches := CalculateBatches(servers, serial)
			if len(batches) != 2 || len(batches[0]) != 1 || len(batches[1]) != 3 ||
				batches[0][0].IP != servers[0].IP ||
				!slices.EqualFunc(batches[1], servers[1:], func(a, b Server) bool { return a.IP == b.IP }) {
				t.Fatalf("serial %v produced unexpected batches: %v", serial, batches)
			}
		}
	})
}
