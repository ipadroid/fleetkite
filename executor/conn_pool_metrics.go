package executor

import "time"

// PoolMetrics 是 SSH 连接池在某一时刻的值类型快照指标。
// 不包含主机地址、凭证等标签或敏感信息，连接池关闭后累积指标仍可读取。
type PoolMetrics struct {
	// Active 为当前已借出（使用中）的连接数。
	Active int
	// Idle 为当前空闲可复用的连接数。
	Idle int
	// Dialing 为当前正在拨号中的连接数。
	Dialing int
	// Capacity 为连接池最大容量。
	Capacity int
	// PeakInUse 为 active + dialing 的历史高水位。
	PeakInUse int
	// Reuses 为成功复用空闲连接的累计次数。
	Reuses uint64
	// Dials 为实际开始拨号的累计次数。
	Dials uint64
	// DialFailures 为拨号失败的累计次数（包含取消与关闭池中断）。
	DialFailures uint64
	// Exhausted 为因容量耗尽拒绝获取连接的累计次数。
	Exhausted uint64
	// DialDuration 为所有拨号耗时的累计值（包含失败与取消）。
	DialDuration time.Duration
}

// poolMetrics 保存连接池的内部累积指标，由 SSHConnectionPool.mu 统一保护，
// 避免热路径引入额外锁或 map 遍历，并保证快照各字段一致。
type poolMetrics struct {
	peakInUse    int
	reuses       uint64
	dials        uint64
	dialFailures uint64
	exhausted    uint64
	dialDuration time.Duration
}

func (m *poolMetrics) recordPeak(inUse int) {
	if inUse > m.peakInUse {
		m.peakInUse = inUse
	}
}

func (m *poolMetrics) snapshot(active, idle, dialing, capacity int) PoolMetrics {
	if idle < 0 {
		idle = 0
	}
	return PoolMetrics{
		Active:       active,
		Idle:         idle,
		Dialing:      dialing,
		Capacity:     capacity,
		PeakInUse:    m.peakInUse,
		Reuses:       m.reuses,
		Dials:        m.dials,
		DialFailures: m.dialFailures,
		Exhausted:    m.exhausted,
		DialDuration: m.dialDuration,
	}
}

// Metrics 返回连接池当前的指标快照；对 nil 接收者安全并返回零值。
func (p *SSHConnectionPool) Metrics() PoolMetrics {
	if p == nil {
		return PoolMetrics{}
	}
	p.mu.RLock()
	defer p.mu.RUnlock()

	return p.metrics.snapshot(
		p.active,
		len(p.connections)-p.active,
		len(p.dialing),
		p.maxPoolSize,
	)
}
