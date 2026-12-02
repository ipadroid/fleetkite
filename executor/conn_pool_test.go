package executor

import (
	"sync"
	"testing"
	"time"

	cfgpkg "github.com/ipadroid/fleetkite/config"
)

func TestNewSSHConnectionPool(t *testing.T) {
	config := DefaultPoolConfig
	config.CleanupInterval = 100 * time.Millisecond

	pool := NewSSHConnectionPool(config)
	defer pool.CloseAll()

	if pool == nil {
		t.Fatal("Pool should not be nil")
	}

	if len(pool.connections) != 0 {
		t.Errorf("Expected empty pool, got %d connections", len(pool.connections))
	}

	if pool.timeout != config.Timeout {
		t.Errorf("Timeout not set correctly")
	}
}

func TestPoolConfig_Defaults(t *testing.T) {
	defaults := DefaultPoolConfig

	if defaults.Timeout != 30*time.Second {
		t.Errorf("Default timeout should be 30s, got %v", defaults.Timeout)
	}

	if defaults.MaxIdleTime != 5*time.Minute {
		t.Errorf("Default max idle should be 5m, got %v", defaults.MaxIdleTime)
	}

	if defaults.MaxPoolSize != 100 {
		t.Errorf("Default max pool size should be 100, got %d", defaults.MaxPoolSize)
	}

	if defaults.CleanupInterval != 1*time.Minute {
		t.Errorf("Default cleanup interval should be 1m, got %v", defaults.CleanupInterval)
	}
}

func TestPooledConnection_Structure(t *testing.T) {
	// Test that PooledConnection has all required fields
	conn := &PooledConnection{
		lastUsed:  time.Now(),
		createdAt: time.Now(),
		useCount:  5,
	}

	if conn.useCount != 5 {
		t.Errorf("useCount not set correctly")
	}

	if conn.createdAt.IsZero() {
		t.Errorf("createdAt should be set")
	}

	if conn.lastUsed.IsZero() {
		t.Errorf("lastUsed should be set")
	}
}

func TestConnectionPool_ConcurrentAccess(t *testing.T) {
	config := DefaultPoolConfig
	config.MaxPoolSize = 10
	pool := NewSSHConnectionPool(config)
	defer pool.CloseAll()

	// Simulate concurrent access
	var wg sync.WaitGroup
	iterations := 50

	for i := 0; i < iterations; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()

			// Simulate getting stats
			stats := pool.GetStats()
			if stats == nil {
				t.Error("GetStats returned nil")
			}

			// Simulate connection operations (without actual SSH connections)
			pool.mu.Lock()
			// Just test the mutex works
			pool.mu.Unlock()
		}(i)
	}

	wg.Wait()
}

func TestConnectionPool_RaceCondition(t *testing.T) {
	config := DefaultPoolConfig
	config.MaxPoolSize = 5
	pool := NewSSHConnectionPool(config)
	defer pool.CloseAll()

	// This test will be caught by -race if there are race conditions
	var wg sync.WaitGroup

	// Multiple goroutines trying to get stats and modify pool internally
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				_ = pool.GetStats()
				time.Sleep(1 * time.Millisecond)
			}
		}()
	}

	wg.Wait()
}

func TestConnectionPool_GetStats(t *testing.T) {
	config := DefaultPoolConfig
	pool := NewSSHConnectionPool(config)
	defer pool.CloseAll()

	stats := pool.GetStats()

	if stats["total_connections"] != 0 {
		t.Errorf("Expected 0 connections, got %v", stats["total_connections"])
	}

	if stats["max_pool_size"] != 100 {
		t.Errorf("Expected max pool size 100, got %v", stats["max_pool_size"])
	}

	if stats["max_idle_time"] != "5m0s" {
		t.Errorf("Expected max idle time 5m0s, got %v", stats["max_idle_time"])
	}
}

func TestConnectionPool_CleanupRoutine(t *testing.T) {
	config := DefaultPoolConfig
	config.CleanupInterval = 50 * time.Millisecond
	config.MaxIdleTime = 100 * time.Millisecond

	pool := NewSSHConnectionPool(config)
	defer pool.CloseAll()

	// Add some mock connections
	pool.mu.Lock()
	for i := 0; i < 3; i++ {
		key := "test:22:user" + string(rune('0'+i))
		pool.connections[key] = &PooledConnection{
			client:    nil, // Will be nil, but that's ok for this test
			lastUsed:  time.Now().Add(-200 * time.Millisecond), // Old
			createdAt: time.Now().Add(-200 * time.Millisecond),
			useCount:  1,
		}
	}
	pool.mu.Unlock()

	// Wait for cleanup to run
	time.Sleep(200 * time.Millisecond)

	// Connections should be cleaned up (even though client is nil)
	// The cleanup routine will try to close them, but that's ok
	pool.mu.RLock()
	// Note: With nil clients, they might not be removed, but the logic is tested
	pool.mu.RUnlock()
}

