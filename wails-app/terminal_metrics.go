package main

import (
	"bytes"
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// TerminalHostMetrics 描述单次轻量远端主机资源采样结果。
type TerminalHostMetrics struct {
	Supported      bool    `json:"supported"`
	CPUPercent     float64 `json:"cpu_percent"`
	MemUsedBytes   uint64  `json:"mem_used_bytes"`
	MemTotalBytes  uint64  `json:"mem_total_bytes"`
	MemPercent     float64 `json:"mem_percent"`
	Load1          string  `json:"load1"`
	Load5          string  `json:"load5"`
	Load15         string  `json:"load15"`
	DiskUsedBytes  uint64  `json:"disk_used_bytes"`
	DiskTotalBytes uint64  `json:"disk_total_bytes"`
	DiskPercent    float64 `json:"disk_percent"`
	NetRxBps       uint64  `json:"net_rx_bps"`
	NetTxBps       uint64  `json:"net_tx_bps"`
	UptimeSec      uint64  `json:"uptime_sec"`
	SampledAt      string  `json:"sampled_at"`
	Reason         string  `json:"reason,omitempty"`
}

type terminalMetricsSnapshot struct {
	at       time.Time
	cpuTotal uint64
	cpuIdle  uint64
	netRx    uint64
	netTx    uint64
}

type terminalMetricsState struct {
	mu       sync.Mutex
	inFlight bool
	prev     *terminalMetricsSnapshot
}

const linuxMetricsProbeScript = `if [ "$(uname -s 2>/dev/null)" != "Linux" ]; then echo "__UNSUPPORTED__"; exit 0; fi
echo "__STAT__"; head -n 1 /proc/stat 2>/dev/null
echo "__MEM__"; grep -E '^(MemTotal|MemAvailable|MemFree|Buffers|Cached):' /proc/meminfo 2>/dev/null
echo "__LOAD__"; cat /proc/loadavg 2>/dev/null
echo "__DISK__"; df -Pk / 2>/dev/null | tail -n 1
echo "__NET__"; cat /proc/net/dev 2>/dev/null
echo "__UPTIME__"; cat /proc/uptime 2>/dev/null`

// SampleTerminalHostMetrics 在独立短生命周期 SSH 会话上采样 Linux 主机基础资源，不向主 PTY 注入命令。
func (a *App) SampleTerminalHostMetrics(token string) (TerminalHostMetrics, error) {
	server, err := a.terminalService()
	if err != nil {
		return TerminalHostMetrics{}, err
	}
	server.mu.Lock()
	ticket := server.tickets[token]
	if ticket == nil || ticket.kind == terminalSessionLocal || ticket.sshClient == nil || ticket.files == nil || ticket.files.ctx.Err() != nil {
		server.mu.Unlock()
		return TerminalHostMetrics{}, errors.New("SSH session is not connected")
	}
	if ticket.metrics == nil {
		ticket.metrics = &terminalMetricsState{}
	}
	client := ticket.sshClient
	parentCtx := ticket.files.ctx
	state := ticket.metrics
	server.mu.Unlock()

	state.mu.Lock()
	if state.inFlight {
		state.mu.Unlock()
		return TerminalHostMetrics{}, errors.New("metrics sample already in progress")
	}
	state.inFlight = true
	prev := state.prev
	state.mu.Unlock()
	defer func() {
		state.mu.Lock()
		state.inFlight = false
		state.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(parentCtx, 3*time.Second)
	defer cancel()

	raw, err := runMetricsProbe(ctx, client)
	if err != nil {
		return TerminalHostMetrics{}, err
	}
	now := time.Now()
	metrics, nextSnap := parseLinuxMetricsOutput(raw, prev, now)
	if metrics.Supported && nextSnap != nil {
		state.mu.Lock()
		state.prev = nextSnap
		state.mu.Unlock()
	}
	return metrics, nil
}

func runMetricsProbe(ctx context.Context, client *ssh.Client) (string, error) {
	session, err := client.NewSession()
	if err != nil {
		return "", err
	}
	stop := context.AfterFunc(ctx, func() { _ = session.Close() })
	defer func() {
		stop()
		_ = session.Close()
	}()
	var stdout bytes.Buffer
	session.Stdout = &stdout
	if err := session.Run(linuxMetricsProbeScript); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		// 即使部分命令返回非零状态，只要拿到了标记输出仍可尝试解析。
		if stdout.Len() == 0 {
			return "", err
		}
	}
	return stdout.String(), nil
}

func round1(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < 0 {
		v = 0
	}
	if v > 100 {
		v = 100
	}
	return math.Round(v*10) / 10
}

func parseLinuxMetricsOutput(raw string, prev *terminalMetricsSnapshot, now time.Time) (TerminalHostMetrics, *terminalMetricsSnapshot) {
	result := TerminalHostMetrics{
		SampledAt: now.UTC().Format(time.RFC3339),
	}
	if strings.Contains(raw, "__UNSUPPORTED__") {
		result.Supported = false
		result.Reason = "unsupported_os"
		return result, nil
	}

	sections := map[string][]string{}
	current := ""
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		switch trimmed {
		case "__STAT__", "__MEM__", "__LOAD__", "__DISK__", "__NET__", "__UPTIME__":
			current = trimmed
			continue
		}
		if current != "" && trimmed != "" {
			sections[current] = append(sections[current], trimmed)
		}
	}

	if len(sections["__STAT__"]) == 0 && len(sections["__MEM__"]) == 0 {
		result.Supported = false
		result.Reason = "missing_procfs"
		return result, nil
	}
	result.Supported = true

	snap := &terminalMetricsSnapshot{at: now}

	// 1. CPU (/proc/stat)
	if lines := sections["__STAT__"]; len(lines) > 0 {
		fields := strings.Fields(lines[0])
		if len(fields) >= 5 && fields[0] == "cpu" {
			var total uint64
			vals := make([]uint64, 0, len(fields)-1)
			for _, f := range fields[1:] {
				n, err := strconv.ParseUint(f, 10, 64)
				if err != nil {
					n = 0
				}
				vals = append(vals, n)
				total += n
			}
			idle := vals[3]
			if len(vals) > 4 {
				idle += vals[4] // iowait
			}
			snap.cpuTotal = total
			snap.cpuIdle = idle
			if prev != nil && total > prev.cpuTotal {
				dTotal := total - prev.cpuTotal
				var dIdle uint64
				if idle >= prev.cpuIdle {
					dIdle = idle - prev.cpuIdle
				}
				if dTotal > 0 {
					result.CPUPercent = round1(float64(dTotal-minUint64(dTotal, dIdle)) / float64(dTotal) * 100)
				}
			} else if total > 0 {
				result.CPUPercent = round1(float64(total-minUint64(total, idle)) / float64(total) * 100)
			}
		}
	}

	// 2. 内存 (/proc/meminfo，单位 KiB)
	mem := map[string]uint64{}
	for _, line := range sections["__MEM__"] {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		fields := strings.Fields(parts[1])
		if len(fields) == 0 {
			continue
		}
		if kb, err := strconv.ParseUint(fields[0], 10, 64); err == nil {
			mem[strings.TrimSpace(parts[0])] = kb * 1024
		}
	}
	if total := mem["MemTotal"]; total > 0 {
		result.MemTotalBytes = total
		avail, ok := mem["MemAvailable"]
		if !ok {
			avail = mem["MemFree"] + mem["Buffers"] + mem["Cached"]
		}
		if avail > total {
			avail = total
		}
		result.MemUsedBytes = total - avail
		result.MemPercent = round1(float64(result.MemUsedBytes) / float64(total) * 100)
	}

	// 3. 系统负载 (/proc/loadavg)
	if lines := sections["__LOAD__"]; len(lines) > 0 {
		fields := strings.Fields(lines[0])
		if len(fields) >= 3 {
			result.Load1, result.Load5, result.Load15 = fields[0], fields[1], fields[2]
		}
	}

	// 4. 根分区磁盘 (df -Pk /)
	if lines := sections["__DISK__"]; len(lines) > 0 {
		fields := strings.Fields(lines[len(lines)-1])
		// Filesystem 1024-blocks Used Available Capacity Mounted-on
		if len(fields) >= 5 {
			totalKB, err1 := strconv.ParseUint(fields[1], 10, 64)
			usedKB, err2 := strconv.ParseUint(fields[2], 10, 64)
			if err1 == nil && err2 == nil && totalKB > 0 {
				result.DiskTotalBytes = totalKB * 1024
				result.DiskUsedBytes = usedKB * 1024
				result.DiskPercent = round1(float64(usedKB) / float64(totalKB) * 100)
			}
		}
	}

	// 5. 网卡累计字节 (/proc/net/dev，跳过 lo)
	var rxTotal, txTotal uint64
	for _, line := range sections["__NET__"] {
		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			continue
		}
		iface := strings.TrimSpace(line[:colon])
		if iface == "" || iface == "lo" {
			continue
		}
		fields := strings.Fields(line[colon+1:])
		if len(fields) >= 9 {
			if rx, err := strconv.ParseUint(fields[0], 10, 64); err == nil {
				rxTotal += rx
			}
			if tx, err := strconv.ParseUint(fields[8], 10, 64); err == nil {
				txTotal += tx
			}
		}
	}
	snap.netRx = rxTotal
	snap.netTx = txTotal
	if prev != nil {
		elapsed := now.Sub(prev.at).Seconds()
		if elapsed > 0.2 {
			if rxTotal >= prev.netRx {
				result.NetRxBps = uint64(float64(rxTotal-prev.netRx) / elapsed)
			}
			if txTotal >= prev.netTx {
				result.NetTxBps = uint64(float64(txTotal-prev.netTx) / elapsed)
			}
		}
	}

	// 6. 运行时长 (/proc/uptime)
	if lines := sections["__UPTIME__"]; len(lines) > 0 {
		fields := strings.Fields(lines[0])
		if len(fields) >= 1 {
			if sec, err := strconv.ParseFloat(fields[0], 64); err == nil && sec > 0 {
				result.UptimeSec = uint64(sec)
			}
		}
	}

	return result, snap
}

func minUint64(a, b uint64) uint64 {
	if a < b {
		return a
	}
	return b
}
