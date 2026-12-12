package executor

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/util"
)

// PooledConnection wraps a connection with metadata for lifecycle management
type PooledConnection struct {
	identity  string
	client    *util.SSHClient
	lastUsed  time.Time
	createdAt time.Time
	useCount  int64
	active    int
}

// SSHConnectionPool manages persistent SSH connections with thread safety
type SSHConnectionPool struct {
	sequence      uint64
	mu            sync.RWMutex
	connections   map[string]*PooledConnection
	timeout       time.Duration
	maxIdleTime   time.Duration
	maxPoolSize   int
	cleanupTicker *time.Ticker
	stopCleanup   chan struct{}
	closeOnce     sync.Once
	closed        bool
}

// PoolConfig contains connection pool configuration
type PoolConfig struct {
	Timeout         time.Duration
	MaxIdleTime     time.Duration
	MaxPoolSize     int
	CleanupInterval time.Duration
}

// DefaultPoolConfig provides safe default values
var DefaultPoolConfig = PoolConfig{
	Timeout:         30 * time.Second,
	MaxIdleTime:     5 * time.Minute,
	MaxPoolSize:     100,
	CleanupInterval: 1 * time.Minute,
}

// NewSSHConnectionPool creates a new connection pool with background cleanup
func NewSSHConnectionPool(config PoolConfig) *SSHConnectionPool {
	if config.Timeout <= 0 {
		config.Timeout = DefaultPoolConfig.Timeout
	}
	if config.CleanupInterval <= 0 {
		config.CleanupInterval = DefaultPoolConfig.CleanupInterval
	}
	if config.MaxPoolSize <= 0 {
		config.MaxPoolSize = DefaultPoolConfig.MaxPoolSize
	}
	if config.MaxIdleTime <= 0 {
		config.MaxIdleTime = DefaultPoolConfig.MaxIdleTime
	}
	pool := &SSHConnectionPool{
		connections:   make(map[string]*PooledConnection),
		timeout:       config.Timeout,
		maxIdleTime:   config.MaxIdleTime,
		maxPoolSize:   config.MaxPoolSize,
		cleanupTicker: time.NewTicker(config.CleanupInterval),
		stopCleanup:   make(chan struct{}),
	}

	// Start background cleanup routine
	go pool.cleanupRoutine()

	return pool
}

// GetClient retrieves an existing connection or creates a new one
func (p *SSHConnectionPool) GetClient(server config.Server, global config.GlobalConfig) (*util.SSHClient, error) {
	client, err := p.Acquire(context.Background(), server, global)
	if err == nil {
		p.Release(client)
	}
	return client, err
}

// Acquire leases an exclusive transport until Release. Cancellation can close
// the whole SSH client to interrupt blocked channel opens and SFTP operations.
func (p *SSHConnectionPool) Acquire(ctx context.Context, server config.Server, global config.GlobalConfig) (*util.SSHClient, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	server = global.EffectiveServer(server)
	credentials, _ := json.Marshal(struct {
		Password, KeyPath, Passphrase, KnownHosts string
		Agent                                     *bool
		Strict                                    *bool
		Jumps                                     *[]config.SSHJump
	}{server.Password, server.KeyPath, server.KeyPassphrase, global.KnownHostsPath, server.UseSSHAgent, global.StrictHostKeyCheck, server.ProxyJump})
	key := fmt.Sprintf("%s/%x", serverKey(server), sha256.Sum256(credentials))
	p.mu.Lock()
	cached, err := p.takeIdleLocked(ctx, key)
	p.mu.Unlock()
	if cached != nil || err != nil {
		return cached, err
	}

	sshConfig := global.SSHConfig(server)
	sshConfig.Timeout = p.timeout
	client, err := util.NewSSHClientWithContext(ctx, sshConfig)
	if err != nil {
		return nil, err
	}

	p.mu.Lock()
	// Another task may have released a matching connection during the dial.
	cached, err = p.takeIdleLocked(ctx, key)
	if cached != nil || err != nil {
		p.mu.Unlock()
		client.Close()
		return cached, err
	}
	if len(p.connections) >= p.maxPoolSize && !p.removeOldestLocked() {
		p.mu.Unlock()
		client.Close()
		return nil, fmt.Errorf("connection pool exhausted: all %d connections are active", p.maxPoolSize)
	}
	p.sequence++
	now := time.Now()
	p.connections[fmt.Sprint(p.sequence)] = &PooledConnection{
		identity: key, client: client, lastUsed: now, createdAt: now, useCount: 1, active: 1,
	}
	p.mu.Unlock()
	return client, nil
}

