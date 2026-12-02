package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strconv"

	"github.com/ipadroid/fleetkite/sdk"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/ipadroid/fleetkite/pkg/util"
)

type terminalHostDialer func(context.Context, int64) (*util.SSHClient, string, error)

type terminalControl struct {
	Type         string `json:"type"`
	Token        string `json:"token,omitempty"`
	Cols         int    `json:"cols,omitempty"`
	Rows         int    `json:"rows,omitempty"`
	Text         string `json:"text,omitempty"`
	Stage        string `json:"stage,omitempty"`
	Enabled      bool   `json:"enabled,omitempty"`
	KeepAliveSec *int   `json:"keepAliveSec,omitempty"`
}

type terminalIncomingMessage struct {
	kind int
	data []byte
}

type terminalSocket struct {
	conn      *websocket.Conn
	mu        sync.Mutex
	responses *terminalResponses
	macros    *terminalMacroRunner
	logger    *terminalSessionLogger
}

func (s *terminalSocket) send(kind int, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.conn.SetWriteDeadline(time.Now().Add(8 * time.Second)); err != nil {
		return err
	}
	return s.conn.WriteMessage(kind, data)
}

func (s *terminalSocket) Write(data []byte) (int, error) {
	if err := s.send(websocket.BinaryMessage, data); err != nil {
		return 0, err
	}
	if s.logger != nil {
		s.logger.write(data)
	}
	if s.macros != nil {
		s.macros.receive(data)
	}
	if s.responses != nil && (s.macros == nil || !s.macros.isActive()) {
		s.responses.receive(data)
	}
	return len(data), nil
}

func (s *terminalSocket) control(kind, text string) {
	data, _ := json.Marshal(terminalControl{Type: kind, Text: text})
	_ = s.send(websocket.TextMessage, data)
}

func (s *terminalSocket) failure(stage string, err error) {
	data, _ := json.Marshal(terminalControl{Type: "error", Text: err.Error(), Stage: stage})
	_ = s.send(websocket.TextMessage, data)
}

