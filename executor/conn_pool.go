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
	dialing       map[string]context.CancelFunc
	active        int
	metrics       poolMetrics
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
		dialing:       make(map[string]context.CancelFunc),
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

// GetClient returns a client after releasing its lease.
//
// Deprecated: use Acquire and defer Release to keep exclusive ownership.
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
	key := connectionIdentity(server, global)
	// Reserve capacity before dialing. The handshake must not hold the pool
	// lock, and CloseAll must be able to interrupt it.
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, fmt.Errorf("connection pool closed")
	}
	if err := ctx.Err(); err != nil {
		p.mu.Unlock()
		return nil, err
	}
	if cached := p.takeIdleLocked(key); cached != nil {
		p.mu.Unlock()
		return cached, nil
	}
	if len(p.connections)+len(p.dialing) >= p.maxPoolSize && !p.removeOldestLocked() {
		p.metrics.exhausted++
		p.mu.Unlock()
		return nil, fmt.Errorf("connection pool exhausted: all %d slots are active or dialing", p.maxPoolSize)
	}
	p.sequence++
	id := fmt.Sprint(p.sequence)
	dialCtx, cancel := context.WithCancel(ctx)
	p.dialing[id] = cancel
	p.metrics.dials++
	p.metrics.recordPeak(p.active + len(p.dialing))
	p.mu.Unlock()
	defer cancel()

	sshConfig := global.SSHConfig(server)
	sshConfig.Timeout = p.timeout
	dialStart := time.Now()
	client, err := util.NewSSHClientWithContext(dialCtx, sshConfig)
	dialElapsed := time.Since(dialStart)

	p.mu.Lock()
	delete(p.dialing, id)
	p.metrics.dialDuration += dialElapsed
	if p.closed {
		err = fmt.Errorf("connection pool closed")
	} else if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		p.metrics.dialFailures++
		p.mu.Unlock()
		if client != nil {
			_ = client.Close()
		}
		return nil, err
	}
	now := time.Now()
	p.connections[id] = &PooledConnection{
		identity: key, client: client, lastUsed: now, createdAt: now, useCount: 1, active: 1,
	}
	p.active++
	p.metrics.recordPeak(p.active + len(p.dialing))
	p.mu.Unlock()
	return client, nil
}

func connectionIdentity(server config.Server, global config.GlobalConfig) string {
	// serverKey can be an asset ID. The same asset may be reached at a
	// different address, port or login during the lifetime of this pool.
	credentials, _ := json.Marshal(struct {
		Host, User                                string
		Port                                      int
		CustomDial, DefaultAgent                  bool
		Password, KeyPath, Passphrase, KnownHosts string
		Agent                                     *bool
		Strict                                    *bool
		Jumps                                     *[]config.SSHJump
	}{
		Host: server.IP, User: server.User, Port: server.Port,
		CustomDial: server.SSHDialContext != nil, DefaultAgent: global.UseSSHAgent,
		Password: server.Password, KeyPath: server.KeyPath, Passphrase: server.KeyPassphrase,
		KnownHosts: global.KnownHostsPath, Agent: server.UseSSHAgent,
		Strict: global.StrictHostKeyCheck, Jumps: server.ProxyJump,
	})
	return fmt.Sprintf("%s/%x", serverKey(server), sha256.Sum256(credentials))
}

// Multiple leases may target the same identity, but only idle clients are reusable.
func (p *SSHConnectionPool) takeIdleLocked(key string) *util.SSHClient {
	for id, conn := range p.connections {
		if conn.client == nil || !conn.client.IsAlive() {
			if conn.active > 0 {
				p.active--
			}
			delete(p.connections, id)
			if conn.client != nil {
				conn.client.Close()
			}
			continue
		}
		if conn.active != 0 || conn.identity != key {
			continue
		}
		conn.active = 1
		conn.lastUsed = time.Now()
		conn.useCount++
		p.active++
		p.metrics.reuses++
		p.metrics.recordPeak(p.active + len(p.dialing))
		return conn.client
	}
	return nil
}

func (p *SSHConnectionPool) Release(client *util.SSHClient) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, conn := range p.connections {
		if conn.client == client && conn.active > 0 {
			conn.active--
			if conn.active == 0 && p.active > 0 {
				p.active--
			}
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
	for _, cancel := range p.dialing {
		cancel()
	}
	for key, conn := range p.connections {
		if conn.client != nil {
			conn.client.Close()
		}
		delete(p.connections, key)
	}
	p.active = 0
}

// GetStats returns pool statistics
func (p *SSHConnectionPool) GetStats() map[string]interface{} {
	p.mu.RLock()
	defer p.mu.RUnlock()

	stats := map[string]interface{}{
		"total_connections":   len(p.connections),
		"dialing_connections": len(p.dialing),
		"max_pool_size":       p.maxPoolSize,
		"max_idle_time":       p.maxIdleTime.String(),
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
