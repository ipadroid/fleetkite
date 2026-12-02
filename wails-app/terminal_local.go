package main

import (
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// LocalTerminalCapability 描述当前桌面运行平台对本机交互式 Shell 的支持能力。
type LocalTerminalCapability struct {
	Supported bool   `json:"supported"`
	Platform  string `json:"platform"`
	Backend   string `json:"backend"`
	Shell     string `json:"shell,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// localPTY 抽象跨平台本机交互式伪终端生命周期。
type localPTY interface {
	io.ReadWriteCloser
	Resize(cols, rows int) error
	Wait(ctx context.Context) error
	Shell() string
}

// localTerminalEnv 为本机终端补充交互式色彩环境变量并去重。
func localTerminalEnv(base []string) []string {
	out := make([]string, 0, len(base)+2)
	for _, entry := range base {
		if strings.HasPrefix(entry, "TERM=") || strings.HasPrefix(entry, "COLORTERM=") {
			continue
		}
		out = append(out, entry)
	}
	out = append(out, "TERM=xterm-256color", "COLORTERM=truecolor")
	return out
}

// localTerminalTitle 提取用于前端展示的简短本机 Shell 名称。
func localTerminalTitle(shellPath string) string {
	trimmed := strings.TrimSpace(shellPath)
	if trimmed == "" {
		return "local"
	}
	base := filepath.Base(trimmed)
	if base == "" || base == "." || base == string(filepath.Separator) {
		return trimmed
	}
	return base
}

func (s *terminalServer) serveLocalSession(
	ctx context.Context,
	cancel context.CancelFunc,
	socket *terminalSocket,
	hello terminalControl,
	incoming <-chan terminalIncomingMessage,
) {
	cols, rows := 80, 24
	if validTerminalSize(hello.Cols, hello.Rows) {
		cols, rows = hello.Cols, hello.Rows
	}
	opener := s.openLocalPTY
	if opener == nil {
		opener = openDefaultLocalPTY
	}
	ptyDev, err := opener(cols, rows)
	if err != nil {
		socket.failure("local_pty", err)
		return
	}
	defer func() { _ = ptyDev.Close() }()
	stopPTY := context.AfterFunc(ctx, func() { _ = ptyDev.Close() })
	defer stopPTY()

	socket.control("ready", localTerminalTitle(ptyDev.Shell()))

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		buf := make([]byte, 32*1024)
		for {
			n, readErr := ptyDev.Read(buf)
			if n > 0 && ctx.Err() == nil {
				if _, writeErr := socket.Write(buf[:n]); writeErr != nil {
					// Keep draining while the backend closes its terminal handles.
					cancel()
				}
			}
			if readErr != nil {
				return
			}
		}
	}()

	waitDone := make(chan error, 1)
	go func() {
		waitErr := ptyDev.Wait(ctx)
		// 进程退出后给 PTY 读循环短暂缓冲时间以排空尾部输出，再关闭句柄避免残余后台句柄阻塞。
		drainTimer := time.NewTimer(150 * time.Millisecond)
		select {
		case <-readDone:
			drainTimer.Stop()
		case <-drainTimer.C:
			_ = ptyDev.Close()
			<-readDone
		}
		waitDone <- waitErr
	}()

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case message := <-incoming:
				if message.kind == websocket.BinaryMessage {
					if _, err := ptyDev.Write(message.data); err != nil {
						cancel()
						return
					}
					continue
				}
				var control terminalControl
				if json.Unmarshal(message.data, &control) != nil {
					continue
				}
				// 本机会话仅响应尺寸变更，严禁串入 SSH 专属控制指令（自动应答、宏、keepalive 等）。
				if control.Type == "resize" && validTerminalSize(control.Cols, control.Rows) {
					_ = ptyDev.Resize(control.Cols, control.Rows)
				}
			}
		}
	}()

	select {
	case <-ctx.Done():
	case err := <-waitDone:
		message := ""
		if err != nil {
			message = err.Error()
		}
		socket.control("exit", message)
	}
}