// Multiple leases may target the same identity, but only idle clients are reusable.
func (p *SSHConnectionPool) takeIdleLocked(ctx context.Context, key string) (*util.SSHClient, error) {
	if p.closed {
		return nil, fmt.Errorf("connection pool closed")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	available := len(p.connections) < p.maxPoolSize
	for id, conn := range p.connections {
		if conn.client == nil || !conn.client.IsAlive() {
			delete(p.connections, id)
			available = true
			if conn.client != nil {
				conn.client.Close()
			}
			continue
		}
		if conn.active != 0 {
			continue
		}
		available = true
		if conn.identity != key {
			continue
		}
		conn.active = 1
		conn.lastUsed = time.Now()
		conn.useCount++
		return conn.client, nil
	}
	if !available {
		return nil, fmt.Errorf("connection pool exhausted: all %d connections are active", p.maxPoolSize)
	}
	return nil, nil
}

func (p *SSHConnectionPool) Release(client *util.SSHClient) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, conn := range p.connections {
		if conn.client == client && conn.active > 0 {
			conn.active--
			conn.lastUsed = time.Now()
			return
		}
	}
}

// removeOldestConnection removes the least recently used connection
func (p *SSHConnectionPool) removeOldestConnection() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.removeOldestLocked()
}
func (p *SSHConnectionPool) removeOldestLocked() bool {
	var oldestKey string
	var oldestTime time.Time

	for key, conn := range p.connections {
		if conn.active > 0 {
			continue
		}
		if oldestTime.IsZero() || conn.lastUsed.Before(oldestTime) {
			oldestKey = key
			oldestTime = conn.lastUsed
		}
	}

	if oldestKey != "" {
		conn := p.connections[oldestKey]
		delete(p.connections, oldestKey)
		if conn.client != nil {
			conn.client.Close()
		}
		return true
	}
	return false
}

// cleanupRoutine runs in background to clean idle connections
func (p *SSHConnectionPool) cleanupRoutine() {
	for {
		select {
		case <-p.cleanupTicker.C:
			p.cleanupIdleConnections()
		case <-p.stopCleanup:
			return
		}
	}
}

// cleanupIdleConnections removes connections that have been idle too long
func (p *SSHConnectionPool) cleanupIdleConnections() {
	p.mu.Lock()
	defer p.mu.Unlock()

	now := time.Now()
	for key, conn := range p.connections {
		idleTime := now.Sub(conn.lastUsed)
		if conn.active == 0 && idleTime > p.maxIdleTime {
			if conn.client != nil {
				conn.client.Close()
			}
			delete(p.connections, key)
		}
	}
}

// CloseAll closes all connections and stops cleanup routine
func (p *SSHConnectionPool) CloseAll() {
	// Stop cleanup routine
	p.closeOnce.Do(func() { close(p.stopCleanup); p.cleanupTicker.Stop() })

	p.mu.Lock()
	defer p.mu.Unlock()

	p.closed = true
	for key, conn := range p.connections {
		if conn.client != nil {
			conn.client.Close()
		}
		delete(p.connections, key)
	}
}

// GetStats returns pool statistics
func (p *SSHConnectionPool) GetStats() map[string]interface{} {
	p.mu.RLock()
	defer p.mu.RUnlock()

	stats := map[string]interface{}{
		"total_connections": len(p.connections),
		"max_pool_size":     p.maxPoolSize,
		"max_idle_time":     p.maxIdleTime.String(),
	}

	// Calculate usage statistics
	totalUses := int64(0)
	oldest := time.Now()
	newest := time.Time{}

	for _, conn := range p.connections {
		totalUses += conn.useCount
		if conn.createdAt.Before(oldest) {
			oldest = conn.createdAt
		}
		if conn.lastUsed.After(newest) {
			newest = conn.lastUsed
		}
	}

	stats["total_uses"] = totalUses
	if !newest.IsZero() {
		stats["oldest_connection_age"] = time.Since(oldest).String()
		stats["most_recent_use"] = time.Since(newest).String()
	}

	return stats
}