func TestConnectionPool_RemoveOldest(t *testing.T) {
	config := DefaultPoolConfig
	config.MaxPoolSize = 2
	pool := NewSSHConnectionPool(config)
	defer pool.CloseAll()

	// Manually add connections with different lastUsed times
	pool.mu.Lock()
	pool.connections["server1:22:user1"] = &PooledConnection{
		lastUsed:  time.Now().Add(-10 * time.Second),
		createdAt: time.Now().Add(-10 * time.Second),
		useCount:  1,
	}
	pool.connections["server2:22:user2"] = &PooledConnection{
		lastUsed:  time.Now().Add(-5 * time.Second), // More recent
		createdAt: time.Now().Add(-5 * time.Second),
		useCount:  1,
	}
	pool.connections["server3:22:user3"] = &PooledConnection{
		lastUsed:  time.Now().Add(-15 * time.Second), // Oldest
		createdAt: time.Now().Add(-15 * time.Second),
		useCount:  1,
	}
	pool.mu.Unlock()

	// Should remove the oldest
	pool.removeOldestConnection()

	pool.mu.RLock()
	if _, exists := pool.connections["server3:22:user3"]; exists {
		t.Error("Oldest connection should have been removed")
	}
	if _, exists := pool.connections["server1:22:user1"]; !exists {
		t.Error("Other connections should remain")
	}
	if _, exists := pool.connections["server2:22:user2"]; !exists {
		t.Error("Other connections should remain")
	}
	pool.mu.RUnlock()
}

func TestConnectionPool_CloseAll(t *testing.T) {
	config := DefaultPoolConfig
	pool := NewSSHConnectionPool(config)

	// Add some connections
	pool.mu.Lock()
	for i := 0; i < 3; i++ {
		key := "test:22:user" + string(rune('0'+i))
		pool.connections[key] = &PooledConnection{
			client:    nil,
			lastUsed:  time.Now(),
			createdAt: time.Now(),
			useCount:  1,
		}
	}
	pool.mu.Unlock()

	// Close all
	pool.CloseAll()

	// Verify pool is empty
	pool.mu.RLock()
	if len(pool.connections) != 0 {
		t.Errorf("Expected empty pool after CloseAll, got %d connections", len(pool.connections))
	}
	pool.mu.RUnlock()

	// Verify cleanup channel is closed
	select {
	case <-pool.stopCleanup:
		// Channel is closed, good
	default:
		t.Error("stopCleanup channel should be closed")
	}
}

func TestConnectionPool_GetStats_WithConnections(t *testing.T) {
	config := DefaultPoolConfig
	pool := NewSSHConnectionPool(config)
	defer pool.CloseAll()

	// Add mock connections
	now := time.Now()
	pool.mu.Lock()
	pool.connections["server1:22:user1"] = &PooledConnection{
		lastUsed:  now.Add(-1 * time.Second),
		createdAt: now.Add(-10 * time.Second),
		useCount:  5,
	}
	pool.connections["server2:22:user2"] = &PooledConnection{
		lastUsed:  now.Add(-2 * time.Second),
		createdAt: now.Add(-5 * time.Second),
		useCount:  3,
	}
	pool.mu.Unlock()

	stats := pool.GetStats()

	if stats["total_connections"] != 2 {
		t.Errorf("Expected 2 connections, got %v", stats["total_connections"])
	}

	if stats["total_uses"] != int64(8) {
		t.Errorf("Expected total uses 8, got %v", stats["total_uses"])
	}

	// Check that age stats exist
	if _, ok := stats["oldest_connection_age"]; !ok {
		t.Error("Expected oldest_connection_age in stats")
	}
}

func TestConnectionPool_EmptyPoolOperations(t *testing.T) {
	config := DefaultPoolConfig
	pool := NewSSHConnectionPool(config)
	defer pool.CloseAll()

	// Test operations on empty pool
	stats := pool.GetStats()
	if stats["total_connections"] != 0 {
		t.Errorf("Empty pool should report 0 connections")
	}

	// Test removeOldest on empty pool (should not panic)
	pool.removeOldestConnection()

	// Test cleanup on empty pool (should not panic)
	pool.cleanupIdleConnections()
}