func (s *terminalServer) serveSocket(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || r.Header.Get("Origin") != "http://"+s.addr {
		http.Error(w, "invalid origin", http.StatusForbidden)
		return
	}
	select {
	case s.sockets <- struct{}{}:
		defer func() { <-s.sockets }()
	default:
		http.Error(w, "too many terminal connections", http.StatusServiceUnavailable)
		return
	}
	upgrader := websocket.Upgrader{HandshakeTimeout: 4 * time.Second}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetReadLimit(32 * 1024)
	_ = conn.SetReadDeadline(time.Now().Add(4 * time.Second))
	socket := &terminalSocket{conn: conn}
	var hello terminalControl
	if err := conn.ReadJSON(&hello); err != nil || hello.Type != "open" {
		return
	}
	ticket, parent, ok := s.claim(hello.Token)
	if !ok {
		socket.control("expired", "")
		return
	}
	defer s.release(hello.Token, ticket)
	s.mu.Lock()
	if ticket.logger == nil {
		ticket.logger = newTerminalSessionLogger()
	}
	socket.logger = ticket.logger
	s.mu.Unlock()

	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	stopSocket := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopSocket()

	incoming := make(chan terminalIncomingMessage, 16)
	const readWindow = 45 * time.Second
	_ = conn.SetReadDeadline(time.Now().Add(readWindow))
	conn.SetPongHandler(func(string) error { return conn.SetReadDeadline(time.Now().Add(readWindow)) })

	go func() {
		defer cancel()
		for {
			kind, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			_ = conn.SetReadDeadline(time.Now().Add(readWindow))
			select {
			case incoming <- terminalIncomingMessage{kind, data}:
			case <-ctx.Done():
				return
			default:
				return // Bound input while terminal is connecting or blocked.
			}
		}
	}()
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(4*time.Second)) != nil {
					cancel()
					return
				}
			}
		}
	}()

	if ticket.kind == terminalSessionLocal {
		s.serveLocalSession(ctx, cancel, socket, hello, incoming)
		return
	}

	socket.responses = newTerminalResponses()
	socket.macros = newTerminalMacroRunner()
	defer socket.responses.close()
	defer socket.macros.close()

	client, endpoint, err := retryTerminalDial(ctx, func(dialCtx context.Context) (*util.SSHClient, string, error) {
		if ticket.kind == terminalSessionSSHAdhoc {
			s.mu.Lock()
			if ticket.adhocConfig == nil {
				s.mu.Unlock()
				return nil, "", context.Canceled
			}
			config := *ticket.adhocConfig
			s.mu.Unlock()
			return dialAdhocSSH(dialCtx, config, ticket.adhocEndpoint)
		}
		return s.openHost(dialCtx, ticket.hostID)
	}, []time.Duration{350 * time.Millisecond, time.Second})
	if err != nil {
		socket.failure(util.SSHErrorStage(err), err)
		return
	}
	defer client.Close()
	stopSSH := context.AfterFunc(ctx, func() { _ = client.Close() })
	defer stopSSH()
	setupTimer := time.AfterFunc(10*time.Second, func() { _ = client.Close() })
	defer setupTimer.Stop()
	session, err := client.NewSession()
	if err != nil {
		socket.failure("session", err)
		return
	}
	stdin, err := session.StdinPipe()
	if err != nil {
		socket.failure("session", err)
		return
	}
	zmodem := newTerminalZmodemInterceptor(ctx, hello.Token, stdin, socket, func(ev zmodemStatusEvent) {
		socket.control("zmodem", marshalZmodemEvent(ev))
	}, s.zmodem)
	session.Stdout, session.Stderr = zmodem, socket
	cols, rows := 80, 24
	if validTerminalSize(hello.Cols, hello.Rows) {
		cols, rows = hello.Cols, hello.Rows
	}
	if err := session.RequestPty("xterm-256color", rows, cols, nil); err != nil {
		socket.failure("session", err)
		return
	}
	proxy := TerminalProxyState{Route: client.Route(), AgentRequested: ticket.forwardAgent}
	if ticket.forwardAgent {
		if err := util.ForwardSSHAgent(ctx, client.GetClient(), session); err != nil {
			proxy.AgentError = err.Error()
		} else {
			proxy.AgentForwarded = true
		}
	}

	if err := startTerminalShell(client, session); err != nil {
		socket.failure("session", err)
		return
	}
	setupTimer.Stop()
	s.mu.Lock()
	if s.tickets[hello.Token] == ticket && ctx.Err() == nil {
		ticket.sshClient = client.GetClient()
		ticket.proxy = proxy
	}
	s.mu.Unlock()
	s.attachFileTransport(hello.Token, ticket, ctx, client.GetClient())
	if ticket.forwards != nil {
		defer ticket.forwards.Attach(ctx, client.GetClient())()
	}
	started := time.Now()
	log.Printf("SSH terminal started host_id=%d", ticket.hostID)
	defer func() {
		log.Printf("SSH terminal ended host_id=%d duration=%s", ticket.hostID, time.Since(started).Round(time.Second))
	}()
	socket.control("ready", endpoint)

	if hello.Enabled && s.loadMacros != nil {
		if macros, err := s.loadMacros(ticket.hostID); err == nil {
			for _, macro := range macros {
				if !macro.RunOnConnect {
					continue
				}
				// 全局作用域含凭据的宏禁止连接后静默自动发送密码，仅主机或分组明确绑定的登录宏自动执行。
				if macro.ScopeType == "global" && macroHasSecret(macro) {
					socket.control("macro-state", marshalMacroState(terminalMacroStateEvent{
						Name:  macro.Name,
						Phase: "error",
						Step:  1,
						Total: len(macro.Steps),
						Error: "global credential login macros require manual trigger",
					}))
					break
				}
				if err := socket.macros.start(macro); err != nil {
					socket.control("macro-state", marshalMacroState(terminalMacroStateEvent{
						Name:  macro.Name,
						Phase: "error",
						Step:  1,
						Total: len(macro.Steps),
						Error: err.Error(),
					}))
				}
				break
			}
		}
	}

	keepAliveInterval := func(v *int) time.Duration {
		if v == nil {
			return 15 * time.Second
		}
		if *v <= 0 {
			return 0
		}
		sec := *v
		if sec < 5 {
			sec = 5
		} else if sec > 300 {
			sec = 300
		}
		return time.Duration(sec) * time.Second
	}
	keepAliveCh := make(chan time.Duration, 4)
	if hello.Enabled || hello.KeepAliveSec != nil {
		initialInterval := keepAliveInterval(hello.KeepAliveSec)
		go func() {
			interval := initialInterval
			var ticker *time.Ticker
			var tick <-chan time.Time
			resetTicker := func(d time.Duration) {
				if ticker != nil {
					ticker.Stop()
					ticker = nil
					tick = nil
				}
				interval = d
				if d > 0 {
					ticker = time.NewTicker(d)
					tick = ticker.C
				}
			}
			resetTicker(interval)
			defer func() {
				if ticker != nil {
					ticker.Stop()
				}
			}()

			sendKeepAlive := func() error {
				errCh := make(chan error, 1)
				start := time.Now()
				go func() {
					_, _, err := client.GetClient().SendRequest("keepalive@openssh.com", true, nil)
					errCh <- err
				}()
				timer := time.NewTimer(6 * time.Second)
				defer timer.Stop()
				select {
				case err := <-errCh:
					if err == nil {
						socket.control("rtt", strconv.FormatInt(time.Since(start).Milliseconds(), 10))
					}
					return err
				case <-timer.C:
					return errors.New("SSH keepalive timed out")
				case <-ctx.Done():
					return ctx.Err()
				}
			}

			failures := 0
			if interval > 0 && hello.Enabled {
				if err := sendKeepAlive(); err != nil && ctx.Err() == nil {
					failures++
				}
			}
			for {
				select {
				case <-ctx.Done():
					return
				case next := <-keepAliveCh:
					failures = 0
					resetTicker(next)
				case <-tick:
					if err := sendKeepAlive(); err != nil {
						if ctx.Err() != nil {
							return
						}
						failures++
						if failures >= 3 {
							socket.failure("keepalive", err)
							cancel()
							return
						}
					} else {
						failures = 0
					}
				}
			}
		}()
	}

	done := make(chan error, 1)
	go func() { done <- session.Wait() }()
	go func() {
		var rules []sdk.AutoRespondRule
		for {
			select {
			case <-ctx.Done():
				return
			case match := <-socket.responses.pending:
				if !socket.responses.current(match) {
					continue
				}
				if match.action == "send_secret" {
					// A remote process controls its output. Ask the local user before releasing a credential.
					socket.control("response-secret", match.id)
					continue
				}
				if match.action == "send_text" {
					if match.enter {
						match.reply += "\r"
					}
					if _, err := stdin.Write([]byte(match.reply)); err != nil {
						cancel()
						return
					}
				} else if match.action == "run_command" {
					if s.resolveCommand == nil {
						socket.control("response-error", "quick command resolver unavailable")
						continue
					}
					cmdText, err := s.resolveCommand(match.commandID)
					if err != nil {
						socket.control("response-error", err.Error())
						continue
					}
					if match.enter {
						cmdText += "\r"
					}
					if _, err := stdin.Write([]byte(cmdText)); err != nil {
						cancel()
						return
					}
				}
				socket.control("response", match.name)

			case event := <-socket.macros.states:
				socket.control("macro-state", marshalMacroState(event))

			case act := <-socket.macros.actions:
				if !socket.macros.current(act) {
					continue
				}
				payload := act.sendText
				switch act.actionType {
				case "send_secret":
					if s.resolveMacroSecret == nil {
						socket.macros.stop("error", "credential resolver unavailable")
						continue
					}
					secret, err := s.resolveMacroSecret(act.secretRef)
					if err != nil {
						socket.macros.stop("error", err.Error())
						continue
					}
					payload = secret
				case "run_command":
					if s.resolveCommand == nil {
						socket.macros.stop("error", "quick command resolver unavailable")
						continue
					}
					cmdText, err := s.resolveCommand(act.commandID)
					if err != nil {
						socket.macros.stop("error", err.Error())
						continue
					}
					payload = cmdText
				}
				if act.appendEnter {
					payload += "\r"
				}
				if _, err := stdin.Write([]byte(payload)); err != nil {
					cancel()
					return
				}
				socket.macros.advance(act)

			case message := <-incoming:
				if message.kind == websocket.BinaryMessage {
					if zmodem.isActive() {
						// ZMODEM 传输期间按下 Ctrl+C (0x03) 或 ESC 立即中止传输并向远端发送 CAN 恢复序列。
						for _, b := range message.data {
							if b == 0x03 {
								zmodem.cancelIfActive()
								break
							}
						}
						continue
					}
					socket.responses.noteUserInput(message.data)
					socket.macros.noteUserInput(message.data)
					if _, err := stdin.Write(message.data); err != nil {
						cancel()
						return
					}
					continue
				}
				var control terminalControl
				if json.Unmarshal(message.data, &control) != nil {
					continue
				}
				switch control.Type {
				case "macro-run":
					if s.loadMacros == nil {
						continue
					}
					macros, err := s.loadMacros(ticket.hostID)
					if err != nil {
						socket.control("macro-state", marshalMacroState(terminalMacroStateEvent{Phase: "error", Error: err.Error()}))
						continue
					}
					found := false
					for _, macro := range macros {
						if macro.ID == control.Text {
							found = true
							if err := socket.macros.start(macro); err != nil {
								socket.control("macro-state", marshalMacroState(terminalMacroStateEvent{
									Name: macro.Name, Phase: "error", Step: 1, Total: len(macro.Steps), Error: err.Error(),
								}))
							}
							break
						}
					}
					if !found {
						socket.control("macro-state", marshalMacroState(terminalMacroStateEvent{Phase: "error", Error: "macro not found or out of scope"}))
					}
				case "macro-stop":
					socket.macros.stop("stopped", "")
				case "keepalive":
					d := keepAliveInterval(control.KeepAliveSec)
					select {
					case keepAliveCh <- d:
					default:
					}
				case "resize":
					if validTerminalSize(control.Cols, control.Rows) {
						_ = session.WindowChange(control.Rows, control.Cols)
					}
				case "responses":
					rules = nil
					if control.Enabled && s.loadResponses != nil {
						var err error
						rules, err = s.loadResponses(ticket.hostID)
						if err != nil {
							socket.control("response-error", err.Error())
						}
					}
					socket.responses.configure(rules)
				case "response-approve":
					for _, rule := range rules {
						if rule.ID != control.Text || rule.ActionType != "send_secret" || !socket.responses.approve(rule.ID) {
							continue
						}
						secret, err := s.resolveSecret(ticket.hostID, rule.SecretRef)
						if err != nil {
							socket.control("response-error", err.Error())
							break
						}
						if rule.AppendEnter {
							secret += "\r"
						}
						if _, err := stdin.Write([]byte(secret)); err != nil {
							cancel()
							return
						}
						socket.control("response", rule.Name)
						break
					}
				}

			}
		}
	}()

	select {
	case <-ctx.Done():
	case err := <-done:
		message := ""
		if err != nil {
			message = err.Error()
		}
		socket.control("exit", message)
	}
}

func validTerminalSize(cols, rows int) bool {
	return cols >= 2 && cols <= 500 && rows >= 2 && rows <= 300
}
