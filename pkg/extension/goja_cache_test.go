package extension

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/dop251/goja"
)

func testGojaBundle(entry, source string) VerifiedBundle {
	return VerifiedBundle{
		Digest:   "shared",
		Manifest: Manifest{Runtime: RuntimeSpec{Entry: entry}},
		files:    map[string][]byte{entry: []byte(source)},
	}
}

func TestGojaProgramCacheConcurrentSameKeyReuse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := newGojaProgramCache()
		bundle := testGojaBundle("entry.js", "module.exports = () => ({})")
		cache.compileGate <- struct{}{}
		var programs [6]*goja.Program
		var wg sync.WaitGroup
		for i := range programs {
			wg.Go(func() {
				program, err := cache.getOrCompile(t.Context(), bundle)
				if err != nil {
					t.Error(err)
				}
				programs[i] = program
			})
		}
		synctest.Wait() // All callers have missed the cache.
		<-cache.compileGate
		wg.Wait()
		for _, program := range programs {
			if program == nil || program != programs[0] {
				t.Fatal("concurrent misses did not reuse the first program")
			}
		}
	})
}

func TestGojaProgramCacheWaitCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := newGojaProgramCache()
		a, b := testGojaBundle("a.js", "1"), testGojaBundle("b.js", "2")
		first, err := cache.getOrCompile(t.Context(), a)
		if err != nil {
			t.Fatal(err)
		}
		cache.compileGate <- struct{}{}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := cache.getOrCompile(ctx, b)
			done <- err
		}()
		synctest.Wait()
		if hit, err := cache.getOrCompile(t.Context(), a); err != nil || hit != first {
			t.Fatalf("cached entry unavailable during compilation: %v", err)
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("waiting caller: %v", err)
		}
		<-cache.compileGate
		if _, err := cache.getOrCompile(t.Context(), b); err != nil {
			t.Fatal(err)
		}
	})
}

func TestGojaProgramCacheIdentityAndLRU(t *testing.T) {
	cache := newGojaProgramCache()
	get := func(name, source string) *goja.Program {
		t.Helper()
		program, err := cache.getOrCompile(t.Context(), testGojaBundle(name, source))
		if err != nil {
			t.Fatal(err)
		}
		return program
	}
	a, b, c := get("a.js", "1"), get("a.js", "2"), get("b.js", "1")
	if a == b || a == c || b == c {
		t.Fatal("different source or filename returned the same program")
	}
	for i := 3; i < 8; i++ {
		get(fmt.Sprintf("%d.js", i), "1")
	}
	if get("a.js", "1") != a {
		t.Fatal("cache evicted a program before reaching capacity")
	}
	get("ninth.js", "1")
	if get("a.js", "1") != a || get("a.js", "2") == b {
		t.Fatal("ninth program did not evict the least recently used entry")
	}
}

func TestGojaProgramCacheCompileErrorsNotCached(t *testing.T) {
	cache := newGojaProgramCache()
	for _, tc := range []struct{ source, want string }{
		{"const a = 1;\nconst b = ;", "broken.js: Line 3:"},
		{"function f(a, a) { return a; }", "compile plugin entry:"},
	} {
		for range 2 {
			_, err := cache.getOrCompile(t.Context(), testGojaBundle("broken.js", tc.source))
			if err == nil || !strings.Contains(err.Error(), tc.want) || cache.entries[0].program != nil {
				t.Fatalf("invalid program: %v, expected %q and an empty cache", err, tc.want)
			}
		}
	}
}

func TestGojaCompileBeforeFacts(t *testing.T) {
	host := &testHost{}
	selected := runtimeFixture(t, "const broken = ;", FactsRead)
	if _, err := selected.Execute(t.Context(), Invocation{}, host); err == nil || host.facts != 0 {
		t.Fatalf("bad script: %v, facts=%d", err, host.facts)
	}
}
