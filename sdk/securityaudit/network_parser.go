package securityaudit

import (
	"strconv"
	"strings"
)

type protectionState int

const (
	protectionUnknown protectionState = iota
	protectionActive
	protectionInactive
)

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isSocketHeaderLine(line string) bool {
	lower := strings.ToLower(strings.TrimSpace(line))
	if strings.HasPrefix(lower, "active internet connections") || strings.HasPrefix(lower, "active unix domain sockets") {
		return true
	}
	if strings.Contains(lower, "local address") &&
		(strings.Contains(lower, "peer address") || strings.Contains(lower, "foreign address")) {
		return true
	}
	fields := strings.Fields(lower)
	if len(fields) > 0 {
		switch fields[0] {
		case "netid", "proto", "state":
			if strings.Contains(lower, "recv-q") || strings.Contains(lower, "address") {
				return true
			}
		}
	}
	return false
}

func normalizeListenProto(token string) string {
	p := strings.ToLower(strings.TrimSpace(token))
	switch {
	case strings.HasPrefix(p, "tcp"):
		return "tcp"
	case strings.HasPrefix(p, "udp"):
		return "udp"
	default:
		return ""
	}
}

func isSocketState(token string) bool {
	switch strings.ToUpper(strings.TrimSpace(token)) {
	case "LISTEN", "UNCONN", "ESTAB", "SYN-SENT", "SYN-RECV",
		"FIN-WAIT-1", "FIN-WAIT-2", "TIME-WAIT", "CLOSE", "CLOSE-WAIT",
		"LAST-ACK", "CLOSING":
		return true
	default:
		return false
	}
}

// parseListenerFields 分别识别 ss 与 netstat 的监听行格式：
// ss: Netid State Recv-Q Send-Q Local_Address:Port Peer_Address:Port Process
// netstat: Proto Recv-Q Send-Q Local_Address:Port Foreign_Address:Port State [pid/program]
func parseListenerFields(fields []string, line string) (localAddr, proc string, ok bool) {
	if len(fields) < 5 || normalizeListenProto(fields[0]) == "" {
		return "", "", false
	}
	// netstat 的第 2、3 列是数值型 Recv-Q/Send-Q，第 4 列为本地监听地址。
	if isDigits(fields[1]) && isDigits(fields[2]) {
		localAddr = fields[3]
		if !strings.Contains(localAddr, ":") {
			return "", "", false
		}
		return localAddr, netstatProcessName(fields), true
	}
	// ss 的第 2 列为状态，第 3、4 列为数值型队列，第 5 列为本地监听地址。
	if isSocketState(fields[1]) && isDigits(fields[2]) && isDigits(fields[3]) {
		localAddr = fields[4]
		if !strings.Contains(localAddr, ":") {
			return "", "", false
		}
		return localAddr, extractProcessName(line), true
	}
	return "", "", false
}

func netstatProcessName(fields []string) string {
	for _, field := range fields[5:] {
		if strings.TrimSpace(field) == "" {
			continue
		}
		pid, name, ok := strings.Cut(field, "/")
		if ok && isDigits(pid) && name != "" {
			return name
		}
	}
	return ""
}

func parseListenAddrPort(addr string) (port int, host string, ok bool) {
	addr = strings.TrimSpace(addr)
	idx := strings.LastIndex(addr, ":")
	if idx < 0 {
		return 0, "", false
	}
	host = strings.TrimSpace(addr[:idx])
	portStr := strings.TrimSpace(addr[idx+1:])
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return 0, "", false
	}
	// ss 可能输出接口 scope，例如 0.0.0.0%eth0:22 或 fe80::1%eth0:22。
	if pct := strings.Index(host, "%"); pct >= 0 {
		host = host[:pct]
	}
	host = strings.TrimPrefix(host, "[")
	host = strings.TrimSuffix(host, "]")
	host = strings.ToLower(strings.TrimSpace(host))
	return port, host, true
}

func classifyListenScope(host string) string {
	switch host {
	case "", "*", "0.0.0.0", "::", "0:0:0:0:0:0:0:0":
		return "all"
	case "::1", "localhost":
		return "loopback"
	}
	if strings.HasPrefix(host, "127.") || strings.HasPrefix(host, "::ffff:127.") {
		return "loopback"
	}
	return "specific"
}

func rcAllowsSuccess(v string) bool {
	v = strings.TrimSpace(v)
	if v == "" {
		return true
	}
	n, err := strconv.Atoi(v)
	return err == nil && n == 0
}

func isInactiveServiceState(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "inactive", "failed", "dead", "stopped":
		return true
	default:
		return false
	}
}
