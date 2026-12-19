package extension

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/dop251/goja"
)

func testGojaBundle(digest, entry, source string) VerifiedBundle {
	return VerifiedBundle{
		Digest: digest,
		Manifest: Manifest{
			Runtime: RuntimeSpec{
				Entry: entry,
			},
		},
		files: map[string][]byte{
			entry: []byte(source),
		},
	}
}

func TestGojaProgramCacheConcurrentSameKeyReuse(t *testing.T) {
	cache := newGojaProgramCache(maxGojaProgramCacheEntries)
	bundle := testGojaBundle("digest-same", "entry.js", "module.exports = function () { return { message: 'ok' }; };")

	entered := make(chan struct{})
	release := make(chan struct{})
	var compiles atomic.Int32
	cache.compile = func(entry string, source []byte) (*goja.Program, error) {
		if compiles.Add(1) == 1 {
			close(entered)
			<-release
		}
		return compileGojaEntry(entry, source)
	}

	const workers = 6
	results := make([]*goja.Program, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := range workers {
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = cache.getOrCompile(context.Background(), bundle)
		}(i)
	}

	<-entered
	close(release)
	wg.Wait()

	if got := compiles.Load(); got != 1 {
		t.Fatalf("expected 1 compile for concurrent same-key misses, got %d", got)
	}
	first := results[0]
	if first == nil {
		t.Fatal("expected non-nil compiled program")
	}
	for i := range workers {
		if errs[i] != nil {
			t.Fatalf("worker %d returned unexpected error: %v", i, errs[i])
		}
		if results[i] != first {
			t.Fatalf("worker %d did not reuse the same *goja.Program instance", i)
		}
	}
}

