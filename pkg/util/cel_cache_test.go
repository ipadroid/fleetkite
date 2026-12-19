package util

import (
	"fmt"
	"sync"
	"testing"

	"github.com/google/cel-go/cel"
)

func TestBuildCacheKeyNoDelimiterCollision(t *testing.T) {
	tests := []struct {
		name  string
		condA string
		envA  map[string]interface{}
		condB string
		envB  map[string]interface{}
	}{
		{
			name:  "expression containing @ and separators vs non-empty env",
			condA: "x@y:int",
			envA:  nil,
			condB: "x",
			envB:  map[string]interface{}{"y": 1},
		},
		{
			name:  "expression containing # count prefix vs non-empty env",
			condA: "1:x#1#1:y3:int",
			envA:  nil,
			condB: "x",
			envB:  map[string]interface{}{"y": 1},
		},
		{
			name:  "variable name containing colon and comma vs two variables",
			condA: "flag == true",
			envA:  map[string]interface{}{"a:int,b": "v", "flag": true},
			condB: "flag == true",
			envB:  map[string]interface{}{"a": 1, "b": "v", "flag": true},
		},
		{
			name:  "variable name containing type suffix vs different type",
			condA: "flag == true",
			envA:  map[string]interface{}{"a:string": 1, "flag": true},
			condB: "flag == true",
			envB:  map[string]interface{}{"a": "1", "flag": true},
		},
		{
			name:  "same variable name with int vs string type",
			condA: "x == x",
			envA:  map[string]interface{}{"x": 42},
			condB: "x == x",
			envB:  map[string]interface{}{"x": "42"},
		},
		{
			name:  "map type containing comma in name vs extra variable",
			condA: "flag == true",
			envA:  map[string]interface{}{"m": map[string]interface{}{"k": "v"}, "flag": true},
			condB: "flag == true",
			envB:  map[string]interface{}{"m:map(string": "x", "dyn)": "y", "flag": true},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			keyA := buildCacheKey(tt.condA, tt.envA)
			keyB := buildCacheKey(tt.condB, tt.envB)
			if keyA == keyB {
				t.Fatalf("cache key collision detected for %s: both produced %q", tt.name, keyA)
			}
		})
	}
}

func TestCELCacheSameSignatureReuse(t *testing.T) {
	ClearCELCache()
	t.Cleanup(ClearCELCache)
	for _, tc := range []struct {
		value any
		want  bool
		size  int64
	}{
		{200, true, 1}, {500, false, 1}, {"200", true, 2},
	} {
		got, err := EvaluateCondition("string(status) == '200'", map[string]any{"status": tc.value})
		if err != nil || got != tc.want || GetCELCacheSize() != tc.size {
			t.Fatalf("%#v: result=%v err=%v cache size=%d", tc.value, got, err, GetCELCacheSize())
		}
	}
	if buildCacheKey("true", map[string]any{"a": 1, "b": "x"}) != buildCacheKey("true", map[string]any{"b": "y", "a": 99}) {
		t.Fatal("key depends on map iteration order or values")
	}
}

func TestCELCacheConcurrentDuplicateWriteReusesExisting(t *testing.T) {
	ClearCELCache()
	t.Cleanup(ClearCELCache)
	const workers = 32
	var wg sync.WaitGroup
	var programs [workers]cel.Program
	start := make(chan struct{})
	for i := range workers {
		wg.Go(func() {
			<-start
			program, err := getOrCreateProgram("x > 0", "x > 0", map[string]any{"x": i})
			if err != nil {
				t.Error(err)
				return
			}
			programs[i] = program
		})
	}
	close(start)
	wg.Wait()
	for i, program := range programs {
		if program == nil || program != programs[0] || GetCELCacheSize() != 1 {
			t.Fatalf("program %d was not shared", i)
		}
	}
}

func TestCELCacheCapacityLimitAndConcurrentClear(t *testing.T) {
	ClearCELCache()
	t.Cleanup(ClearCELCache)
	// Leave one slot available without compiling thousands of expressions.
	seed, err := getOrCreateProgram("true", "true", nil)
	if err != nil {
		t.Fatal(err)
	}
	celCacheMu.Lock()
	for i := 1; i < maxCELCacheSize-1; i++ {
		celProgramCache[fmt.Sprintf("seed-%d", i)] = seed
	}
	celCacheMu.Unlock()
	for _, clearDuringWrites := range []bool{false, true} {
		var wg sync.WaitGroup
		for i := range 48 {
			wg.Go(func() {
				if clearDuringWrites && i%3 == 0 {
					ClearCELCache()
				}
				ok, err := EvaluateCondition(fmt.Sprintf("x == %d", i), map[string]any{"x": i})
				if err != nil || !ok || GetCELCacheSize() > maxCELCacheSize {
					t.Errorf("worker %d: %v, %v", i, ok, err)
				}
			})
		}
		wg.Wait()
		if size := GetCELCacheSize(); size != int64(len(celProgramCache)) || (!clearDuringWrites && size != maxCELCacheSize) {
			t.Fatalf("reported %d, actual %d", size, len(celProgramCache))
		}
	}
}

func TestCELCacheStats(t *testing.T) {
	ClearCELCache()
	t.Cleanup(ClearCELCache)
	for range 2 {
		if _, err := getOrCreateProgram("true", "true", nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := getOrCreateProgram("(", "(", nil); err == nil {
		t.Fatal("invalid expression compiled")
	}
	if got := CELCacheStats(); got.Entries != 1 || got.Hits != 1 || got.Misses != 2 || got.Capacity != maxCELCacheSize {
		t.Fatalf("unexpected counters %+v", got)
	}
	ClearCELCache()
	if got := CELCacheStats(); got != (CELCacheMetrics{Capacity: maxCELCacheSize}) {
		t.Fatalf("cache counters survived reset: %+v", got)
	}
}
