package util

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
)

type SSHForwardRule struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Mode             string `json:"mode"`
	BindHost         string `json:"bindHost"`
	BindPort         int    `json:"bindPort"`
	TargetHost       string `json:"targetHost"`
	TargetPort       int    `json:"targetPort"`
	AutoStart        bool   `json:"autoStart"`
	CloseWithSession bool   `json:"closeWithSession"`
}

type SSHForwardStatus struct {
	SSHForwardRule
	Status    string     `json:"status"`
	LastError string     `json:"lastError,omitempty"`
	RxBytes   uint64     `json:"rxBytes"`
	TxBytes   uint64     `json:"txBytes"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
}

type SSHForwardTransport interface {
	DialContext(context.Context, string, string) (net.Conn, error)
	Listen(string, string) (net.Listener, error)
}

// SSHForwards belongs to a terminal tab. A tab can attach a new SSH transport on reconnect.
type SSHForwards struct {
	mu         sync.Mutex
	rules      []*sshForwardEntry
	session    *sshForwardSession
	closed     bool
	slots      chan struct{}
	saveRule   func(SSHForwardRule, bool) error
	deleteRule func(string) error
}

type sshForwardSession struct {
	ctx       context.Context
	cancel    context.CancelFunc
	transport SSHForwardTransport
}

type sshForwardEntry struct {
	SSHForwardRule
	resume    bool
	status    string
	lastError string
	startedAt *time.Time
	run       *sshForwardRun
}

type sshForwardRun struct {
	ctx      context.Context
	cancel   context.CancelFunc
	listener net.Listener // Protected by the manager mutex.
	rx, tx   atomic.Uint64
}

func NewSSHForwards() *SSHForwards {
	return &SSHForwards{slots: make(chan struct{}, 64)}
}

func NewSavedSSHForwards(rules []SSHForwardRule, save func(SSHForwardRule, bool) error, remove func(string) error) (*SSHForwards, error) {
	manager := NewSSHForwards()
	manager.saveRule, manager.deleteRule = save, remove
	for _, rule := range rules {
		if rule.ID == "" || manager.find(rule.ID) != nil {
			return nil, errors.New("invalid saved forwarding rule ID")
		}
		if err := normalizeForwardRule(&rule); err != nil {
			return nil, err
		}
		manager.rules = append(manager.rules, &sshForwardEntry{SSHForwardRule: rule, status: "stopped"})
	}
	return manager, nil
}

// Attach returns a detach callback for this specific transport.
func (m *SSHForwards) Attach(ctx context.Context, transport SSHForwardTransport) func() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.session != nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	session := &sshForwardSession{ctx: ctx, cancel: cancel, transport: transport}
	m.session = session
	for _, entry := range m.rules {
		if entry.run != nil {
			entry.status = "running"
		} else if entry.resume || entry.AutoStart {
			m.startLocked(entry)
		}
	}
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		cancel()
		if m.session != session {
			return
		}
		m.session = nil
		for _, entry := range m.rules {
			if entry.run == nil {
				continue
			}
			if entry.CloseWithSession || entry.Mode == "remote" || entry.run.listener == nil {
				closeForwardListener(m.stopLocked(entry), entry.Mode, false)
			} else {
				entry.status = "starting" // The local listener is reserved until SSH is restored.
			}
		}
	}
}

func (m *SSHForwards) Save(rule SSHForwardRule) error {
	if err := normalizeForwardRule(&rule); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return errors.New("terminal tab is closed")
	}
	if rule.ID != "" {
		entry := m.find(rule.ID)
		if entry == nil {
			return errors.New("forwarding rule not found")
		}
		if entry.run != nil {
			return errors.New("stop the forward before editing it")
		}
		if m.saveRule != nil {
			if err := m.saveRule(rule, false); err != nil {
				return err
			}
		}
		*entry = sshForwardEntry{SSHForwardRule: rule, status: "stopped"}
		if rule.AutoStart && m.connectedLocked() {
			m.startLocked(entry)
		}
		return nil
	}
	if len(m.rules) >= 32 {
		return errors.New("a terminal tab supports up to 32 forwarding rules")
	}
	rule.ID = rand.Text()
	if m.saveRule != nil {
		if err := m.saveRule(rule, true); err != nil {
			return err
		}
	}
	entry := &sshForwardEntry{SSHForwardRule: rule, status: "stopped"}
	m.rules = append(m.rules, entry)
	if rule.AutoStart && m.connectedLocked() {
		m.startLocked(entry)
	}
	return nil
}

func (m *SSHForwards) Snapshot() []SSHForwardStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make([]SSHForwardStatus, 0, len(m.rules))
	for _, entry := range m.rules {
		item := SSHForwardStatus{SSHForwardRule: entry.SSHForwardRule, Status: entry.status,
			LastError: entry.lastError, StartedAt: entry.startedAt}
		if entry.run != nil {
			item.RxBytes, item.TxBytes = entry.run.rx.Load(), entry.run.tx.Load()
		}
		result = append(result, item)
	}
	return result
}

func (m *SSHForwards) Action(id, action string) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errors.New("terminal tab is closed")
	}
	index := -1
	for i, entry := range m.rules {
		if entry.ID == id {
			index = i
			break
		}
	}
	if index < 0 {
		m.mu.Unlock()
		return errors.New("forwarding rule not found")
	}
	entry := m.rules[index]
	switch action {
	case "start":
		defer m.mu.Unlock()
		if !m.connectedLocked() {
			return errors.New("connect the SSH terminal before starting a forward")
		}
		if entry.run == nil {
			m.startLocked(entry)
		}
		return nil
	case "stop", "delete":
		if action == "delete" && m.deleteRule != nil {
			if err := m.deleteRule(id); err != nil {
				m.mu.Unlock()
				return err
			}
		}
		entry.resume = false
		mode := entry.Mode
		listener := m.stopLocked(entry)
		if action == "delete" {
			m.rules = append(m.rules[:index], m.rules[index+1:]...)
		}
		m.mu.Unlock()
		return closeForwardListener(listener, mode, true)
	default:
		m.mu.Unlock()
		return errors.New("unknown forwarding action")
	}
}

func (m *SSHForwards) StopAll() error { return m.stopAll(false) }
func (m *SSHForwards) Close()         { _ = m.stopAll(true) }

func (m *SSHForwards) stopAll(final bool) error {
	m.mu.Lock()
	m.closed = m.closed || final
	if final && m.session != nil {
		m.session.cancel()
	}
	var remote []net.Listener
	for _, entry := range m.rules {
		entry.resume = false
		if listener := m.stopLocked(entry); listener != nil {
			remote = append(remote, listener)
		}
	}
	m.mu.Unlock()
	results := make(chan error, len(remote))
	for _, listener := range remote {
		go func() { results <- closeForwardListener(listener, "remote", !final) }()
	}
	var failures []error
	for range remote {
		failures = append(failures, <-results)
	}
	return errors.Join(failures...)
}

func (m *SSHForwards) find(id string) *sshForwardEntry {
	for _, entry := range m.rules {
		if entry.ID == id {
			return entry
		}
	}
	return nil
}

func (m *SSHForwards) connectedLocked() bool {
	return m.session != nil && m.session.ctx.Err() == nil
}

func (m *SSHForwards) stopLocked(entry *sshForwardEntry) net.Listener {
	run := entry.run
	entry.run, entry.startedAt, entry.status, entry.lastError = nil, nil, "stopped", ""
	if run == nil {
		return nil
	}
	run.cancel()
	if run.listener != nil && entry.Mode != "remote" {
		_ = run.listener.Close()
		return nil
	}
	return run.listener
}

func closeForwardListener(listener net.Listener, mode string, wait bool) error {
	if listener == nil {
		return nil
	}
	if mode != "remote" {
		return listener.Close()
	}
	done := make(chan error, 1)
	go func() { done <- listener.Close() }()
	if !wait {
		return nil
	}
	select {
	case err := <-done:
		return err
	case <-time.After(3 * time.Second):
		return errors.New("SSH server did not confirm remote listener closure")
	}
}

func (m *SSHForwards) startLocked(entry *sshForwardEntry) {
	ctx, cancel := context.WithCancel(context.Background())
	run := &sshForwardRun{ctx: ctx, cancel: cancel}
	entry.run, entry.status, entry.lastError = run, "starting", ""
	session, rule := m.session, entry.SSHForwardRule
	go m.listen(entry, run, session, rule)
}

func (m *SSHForwards) listen(entry *sshForwardEntry, run *sshForwardRun, session *sshForwardSession, rule SSHForwardRule) {
	address := net.JoinHostPort(rule.BindHost, strconv.Itoa(rule.BindPort))
	var listener net.Listener
	var err error
	if rule.Mode == "remote" {
		listener, err = session.transport.Listen("tcp", address)
		if err != nil {
			err = fmt.Errorf("SSH server refused remote forwarding at %s (check AllowTcpForwarding and the remote port): %w", address, err)
		}
	} else {
		listener, err = (&net.ListenConfig{}).Listen(run.ctx, "tcp", address)
	}
	m.mu.Lock()
	if entry.run != run || session.ctx.Err() != nil {
		if entry.run == run && session.ctx.Err() != nil {
			entry.resume = true
			m.stopLocked(entry)
		}
		m.mu.Unlock()
		_ = closeForwardListener(listener, rule.Mode, false)
		return
	}
	if err != nil {
		entry.run, entry.status, entry.lastError = nil, "error", err.Error()
		run.cancel()
		m.mu.Unlock()
		return
	}
	run.listener = listener
	now := time.Now()
	entry.startedAt, entry.status, entry.resume = &now, "running", true
	m.mu.Unlock()
	for {
		conn, err := listener.Accept()
		if err != nil {
			m.mu.Lock()
			var closer net.Listener
			if entry.run == run && run.ctx.Err() == nil {
				closer = m.stopLocked(entry)
				if m.connectedLocked() {
					entry.status, entry.lastError = "error", err.Error()
				}
			}
			m.mu.Unlock()
			_ = closeForwardListener(closer, rule.Mode, false)
			return
		}
		m.mu.Lock()
		current := m.session
		m.mu.Unlock()
		if current == nil || current.ctx.Err() != nil {
			_ = conn.Close()
			continue
		}
		select {
		case m.slots <- struct{}{}:
			go func() {
				defer func() { <-m.slots }()
				forwardConnection(run, current, rule, conn)
			}()
		default:
			_ = conn.Close()
		}
	}
}

func forwardConnection(run *sshForwardRun, session *sshForwardSession, rule SSHForwardRule, input net.Conn) {
	defer input.Close()
	ctx, cancel := context.WithCancel(session.ctx)
	defer cancel()
	stopRun := context.AfterFunc(run.ctx, cancel)
	defer stopRun()
	stopInput := context.AfterFunc(ctx, func() { _ = input.Close() })
	defer stopInput()
	target := net.JoinHostPort(rule.TargetHost, strconv.Itoa(rule.TargetPort))
	if rule.Mode == "dynamic" {
		_ = input.SetDeadline(time.Now().Add(8 * time.Second))
		var err error
		if target, err = sshSOCKSTarget(input); err != nil {
			return
		}
	}
	dial := session.transport.DialContext
	if rule.Mode == "remote" {
		dial = (&net.Dialer{}).DialContext
	}
	dialCtx, finishDial := context.WithTimeout(ctx, 8*time.Second)
	output, err := dial(dialCtx, "tcp", target)
	finishDial()
	if rule.Mode == "dynamic" {
		if err != nil {
			_ = sshSOCKSReply(input, 4)
			return
		}
		if replyErr := sshSOCKSReply(input, 0); replyErr != nil {
			_ = output.Close()
			return
		}
		_ = input.SetDeadline(time.Time{})
	}
	if err != nil {
		return
	}
	defer output.Close()
	stopOutput := context.AfterFunc(ctx, func() { _ = output.Close() })
	defer stopOutput()
	up, down := &run.tx, &run.rx
	if rule.Mode == "remote" {
		up, down = down, up
	}
	done := make(chan struct{})
	go func() {
		copyForward(output, input, up, cancel)
		close(done)
	}()
	copyForward(input, output, down, cancel)
	<-done
}

type forwardWriter struct {
	io.Writer
	count *atomic.Uint64
}

func (w forwardWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	w.count.Add(uint64(n))
	return n, err
}

func copyForward(dst, src net.Conn, count *atomic.Uint64, cancel context.CancelFunc) {
	if _, err := io.Copy(forwardWriter{dst, count}, src); err != nil {
		cancel()
		return
	}
	if half, ok := dst.(interface{ CloseWrite() error }); ok {
		_ = half.CloseWrite()
	}
}

func normalizeForwardRule(rule *SSHForwardRule) error {
	rule.Name = strings.TrimSpace(rule.Name)
	if rule.Name == "" || len([]rune(rule.Name)) > 100 || strings.IndexFunc(rule.Name, unicode.IsControl) >= 0 {
		return errors.New("enter a forwarding name of up to 100 characters")
	}
	rule.BindHost = strings.TrimSpace(rule.BindHost)
	if rule.BindHost == "" {
		rule.BindHost = "127.0.0.1"
	}
	rule.BindHost = strings.TrimSuffix(strings.TrimPrefix(rule.BindHost, "["), "]")
	bind, err := netip.ParseAddr(rule.BindHost)
	if err != nil || bind.Zone() != "" || rule.BindPort < 1 || rule.BindPort > 65535 {
		return errors.New("enter a bind IP address and port from 1 to 65535")
	}
	if rule.Mode == "dynamic" {
		if !bind.IsLoopback() {
			return errors.New("unauthenticated SOCKS5 requires a loopback bind address")
		}
		rule.TargetHost, rule.TargetPort = "", 0
		return nil
	}
	if rule.Mode != "local" && rule.Mode != "remote" {
		return errors.New("unsupported forwarding mode")
	}
	if rule.Mode == "remote" {
		rule.CloseWithSession = true
	}
	rule.TargetHost = strings.TrimSpace(rule.TargetHost)
	rule.TargetHost = strings.TrimSuffix(strings.TrimPrefix(rule.TargetHost, "["), "]")
	addr, addressErr := netip.ParseAddr(rule.TargetHost)
	if rule.TargetHost == "" || len(rule.TargetHost) > 253 || rule.TargetPort < 1 || rule.TargetPort > 65535 ||
		strings.ContainsAny(rule.TargetHost, "/\\@?#[]") || addressErr != nil && strings.Contains(rule.TargetHost, ":") ||
		addr.Zone() != "" || strings.IndexFunc(rule.TargetHost, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 {
		return errors.New("enter a destination hostname or IP and port from 1 to 65535")
	}
	return nil
}