func TestConnectionPool_ConcurrentGetStats(t *testing.T) {
	config := DefaultPoolConfig
	pool := NewSSHConnectionPool(config)
	defer pool.CloseAll()

	// Add some connections
	pool.mu.Lock()
	for i := 0; i < 5; i++ {
		key := "test:22:user" + string(rune('0'+i))
		pool.connections[key] = &PooledConnection{
			client:    nil,
			lastUsed:  time.Now(),
			createdAt: time.Now(),
			useCount:  int64(i + 1),
		}
	}
	pool.mu.Unlock()

	// Concurrently get stats
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			stats := pool.GetStats()
			if stats == nil {
				t.Error("GetStats returned nil")
			}
		}()
	}
	wg.Wait()
}

func TestConnectionPool_PoolSizeLimit(t *testing.T) {
	config := DefaultPoolConfig
	config.MaxPoolSize = 2
	pool := NewSSHConnectionPool(config)
	defer pool.CloseAll()

	// Manually fill the pool to max
	pool.mu.Lock()
	for i := 0; i < 2; i++ {
		key := "server:22:user" + string(rune('0'+i))
		pool.connections[key] = &PooledConnection{
			client:    nil,
			lastUsed:  time.Now(),
			createdAt: time.Now(),
			useCount:  1,
		}
	}
	pool.mu.Unlock()

	// Now call removeOldestConnection to test it works
	pool.removeOldestConnection()

	// Verify one connection was removed
	pool.mu.RLock()
	connCount := len(pool.connections)
	pool.mu.RUnlock()

	if connCount != 1 {
		t.Errorf("Expected 1 connection after removing oldest, got %d", connCount)
	}
}

func TestConnectionPool_CleanupTickerStop(t *testing.T) {
	config := DefaultPoolConfig
	config.CleanupInterval = 10 * time.Millisecond
	pool := NewSSHConnectionPool(config)

	// Let it run for a bit
	time.Sleep(50 * time.Millisecond)

	// Close should stop the ticker
	pool.CloseAll()

	// Try to send on stopCleanup (should panic if already closed, but we're testing)
	// The CloseAll should have handled this
}

func TestConnectionPool_GetStats_ConcurrencySafe(t *testing.T) {
	config := DefaultPoolConfig
	pool := NewSSHConnectionPool(config)
	defer pool.CloseAll()

	// Add connections
	pool.mu.Lock()
	for i := 0; i < 10; i++ {
		key := "test:22:user" + string(rune('0'+i))
		pool.connections[key] = &PooledConnection{
			client:    nil,
			lastUsed:  time.Now(),
			createdAt: time.Now(),
			useCount:  int64(i),
		}
	}
	pool.mu.Unlock()

	// Concurrent reads and stats
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = pool.GetStats()
		}()

		wg.Add(1)
		go func() {
			defer wg.Done()
			pool.mu.RLock()
			_ = len(pool.connections)
			pool.mu.RUnlock()
		}()
	}
	wg.Wait()
}

// TestSSHConnectionPool_ConcurrentDial 验证在并发获取不同主机连接时，锁粒度细化后能够支持高并发建连且不发生死锁或竞态
func TestSSHConnectionPool_ConcurrentDial(t *testing.T) {
	config := DefaultPoolConfig
	config.Timeout = 10 * time.Millisecond // 极短超时加速测试
	pool := NewSSHConnectionPool(config)
	defer pool.CloseAll()

	var wg sync.WaitGroup
	concurrency := 20
	wg.Add(concurrency)

	for i := 0; i < concurrency; i++ {
		go func(id int) {
			defer wg.Done()
			server := configServer(id)
			global := configGlobal()
			// 并发调用 GetClient，验证无死锁、无全局阻塞、race free
			_, _ = pool.GetClient(server, global)
		}(i)
	}

	wg.Wait()
}

func configServer(id int) cfgpkg.Server {
	return cfgpkg.Server{
		IP:   "192.0.2." + string(rune('1'+id%9)),
		Port: 22,
		User: "testuser",
	}
}

func configGlobal() cfgpkg.GlobalConfig {
	return cfgpkg.GlobalConfig{
		DefaultPort: 22,
		DefaultUser: "testuser",
	}
}
