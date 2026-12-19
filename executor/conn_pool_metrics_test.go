package executor

import (
	"context"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPoolMetricsNilAndValueSnapshot(t *testing.T) {
	var nilPool *SSHConnectionPool
	if got := nilPool.Metrics(); got != (PoolMetrics{}) {
		t.Fatalf("nil pool Metrics() = %+v, want zero value", got)
	}

	server, global, _ := reviewSSH(t, false)
	pool := NewSSHConnectionPool(PoolConfig{MaxPoolSize: 2})
	defer pool.CloseAll()

	before := pool.Metrics()
	if before.Capacity != 2 || before.Active != 0 || before.Idle != 0 || before.Dialing != 0 {
		t.Fatalf("initial metrics = %+v", before)
	}

	client, err := pool.Acquire(t.Context(), server, global)
	if err != nil {
		t.Fatal(err)
	}
	afterAcquire := pool.Metrics()
	if before != (PoolMetrics{Capacity: 2}) {
		t.Fatalf("previous snapshot mutated: %+v", before)
	}
	if afterAcquire.Active != 1 || afterAcquire.Idle != 0 || afterAcquire.Dials != 1 || afterAcquire.PeakInUse != 1 {
		t.Fatalf("after acquire metrics = %+v", afterAcquire)
	}
	if afterAcquire.DialDuration <= 0 {
		t.Fatalf("expected DialDuration > 0, got %v", afterAcquire.DialDuration)
	}

	pool.Release(client)
	afterRelease := pool.Metrics()
	if afterRelease.Active != 0 || afterRelease.Idle != 1 || afterRelease.PeakInUse != 1 {
		t.Fatalf("after release metrics = %+v", afterRelease)
	}

	// 兼容现有 GetStats 键和值。
	stats := pool.GetStats()
	if stats["total_connections"] != 1 || stats["dialing_connections"] != 0 || stats["max_pool_size"] != 2 {
		t.Fatalf("unexpected GetStats = %#v", stats)
	}
}

func TestPoolMetricsReuseAndExhausted(t *testing.T) {
	server, global, _ := reviewSSH(t, false)
	pool := NewSSHConnectionPool(PoolConfig{MaxPoolSize: 2})
	defer pool.CloseAll()

	first, err := pool.Acquire(t.Context(), server, global)
	if err != nil {
		t.Fatal(err)
	}
	pool.Release(first)

	reused, err := pool.Acquire(t.Context(), server, global)
	if err != nil {
		t.Fatal(err)
	}
	if reused != first {
		t.Fatal("expected idle connection to be reused")
	}

	second, err := pool.Acquire(t.Context(), server, global)
	if err != nil {
		t.Fatal(err)
	}

	// 容量已满且均为 active，应触发 Exhausted 且不增加 Dials。
	if _, err := pool.Acquire(t.Context(), server, global); err == nil || !strings.Contains(err.Error(), "exhausted") {
		t.Fatalf("expected exhausted error, got %v", err)
	}

	m := pool.Metrics()
	if m.Active != 2 || m.Idle != 0 || m.Dialing != 0 || m.Capacity != 2 {
		t.Fatalf("unexpected gauges: %+v", m)
	}
	if m.PeakInUse != 2 || m.Reuses != 1 || m.Dials != 2 || m.DialFailures != 0 || m.Exhausted != 1 {
		t.Fatalf("unexpected counters: %+v", m)
	}

	// 重复 Release 不应使 Active 变为负数。
	pool.Release(reused)
	pool.Release(reused)
	pool.Release(second)
	afterRelease := pool.Metrics()
	if afterRelease.Active != 0 || afterRelease.Idle != 2 {
		t.Fatalf("after duplicate release metrics = %+v", afterRelease)
	}
}

func TestPoolMetricsConcurrentDialAndPeak(t *testing.T) {
	server, global, _ := reviewSSH(t, false)
	const concurrency = 4
	pool := NewSSHConnectionPool(PoolConfig{MaxPoolSize: concurrency})
	defer pool.CloseAll()

	entered := make(chan struct{}, concurrency)
	releaseDial := make(chan struct{})
	dialer := server
	var stdDialer net.Dialer
	dialer.SSHDialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		entered <- struct{}{}
		<-releaseDial
		return stdDialer.DialContext(ctx, network, addr)
	}

	var wg sync.WaitGroup
	errs := make(chan error, concurrency)

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			client, err := pool.Acquire(t.Context(), dialer, global)
			if err != nil {
				errs <- err
				return
			}
			// 保持借出直到主 goroutine 校验完 Active/PeakInUse。
			<-releaseDial
			pool.Release(client)
		}()
	}

	for i := 0; i < concurrency; i++ {
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for concurrent dials to start")
		}
	}

	during := pool.Metrics()
	if during.Dialing != concurrency || during.Active != 0 || during.PeakInUse != concurrency || during.Dials != concurrency {
		t.Fatalf("during concurrent dial metrics = %+v", during)
	}

	// 所有槽位均在拨号中，额外 Acquire 应计入 Exhausted。
	if _, err := pool.Acquire(t.Context(), server, global); err == nil || !strings.Contains(err.Error(), "exhausted") {
		t.Fatalf("expected exhausted while dialing, got %v", err)
	}

	close(releaseDial)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Acquire failed: %v", err)
	}

	after := pool.Metrics()
	if after.Active != 0 || after.Idle != concurrency || after.Dialing != 0 {
		t.Fatalf("after concurrent dial gauges = %+v", after)
	}
	if after.PeakInUse != concurrency || after.Dials != concurrency || after.DialFailures != 0 || after.Exhausted != 1 {
		t.Fatalf("after concurrent dial counters = %+v", after)
	}
	if after.DialDuration <= 0 {
		t.Fatalf("expected DialDuration > 0, got %v", after.DialDuration)
	}
}

