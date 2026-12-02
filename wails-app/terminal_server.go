package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/ipadroid/fleetkite/sdk"
	"golang.org/x/crypto/ssh"
)

const terminalTicketTTL = 2 * time.Minute
const maxTerminalTickets = 16

type terminalSessionKind string

const (
	terminalSessionSSHHost  terminalSessionKind = "ssh_host"
	terminalSessionSSHAdhoc terminalSessionKind = "ssh_adhoc"
	terminalSessionLocal    terminalSessionKind = "local"
)

type terminalTicket struct {
	kind          terminalSessionKind
	hostID        int64
	expires       time.Time
	cancel        context.CancelFunc
	files         *terminalFileTransport
	language      string
	forwards      *util.SSHForwards
	done          chan struct{}
	restarting    bool
	forwardAgent  bool
	proxy         TerminalProxyState
	logger        *terminalSessionLogger
	adhocConfig   *util.SSHConfig
	adhocEndpoint string
	sshClient     *ssh.Client
	metrics       *terminalMetricsState
}

type terminalServer struct {
	ctx                context.Context
	cancel             context.CancelFunc
	addr               string
	http               *http.Server
	mu                 sync.Mutex
	tickets            map[string]*terminalTicket
	sockets            chan struct{}
	openHost           terminalHostDialer
	openLocalPTY       func(cols, rows int) (localPTY, error)
	loadResponses      func(int64) ([]sdk.AutoRespondRule, error)
	resolveSecret      func(int64, int64) (string, error)
	loadMacros         func(int64) ([]sdk.TerminalMacro, error)
	resolveMacroSecret func(int64) (string, error)
	resolveCommand     func(string) (string, error)
	zmodem             zmodemCallbacks
}

func newTerminalServer(files fs.FS, openHost terminalHostDialer, settings ...*sdk.FleetKite) (*terminalServer, error) {
	if _, err := fs.Stat(files, "terminal.html"); err != nil {
		return nil, fmt.Errorf("terminal assets unavailable: %w", err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	server := &terminalServer{
		ctx: ctx, cancel: cancel, addr: listener.Addr().String(),
		tickets: make(map[string]*terminalTicket), sockets: make(chan struct{}, 32), openHost: openHost,
	}
	if len(settings) > 0 {
		server.loadResponses = settings[0].ActiveTerminalResponses
		server.resolveSecret = settings[0].TerminalResponseSecret
		server.loadMacros = settings[0].ActiveTerminalMacros
		server.resolveMacroSecret = settings[0].TerminalMacroSecret
		server.resolveCommand = settings[0].TerminalQuickCommandText
	}
	static := http.FileServer(http.FS(files))
	server.http = &http.Server{
		ReadHeaderTimeout: 4 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 8192,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != server.addr {
				http.Error(w, "invalid host", http.StatusForbidden)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; connect-src ws://"+server.addr+"; base-uri 'none'; form-action 'none'")
			switch {
			case r.URL.Path == "/terminal/socket":
				server.serveSocket(w, r)
			case r.Method == http.MethodGet && (r.URL.Path == "/terminal.html" ||
				(strings.HasPrefix(r.URL.Path, "/assets/") && fs.ValidPath(strings.TrimPrefix(r.URL.Path, "/")))):
				static.ServeHTTP(w, r)
			default:
				http.NotFound(w, r)
			}
		}),
	}
	go func() { _ = server.http.Serve(listener) }()
	return server, nil
}

func (s *terminalServer) issueTicketLocked(ticket *terminalTicket, language string) (string, error) {
	now := time.Now()
	for token, existing := range s.tickets {
		if existing.forwards == nil && existing.cancel == nil && !now.Before(existing.expires) {
			clearAdhocSecrets(existing.adhocConfig)
			existing.adhocConfig = nil
			delete(s.tickets, token)
		}
	}
	if s.ctx.Err() != nil {
		return "", errors.New("terminal service is closed")
	}
	if len(s.tickets) >= maxTerminalTickets {
		return "", errors.New("too many terminal sessions; close a terminal and try again")
	}
	if language != "en" {
		language = "zh"
	}
	ticket.expires = now.Add(terminalTicketTTL)
	ticket.language = language
	token := rand.Text()
	s.tickets[token] = ticket
	return s.ticketURL(token, language, ticket.kind), nil
}

func (s *terminalServer) issue(hostID int64, language string, forwards *util.SSHForwards) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.issueTicketLocked(&terminalTicket{
		kind:     terminalSessionSSHHost,
		hostID:   hostID,
		forwards: forwards,
	}, language)
}

