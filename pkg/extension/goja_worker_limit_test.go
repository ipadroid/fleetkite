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
	const (
		gib       uint64 = 1 << 30
		headroom  uint64 = workerAddressSpaceHeadroom // 512 MiB
		unlimited uint64 = math.MaxUint64
	)

	cases := []struct {
		name      string
		baseline  uint64
		headroom  uint64
		cur       uint64
		max       uint64
		unlimited uint64
		wantCur   uint64
		wantMax   uint64
		wantSet   bool
		wantErr   bool
	}{
		{
			name:      "unlimited_sets_soft_only",
			baseline:  2 * gib,
			headroom:  headroom,
			cur:       unlimited,
			max:       unlimited,
			unlimited: unlimited,
			wantCur:   2*gib + headroom,
			wantMax:   unlimited,
			wantSet:   true,
		},
		{
			name:      "lower_inherited_soft_not_raised",
			baseline:  2 * gib,
			headroom:  headroom,
			cur:       gib,
			max:       unlimited,
			unlimited: unlimited,
			wantCur:   gib,
			wantMax:   unlimited,
			wantSet:   false,
		},
		{
			name:      "lower_inherited_hard_caps_soft_without_raising_hard",
			baseline:  2 * gib,
			headroom:  headroom,
			cur:       unlimited,
			max:       2*gib + 128<<20,
			unlimited: unlimited,
			wantCur:   2*gib + 128<<20,
			wantMax:   2*gib + 128<<20,
			wantSet:   true,
		},
		{
			name:      "higher_inherited_soft_lowered",
			baseline:  2 * gib,
			headroom:  headroom,
			cur:       4 * gib,
			max:       8 * gib,
			unlimited: unlimited,
			wantCur:   2*gib + headroom,
			wantMax:   8 * gib,
			wantSet:   true,
		},
		{
			name:      "equal_inherited_soft_and_hard_noop",
			baseline:  2 * gib,
			headroom:  headroom,
			cur:       2 * gib,
			max:       2 * gib,
			unlimited: unlimited,
			wantCur:   2 * gib,
			wantMax:   2 * gib,
			wantSet:   false,
		},
		{
			name:      "corrupted_cur_above_max_clamped_down",
			baseline:  2 * gib,
			headroom:  headroom,
			cur:       5 * gib,
			max:       3 * gib,
			unlimited: unlimited,
			wantCur:   2*gib + headroom,
			wantMax:   3 * gib,
			wantSet:   true,
		},
		{
			name:      "custom_unlimited_sentinel",
			baseline:  1024,
			headroom:  512,
			cur:       0,
			max:       0,
			unlimited: 0,
			wantCur:   1536,
			wantMax:   0,
			wantSet:   true,
		},
		{
			name:      "zero_baseline_error",
			baseline:  0,
			headroom:  headroom,
			cur:       unlimited,
			max:       unlimited,
			unlimited: unlimited,
			wantErr:   true,
		},
		{
			name:      "addition_overflow_error",
			baseline:  math.MaxUint64 - 10,
			headroom:  headroom,
			cur:       unlimited,
			max:       unlimited,
			unlimited: unlimited,
			wantErr:   true,
		},
		{
			name:      "target_equals_unlimited_error",
			baseline:  math.MaxUint64 - headroom,
			headroom:  headroom,
			cur:       unlimited,
			max:       unlimited,
			unlimited: unlimited,
			wantErr:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotCur, gotMax, gotSet, err := computeAddressSpaceLimit(tc.baseline, tc.headroom, tc.cur, tc.max, tc.unlimited)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got cur=%d max=%d set=%v", gotCur, gotMax, gotSet)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotCur != tc.wantCur || gotMax != tc.wantMax || gotSet != tc.wantSet {
				t.Fatalf("got (%d, %d, %v), want (%d, %d, %v)", gotCur, gotMax, gotSet, tc.wantCur, tc.wantMax, tc.wantSet)
			}
		})
	}
}