func TestGojaProgramCacheFastHitDoesNotWaitForCompile(t *testing.T) {
	cache := newGojaProgramCache(maxGojaProgramCacheEntries)
	cachedBundle := testGojaBundle("digest-a", "a.js", "module.exports = function () { return { message: 'a' }; };")
	slowBundle := testGojaBundle("digest-b", "b.js", "module.exports = function () { return { message: 'b' }; };")

	firstProg, err := cache.getOrCompile(context.Background(), cachedBundle)
	if err != nil {
		t.Fatalf("warmup compile failed: %v", err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	cache.compile = func(entry string, source []byte) (*goja.Program, error) {
		close(entered)
		<-release
		return compileGojaEntry(entry, source)
	}

	slowDone := make(chan error, 1)
	go func() {
		_, err := cache.getOrCompile(context.Background(), slowBundle)
		slowDone <- err
	}()

	<-entered

	hitProg, err := cache.getOrCompile(context.Background(), cachedBundle)
	if err != nil {
		close(release)
		t.Fatalf("fast hit returned unexpected error: %v", err)
	}
	if hitProg != firstProg {
		close(release)
		t.Fatal("fast hit did not return cached program")
	}

	close(release)
	if err := <-slowDone; err != nil {
		t.Fatalf("slow compile returned unexpected error: %v", err)
	}
}

func TestGojaProgramCacheSameDigestDifferentSourceAndPath(t *testing.T) {
	cache := newGojaProgramCache(maxGojaProgramCacheEntries)
	const sharedDigest = "sha256:shared"

	var compiles atomic.Int32
	cache.compile = func(entry string, source []byte) (*goja.Program, error) {
		compiles.Add(1)
		return compileGojaEntry(entry, source)
	}

	b1 := testGojaBundle(sharedDigest, "one.js", "module.exports = function () { return { message: 'one' }; };")
	b2 := testGojaBundle(sharedDigest, "one.js", "module.exports = function () { return { message: 'two' }; };")
	b3 := testGojaBundle(sharedDigest, "two.js", "module.exports = function () { return { message: 'one' }; };")

	p1, err := cache.getOrCompile(context.Background(), b1)
	if err != nil {
		t.Fatalf("compile b1 failed: %v", err)
	}
	p2, err := cache.getOrCompile(context.Background(), b2)
	if err != nil {
		t.Fatalf("compile b2 failed: %v", err)
	}
	p3, err := cache.getOrCompile(context.Background(), b3)
	if err != nil {
		t.Fatalf("compile b3 failed: %v", err)
	}

	if got := compiles.Load(); got != 3 {
		t.Fatalf("expected 3 distinct compilations for same digest with different content/path, got %d", got)
	}
	if p1 == p2 || p1 == p3 || p2 == p3 {
		t.Fatal("expected distinct *goja.Program instances for different content or entry path")
	}
}

func TestGojaProgramCacheCompileErrorsNotCached(t *testing.T) {
	cache := newGojaProgramCache(maxGojaProgramCacheEntries)

	var compiles atomic.Int32
	cache.compile = func(entry string, source []byte) (*goja.Program, error) {
		compiles.Add(1)
		return compileGojaEntry(entry, source)
	}

	// 第 1 行严格模式包装后，源码第 2 行在报错中仍应保留文件名与行号。
	badBundle := testGojaBundle("digest-bad", "broken/entry.js", "const a = 1;\nconst b = ;\n")
	_, err1 := cache.getOrCompile(context.Background(), badBundle)
	if err1 == nil {
		t.Fatal("expected parse error for invalid script")
	}
	if !strings.HasPrefix(err1.Error(), "parse plugin entry: ") {
		t.Fatalf("unexpected error prefix: %q", err1.Error())
	}
	if !strings.Contains(err1.Error(), "broken/entry.js: Line 3:") {
		t.Fatalf("expected filename and line number in error, got %q", err1.Error())
	}

	_, err2 := cache.getOrCompile(context.Background(), badBundle)
	if err2 == nil {
		t.Fatal("expected parse error on retry")
	}
	if got := compiles.Load(); got != 2 {
		t.Fatalf("expected compile error not to be cached (2 attempts), got %d", got)
	}

	// 严格模式下重复参数属于编译阶段或解析阶段错误，此处额外验证 compile 错误路径。
	strictBundle := testGojaBundle("digest-strict", "strict/entry.js", "function f(a, a) { return a; }\n")
	_, err3 := cache.getOrCompile(context.Background(), strictBundle)
	if err3 == nil {
		t.Fatal("expected error for invalid strict-mode function")
	}
	if !strings.Contains(err3.Error(), "strict/entry.js") {
		t.Fatalf("expected filename in error, got %q", err3.Error())
	}
}

func TestGojaProgramCacheLRUBoundary(t *testing.T) {
	cache := newGojaProgramCache(maxGojaProgramCacheEntries)

	compileCounts := make(map[string]int)
	cache.compile = func(entry string, source []byte) (*goja.Program, error) {
		compileCounts[entry]++
		return compileGojaEntry(entry, source)
	}

	bundles := make([]VerifiedBundle, maxGojaProgramCacheEntries+1)
	programs := make([]*goja.Program, maxGojaProgramCacheEntries+1)
	for i := range bundles {
		entry := fmt.Sprintf("plugin-%d.js", i)
		source := fmt.Sprintf("module.exports = function () { return { message: '%d' }; };", i)
		bundles[i] = testGojaBundle("digest-lru", entry, source)
	}

	// 填满 8 项上限。
	for i := range maxGojaProgramCacheEntries {
		prog, err := cache.getOrCompile(context.Background(), bundles[i])
		if err != nil {
			t.Fatalf("compile bundle %d failed: %v", i, err)
		}
		programs[i] = prog
	}

	// 访问最旧的 0 号，使其刷新为最近使用；1 号变为最久未使用。
	refreshed, err := cache.getOrCompile(context.Background(), bundles[0])
	if err != nil {
		t.Fatalf("refresh bundle 0 failed: %v", err)
	}
	if refreshed != programs[0] {
		t.Fatal("expected bundle 0 to hit cache")
	}

	// 插入第 9 项，应淘汰 1 号。
	prog8, err := cache.getOrCompile(context.Background(), bundles[maxGojaProgramCacheEntries])
	if err != nil {
		t.Fatalf("compile bundle 8 failed: %v", err)
	}
	programs[maxGojaProgramCacheEntries] = prog8

	if got := len(cache.entries); got != maxGojaProgramCacheEntries {
		t.Fatalf("expected cache size %d, got %d", maxGojaProgramCacheEntries, got)
	}

	// 0 号应仍命中缓存。
	if _, err := cache.getOrCompile(context.Background(), bundles[0]); err != nil {
		t.Fatalf("access bundle 0 after eviction failed: %v", err)
	}
	if got := compileCounts["plugin-0.js"]; got != 1 {
		t.Fatalf("expected bundle 0 to remain cached (1 compile), got %d", got)
	}

	// 1 号已被淘汰，再次访问会重新编译。
	if _, err := cache.getOrCompile(context.Background(), bundles[1]); err != nil {
		t.Fatalf("recompile bundle 1 failed: %v", err)
	}
	if got := compileCounts["plugin-1.js"]; got != 2 {
		t.Fatalf("expected bundle 1 to be evicted and recompiled (2 compiles), got %d", got)
	}
}

func TestGojaProgramCacheWaitCancellation(t *testing.T) {
	cache := newGojaProgramCache(maxGojaProgramCacheEntries)
	holderBundle := testGojaBundle("digest-hold", "hold.js", "module.exports = function () { return { message: 'hold' }; };")
	waiterBundle := testGojaBundle("digest-wait", "wait.js", "module.exports = function () { return { message: 'wait' }; };")

	entered := make(chan struct{})
	release := make(chan struct{})
	cache.compile = func(entry string, source []byte) (*goja.Program, error) {
		if entry == "hold.js" {
			close(entered)
			<-release
		}
		return compileGojaEntry(entry, source)
	}

	holderDone := make(chan error, 1)
	go func() {
		_, err := cache.getOrCompile(context.Background(), holderBundle)
		holderDone <- err
	}()
	<-entered

	// 编译门被占用期间，取消的等待方必须立即返回 context.Canceled，不等待 holder 释放。
	waitCtx, cancel := context.WithCancel(context.Background())
	waiterDone := make(chan error, 1)
	go func() {
		_, err := cache.getOrCompile(waitCtx, waiterBundle)
		waiterDone <- err
	}()
	cancel()

	if err := <-waiterDone; !errors.Is(err, context.Canceled) {
		close(release)
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	// 释放编译门后，后续调用仍可正常完成。
	close(release)
	if err := <-holderDone; err != nil {
		t.Fatalf("holder compile failed: %v", err)
	}
	if _, err := cache.getOrCompile(context.Background(), waiterBundle); err != nil {
		t.Fatalf("subsequent waiter compile failed: %v", err)
	}
}