// issueAdhoc 为免入库的临时快速连接签发一次性终端票据，连接配置仅驻留内存并在撤销时清理。
func (s *terminalServer) issueAdhoc(cfg util.SSHConfig, endpoint, language string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfgCopy := cfg
	return s.issueTicketLocked(&terminalTicket{
		kind:          terminalSessionSSHAdhoc,
		hostID:        0,
		adhocConfig:   &cfgCopy,
		adhocEndpoint: endpoint,
	}, language)
}

// issueLocal 为本机交互式 Shell 签发独立的一次性终端票据。
func (s *terminalServer) issueLocal(language string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.issueTicketLocked(&terminalTicket{
		kind: terminalSessionLocal,
	}, language)
}

func (s *terminalServer) ticketURL(token, language string, kind terminalSessionKind) string {
	query := url.Values{}
	query.Set("lang", language)
	if kind == terminalSessionLocal {
		query.Set("mode", "local")
	}
	return (&url.URL{
		Scheme: "http", Host: s.addr, Path: "/terminal.html", RawQuery: query.Encode(), Fragment: token,
	}).String()
}

func (s *terminalServer) claim(token string) (*terminalTicket, context.Context, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ticket, exists := s.tickets[token]
	if !exists || ticket.cancel != nil || ticket.restarting || !time.Now().Before(ticket.expires) || s.ctx.Err() != nil {
		return nil, nil, false
	}
	ctx, cancel := context.WithTimeout(s.ctx, 2*time.Hour)
	ticket.cancel = cancel
	ticket.done = make(chan struct{})
	return ticket, ctx, true
}

func (s *terminalServer) release(token string, ticket *terminalTicket) {
	s.mu.Lock()
	defer s.mu.Unlock()
	close(ticket.done)
	if ticket.logger != nil {
		ticket.logger.close()
	}
	if s.tickets[token] == ticket {
		ticket.cancel()
		ticket.cancel = nil
		ticket.files = nil
		ticket.sshClient = nil
		ticket.proxy.AgentForwarded = false
		if ticket.kind == terminalSessionLocal {
			delete(s.tickets, token)
			return
		}
		ticket.expires = time.Now().Add(terminalTicketTTL)
	}
}

func clearAdhocSecrets(cfg *util.SSHConfig) {
	if cfg == nil {
		return
	}
	cfg.Password = ""
	cfg.KeyPassphrase = ""
}

func (s *terminalServer) revoke(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ticket := s.tickets[token]; ticket != nil {
		if ticket.logger != nil {
			ticket.logger.close()
		}
		if ticket.cancel != nil {
			ticket.cancel()
		}
		if ticket.forwards != nil {
			ticket.forwards.Close()
		}
		clearAdhocSecrets(ticket.adhocConfig)
		ticket.adhocConfig = nil
		ticket.sshClient = nil
	}
	delete(s.tickets, token)
}

func (s *terminalServer) close() {
	s.cancel()
	s.mu.Lock()
	for _, ticket := range s.tickets {
		if ticket.logger != nil {
			ticket.logger.close()
		}
		if ticket.forwards != nil {
			ticket.forwards.Close()
		}
		clearAdhocSecrets(ticket.adhocConfig)
		ticket.adhocConfig = nil
		ticket.sshClient = nil
	}
	s.mu.Unlock()
	_ = s.http.Close()
}
