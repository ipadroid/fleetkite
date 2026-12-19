package util

import (
	"fmt"
	"reflect"
	"sync"
	"testing"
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

	if maxCELCacheSize != 5000 {
		t.Fatalf("expected default maxCELCacheSize 5000, got %d", maxCELCacheSize)
	}

	// 同类型不同值应命中同一个缓存项
	res1, err := EvaluateCondition("status == 200 && name == 'alice'", map[string]interface{}{
		"status": 200,
		"name":   "alice",
	})
	if err != nil || !res1 {
		t.Fatalf("first evaluation failed: res=%v err=%v", res1, err)
	}
	res2, err := EvaluateCondition("status == 200 && name == 'alice'", map[string]interface{}{
		"status": 500,
		"name":   "bob",
	})
	if err != nil || res2 {
		t.Fatalf("second evaluation failed: res=%v err=%v", res2, err)
	}
	if size := GetCELCacheSize(); size != 1 {
		t.Fatalf("expected cache size 1 for same signature with different values, got %d", size)
	}

	// 变量类型变化时不应命中旧缓存项
	res3, err := EvaluateCondition("status == '200' && name == 'alice'", map[string]interface{}{
		"status": "200",
		"name":   "alice",
	})
	if err != nil || !res3 {
		t.Fatalf("third evaluation failed: res=%v err=%v", res3, err)
	}
	if size := GetCELCacheSize(); size != 2 {
		t.Fatalf("expected cache size 2 after type signature change, got %d", size)
	}

	// 键生成应与 map 构造顺序无关，且同签名直接返回已存 program
	key1 := buildCacheKey("a == 1 && b == 'x'", map[string]interface{}{"a": 1, "b": "x"})
	key2 := buildCacheKey("a == 1 && b == 'x'", map[string]interface{}{"b": "y", "a": 99})
	if key1 != key2 {
		t.Fatalf("expected identical cache keys for same signature, got %q and %q", key1, key2)
	}
}

func TestCELCacheConcurrentDuplicateWriteReusesExisting(t *testing.T) {
	ClearCELCache()
	t.Cleanup(ClearCELCache)

	const workers = 32
	start := make(chan struct{})
	programs := make([]uintptr, workers)
	errs := make([]error, workers)

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			prog, err := getOrCreateProgram("x > 0", "x > 0", map[string]interface{}{"x": idx})
			if err != nil {
				errs[idx] = err
				return
			}
			programs[idx] = reflect.ValueOf(prog).Pointer()
		}(i)
	}

	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d failed: %v", i, err)
		}
	}

	if size := GetCELCacheSize(); size != 1 {
		t.Fatalf("expected cache size 1, got %d", size)
	}

	key := buildCacheKey("x > 0", map[string]interface{}{"x": 0})
	celCacheMu.RLock()
	stored, ok := celProgramCache[key]
	celCacheMu.RUnlock()
	if !ok {
		t.Fatalf("expected program to be stored in cache for key %q", key)
	}
	storedPtr := reflect.ValueOf(stored).Pointer()

	for i, ptr := range programs {
		if ptr != storedPtr {
			t.Fatalf("worker %d got different program pointer %x, want cached %x", i, ptr, storedPtr)
		}
	}
}

func TestCELCacheCapacityLimitAndConcurrentClear(t *testing.T) {
	ClearCELCache()
	origMax := maxCELCacheSize
	maxCELCacheSize = 20
	t.Cleanup(func() {
		maxCELCacheSize = origMax
		ClearCELCache()
	})

	// 并发写入远超容量上限的不同表达式
	const writers = 16
	const exprsPerWriter = 10
	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for i := 0; i < exprsPerWriter; i++ {
				cond := fmt.Sprintf("x == %d", workerID*exprsPerWriter+i)
				res, err := EvaluateCondition(cond, map[string]interface{}{"x": workerID*exprsPerWriter + i})
				if err != nil || !res {
					t.Errorf("eval failed for %q: res=%v err=%v", cond, res, err)
				}
				if size := GetCELCacheSize(); size > maxCELCacheSize {
					t.Errorf("cache size %d exceeded maxCELCacheSize %d", size, maxCELCacheSize)
				}
			}
		}(w)
	}
	wg.Wait()

	celCacheMu.RLock()
	actualLen := int64(len(celProgramCache))
	celCacheMu.RUnlock()
	reported := GetCELCacheSize()
	if reported != maxCELCacheSize || actualLen != maxCELCacheSize {
		t.Fatalf("expected cache filled to limit %d, got reported=%d actual=%d", maxCELCacheSize, reported, actualLen)
	}

	// 并发写入、读取、获取大小和清空，验证大小与 map 始终一致且不超限
	const clearers = 4
	stop := make(chan struct{})
	for c := 0; c < clearers; c++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					ClearCELCache()
					if size := GetCELCacheSize(); size < 0 || size > maxCELCacheSize {
						t.Errorf("invalid cache size during clear: %d", size)
					}
				}
			}
		}()
	}

	var writerWG sync.WaitGroup
	for w := 0; w < writers; w++ {
		writerWG.Add(1)
		go func(workerID int) {
			defer writerWG.Done()
			for i := 0; i < exprsPerWriter; i++ {
				cond := fmt.Sprintf("y == %d", workerID*exprsPerWriter+i)
				res, err := EvaluateCondition(cond, map[string]interface{}{"y": workerID*exprsPerWriter + i})
				if err != nil || !res {
					t.Errorf("eval failed for %q: res=%v err=%v", cond, res, err)
				}
				if size := GetCELCacheSize(); size < 0 || size > maxCELCacheSize {
					t.Errorf("cache size %d out of bounds [0, %d]", size, maxCELCacheSize)
				}
			}
		}(w)
	}
	writerWG.Wait()
	close(stop)
	wg.Wait()

	celCacheMu.RLock()
	actualLen = int64(len(celProgramCache))
	celCacheMu.RUnlock()
	reported = GetCELCacheSize()
	if reported != actualLen {
		t.Fatalf("reported size %d does not match actual map len %d", reported, actualLen)
	}
	if reported > maxCELCacheSize {
		t.Fatalf("cache size %d exceeded maxCELCacheSize %d", reported, maxCELCacheSize)
	}

	ClearCELCache()
	if size := GetCELCacheSize(); size != 0 {
		t.Fatalf("expected cache size 0 after final clear, got %d", size)
	}
}
