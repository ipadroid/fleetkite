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
	client    *util.SSHClient
	lastUsed  time.Time
	createdAt time.Time
	useCount  int64
	active    int
}

// SSHConnectionPool manages persistent SSH connections with thread safety
type SSHConnectionPool struct {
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

// Acquire pins the connection until Release. Active connections are never evicted.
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
	if conn := p.getExistingConnection(key); conn != nil {
		return conn.client, nil
	}
	return p.createAndStoreConnectionContext(ctx, key, server, global)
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

// getExistingConnection attempts to retrieve and validate an existing connection
func (p *SSHConnectionPool) getExistingConnection(key string) *PooledConnection {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.closed {
		return nil
	}
	conn, ok := p.connections[key]
	if !ok {
		return nil
	}

	// Check if connection is alive (handle nil client for test scenarios)
	if conn.client == nil || !conn.client.IsAlive() {
		// Connection is dead, remove it
		if conn.client != nil {
			conn.client.Close()
		}
		delete(p.connections, key)
		return nil
	}

	// Update last used time (within lock to prevent TOCTOU race)
	conn.lastUsed = time.Now()
	conn.useCount++
	conn.active++

	return conn
}

// createAndStoreConnection creates and stores a new connection
func (p *SSHConnectionPool) createAndStoreConnection(key string, server config.Server, global config.GlobalConfig) (*util.SSHClient, error) {
	return p.createAndStoreConnectionContext(context.Background(), key, server, global)
}
func (p *SSHConnectionPool) createAndStoreConnectionContext(ctx context.Context, key string, server config.Server, global config.GlobalConfig) (*util.SSHClient, error) {
	server = global.EffectiveServer(server)

	sshConfig := global.SSHConfig(server)
	sshConfig.Timeout = p.timeout

	// Fast check under lock before initiating dial
	p.mu.Lock()
	if conn, ok := p.connections[key]; ok && conn.client != nil && conn.client.IsAlive() {
		conn.lastUsed = time.Now()
		conn.useCount++
		conn.active++
		p.mu.Unlock()
		return conn.client, nil
	}
	p.mu.Unlock()

	// Execute slow network dial and SSH handshake outside the global lock
	newClient, err := util.NewSSHClientWithContext(ctx, sshConfig)
	if err != nil {
		return nil, err
	}

	// Acquire lock to store connection with double-checking
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.closed {
		newClient.Close()
		return nil, fmt.Errorf("connection pool closed")
	}

	// Double-check: in case another goroutine created it while we dialed
	if conn, ok := p.connections[key]; ok && conn.client != nil && conn.client.IsAlive() {
		conn.lastUsed = time.Now()
		conn.useCount++
		conn.active++
		// Clean up the redundant client
		newClient.Close()
		return conn.client, nil
	}

	// Check pool size limit
	if len(p.connections) >= p.maxPoolSize {
		// Remove oldest connection
		if !p.removeOldestLocked() {
			newClient.Close()
			return nil, fmt.Errorf("connection pool exhausted: all %d connections are active", p.maxPoolSize)
		}
	}

	// Store connection
	p.connections[key] = &PooledConnection{
		client:    newClient,
		lastUsed:  time.Now(),
		createdAt: time.Now(),
		useCount:  1,
		active:    1,
	}

	return newClient, nil
}

// removeConnection safely removes and closes a connection
func (p *SSHConnectionPool) removeConnection(key string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if conn, ok := p.connections[key]; ok {
		if conn.client != nil {
			conn.client.Close()
		}
		delete(p.connections, key)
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
