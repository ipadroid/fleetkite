package extension

import (
	"math"
	"testing"
)

func TestGojaWorkerParseStatmLimit(t *testing.T) {
	const pageSize uint64 = 4096

	// 验证仅使用第一字段（虚拟地址空间页数），而非第二字段（RSS 页数）。
	got, err := parseProcStatmVirtualBytes("300000 1000 500 200 0 1500 0\n", pageSize)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := uint64(300000) * pageSize
	if got != want {
		t.Fatalf("got %d, want %d (must use field 0 virtual size, not field 1 RSS)", got, want)
	}

	got, err = parseProcStatmVirtualBytes("  42\t\n", pageSize)
	if err != nil {
		t.Fatalf("single-field parse failed: %v", err)
	}
	if got != 42*pageSize {
		t.Fatalf("got %d, want %d", got, 42*pageSize)
	}

	invalidCases := []struct {
		name     string
		statm    string
		pageSize uint64
	}{
		{"empty", "", pageSize},
		{"whitespace_only", "   \n\t", pageSize},
		{"zero_page_size", "100 50", 0},
		{"zero_pages", "0 50", pageSize},
		{"non_numeric", "abc 50", pageSize},
		{"negative", "-10 50", pageSize},
		{"mul_overflow", "4611686018427387904 10", pageSize}, // (2^62) * 4096 overflows uint64
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if v, err := parseProcStatmVirtualBytes(tc.statm, tc.pageSize); err == nil {
				t.Fatalf("expected error for %q, got %d", tc.statm, v)
			}
		})
	}
}

func TestGojaWorkerComputeLimit(t *testing.T) {
	const base uint64 = 2 << 30
	const capBytes = base + workerAddressSpaceHeadroom
	const inf = math.MaxUint64
	for _, tc := range []struct {
		name                         string
		cur, hard, wantCur, wantHard uint64
	}{
		{"unlimited", inf, inf, capBytes, capBytes},
		{"lower soft", base, inf, base, capBytes},
		{"lower hard", base, base, base, base},
		{"higher finite", 3 << 30, 4 << 30, capBytes, capBytes},
		{"equal", capBytes, capBytes, capBytes, capBytes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cur, hard, err := computeAddressSpaceLimit(base, tc.cur, tc.hard)
			if err != nil || cur != tc.wantCur || hard != tc.wantHard {
				t.Fatalf("got (%d,%d,%v), want (%d,%d,nil)", cur, hard, err, tc.wantCur, tc.wantHard)
			}
		})
	}
	for _, invalid := range []uint64{0, inf - workerAddressSpaceHeadroom, inf - 10} {
		if _, _, err := computeAddressSpaceLimit(invalid, inf, inf); err == nil {
			t.Fatalf("accepted invalid baseline %d", invalid)
		}
	}
}