func TestPoolMetricsDialFailureAndCancellation(t *testing.T) {
	server, global, _ := reviewSSH(t, false)
	pool := NewSSHConnectionPool(PoolConfig{MaxPoolSize: 2})
	defer pool.CloseAll()

	// 1. 预先取消的 ctx 不应开始拨号，不计入 Dials/DialFailures/Exhausted。
	preCanceled, cancelPre := context.WithCancel(t.Context())
	cancelPre()
	if _, err := pool.Acquire(preCanceled, server, global); err == nil {
		t.Fatal("expected pre-canceled Acquire error")
	}
	if m := pool.Metrics(); m.Dials != 0 || m.DialFailures != 0 || m.Exhausted != 0 {
		t.Fatalf("pre-canceled Acquire should not affect dial metrics: %+v", m)
	}

	// 2. 普通拨号失败（带耗时），计入 Dials、DialFailures 和 DialDuration。
	broken := server
	broken.SSHDialContext = func(context.Context, string, string) (net.Conn, error) {
		time.Sleep(15 * time.Millisecond)
		return nil, net.ErrClosed
	}
	if _, err := pool.Acquire(t.Context(), broken, global); err == nil {
		t.Fatal("expected dial failure")
	}
	afterFail := pool.Metrics()
	if afterFail.Dialing != 0 || afterFail.Active != 0 || afterFail.Dials != 1 || afterFail.DialFailures != 1 || afterFail.PeakInUse != 1 {
		t.Fatalf("after dial failure metrics = %+v", afterFail)
	}
	if afterFail.DialDuration < 10*time.Millisecond {
		t.Fatalf("expected DialDuration to include failed dial, got %v", afterFail.DialDuration)
	}

	// 3. 拨号过程中被取消，计入 Dials、DialFailures 和 DialDuration。
	entered := make(chan struct{})
	canceled := server
	canceled.SSHDialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		close(entered)
		<-ctx.Done()
		time.Sleep(10 * time.Millisecond)
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := pool.Acquire(ctx, canceled, global)
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("canceled dial did not start")
	}
	if during := pool.Metrics(); during.Dialing != 1 || during.Dials != 2 {
		t.Fatalf("during canceled dial metrics = %+v", during)
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected canceled dial error")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("canceled dial did not exit")
	}

	afterCancel := pool.Metrics()
	if afterCancel.Dialing != 0 || afterCancel.Dials != 2 || afterCancel.DialFailures != 2 {
		t.Fatalf("after canceled dial metrics = %+v", afterCancel)
	}
	if afterCancel.DialDuration <= afterFail.DialDuration {
		t.Fatalf("expected DialDuration to accumulate canceled dial: before=%v after=%v", afterFail.DialDuration, afterCancel.DialDuration)
	}
}

func TestPoolMetricsReadableAfterClose(t *testing.T) {
	server, global, _ := reviewSSH(t, false)
	pool := NewSSHConnectionPool(PoolConfig{MaxPoolSize: 2})

	first, err := pool.Acquire(t.Context(), server, global)
	if err != nil {
		t.Fatal(err)
	}
	pool.Release(first)
	reused, err := pool.Acquire(t.Context(), server, global)
	if err != nil {
		t.Fatal(err)
	}

	// 启动一个阻塞拨号并在 CloseAll 时中断它。
	entered := make(chan struct{})
	blocked := server
	blocked.SSHDialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		close(entered)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	done := make(chan error, 1)
	go func() {
		_, err := pool.Acquire(t.Context(), blocked, global)
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("blocked dial did not start")
	}

	pool.CloseAll()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected closed pool dial error")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("CloseAll did not interrupt dial")
	}
	pool.Release(reused)

	// 关闭后再调用 Acquire，不应增加 Dials 或 Exhausted。
	if _, err := pool.Acquire(t.Context(), server, global); err == nil {
		t.Fatal("expected closed pool error")
	}

	m := pool.Metrics()
	if m.Active != 0 || m.Idle != 0 || m.Dialing != 0 || m.Capacity != 2 {
		t.Fatalf("after close gauges = %+v", m)
	}
	if m.PeakInUse != 2 || m.Reuses != 1 || m.Dials != 2 || m.DialFailures != 1 || m.Exhausted != 0 {
		t.Fatalf("after close cumulative metrics = %+v", m)
	}
	if m.DialDuration <= 0 {
		t.Fatalf("expected DialDuration > 0 after close, got %v", m.DialDuration)
	}
}

func TestPoolMetricsConcurrentReadsRaceFree(t *testing.T) {
	server, global, _ := reviewSSH(t, false)
	pool := NewSSHConnectionPool(PoolConfig{MaxPoolSize: 3})
	defer pool.CloseAll()

	var stop atomic.Bool
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() {
				m := pool.Metrics()
				if m.Active < 0 || m.Idle < 0 || m.Dialing < 0 {
					t.Errorf("negative gauge in snapshot: %+v", m)
				}
				if m.Active+m.Dialing > m.PeakInUse {
					t.Errorf("inconsistent snapshot: active(%d)+dialing(%d) > peak(%d)", m.Active, m.Dialing, m.PeakInUse)
				}
			}
		}()
	}

	for i := 0; i < 10; i++ {
		client, err := pool.Acquire(t.Context(), server, global)
		if err != nil {
			t.Fatal(err)
		}
		pool.Release(client)
	}
	stop.Store(true)
	wg.Wait()
}
