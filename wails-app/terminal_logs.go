package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

const maxTerminalLogExportBytes = 20 * 1024 * 1024

// terminalSessionLogger 负责将单个终端会话的可读输出按行写入本地日志文件。
type terminalSessionLogger struct {
	mu             sync.Mutex
	file           *os.File
	filePath       string
	withTimestamps bool
	pendingLine    []byte
	ansiMode       byte
}

func newTerminalSessionLogger() *terminalSessionLogger {
	return &terminalSessionLogger{}
}

func sanitizeTerminalLogName(name string) string {
	cleaned := strings.TrimSpace(name)
	if cleaned == "" {
		return "terminal"
	}
	var builder strings.Builder
	for _, r := range cleaned {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.':
			builder.WriteRune(r)
		case r > 127 && utf8.ValidRune(r):
			builder.WriteRune(r)
		default:
			builder.WriteByte('_')
		}
	}
	result := strings.Trim(builder.String(), "._")
	if result == "" {
		return "terminal"
	}
	if len(result) > 48 {
		return result[:48]
	}
	return result
}

func (l *terminalSessionLogger) start(logPath string, withTimestamps bool) error {
	if l == nil {
		return errors.New("logger is unavailable")
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0700); err != nil {
		return err
	}
	file, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		_ = l.flushPendingLocked()
		_ = l.file.Close()
	}
	l.file = file
	l.filePath = logPath
	l.withTimestamps = withTimestamps
	l.pendingLine = l.pendingLine[:0]
	l.ansiMode = 0
	return nil
}

func (l *terminalSessionLogger) path() string {
	if l == nil {
		return ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return ""
	}
	return l.filePath
}

func (l *terminalSessionLogger) stop() string {
	if l == nil {
		return ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return ""
	}
	path := l.filePath
	_ = l.flushPendingLocked()
	_ = l.file.Close()
	l.file = nil
	l.filePath = ""
	l.ansiMode = 0
	return path
}

func (l *terminalSessionLogger) close() {
	_ = l.stop()
}

func (l *terminalSessionLogger) write(data []byte) {
	if l == nil || len(data) == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return
	}
	for _, b := range data {
		switch l.ansiMode {
		case 'e':
			switch b {
			case '[':
				l.ansiMode = 'c'
			case ']', 'P', 'X', '^', '_':
				l.ansiMode = 's'
			default:
				l.ansiMode = 0
			}
		case 'c':
			if b >= '@' && b <= '~' {
				l.ansiMode = 0
			}
		case 's':
			if b == 7 {
				l.ansiMode = 0
			} else if b == 27 {
				l.ansiMode = 't'
			}
		case 't':
			if b == '\\' {
				l.ansiMode = 0
			} else {
				l.ansiMode = 's'
			}
		default:
			switch b {
			case 27:
				l.ansiMode = 'e'
			case '\n':
				_ = l.commitLineLocked()
			case '\r':
				// 回车不立即清空，保留可能跟随 \n 的正文或等待覆盖
			case '\b', 127:
				if len(l.pendingLine) > 0 {
					l.pendingLine = l.pendingLine[:len(l.pendingLine)-1]
				}
			case '\t':
				l.pendingLine = append(l.pendingLine, '\t')
			default:
				if b >= ' ' && len(l.pendingLine) < 16*1024 {
					l.pendingLine = append(l.pendingLine, b)
				}
			}
		}
	}
}

func (l *terminalSessionLogger) commitLineLocked() error {
	if l.file == nil {
		return nil
	}
	var lineBuf bytes.Buffer
	if l.withTimestamps {
		lineBuf.WriteByte('[')
		lineBuf.WriteString(time.Now().Format("2006-01-02 15:04:05"))
		lineBuf.WriteString("] ")
	}
	lineBuf.Write(l.pendingLine)
	lineBuf.WriteByte('\n')
	l.pendingLine = l.pendingLine[:0]
	_, err := l.file.Write(lineBuf.Bytes())
	return err
}

func (l *terminalSessionLogger) flushPendingLocked() error {
	if l.file == nil || len(l.pendingLine) == 0 {
		return nil
	}
	return l.commitLineLocked()
}

func (s *terminalServer) startSessionLog(token, logDir, hostName string, withTimestamps bool) (string, error) {
	s.mu.Lock()
	ticket := s.tickets[token]
	if ticket == nil {
		s.mu.Unlock()
		return "", errors.New("terminal session is closed")
	}
	if ticket.logger == nil {
		ticket.logger = newTerminalSessionLogger()
	}
	logger := ticket.logger
	s.mu.Unlock()

	if existing := logger.path(); existing != "" {
		return existing, nil
	}
	safeName := sanitizeTerminalLogName(hostName)
	filename := fmt.Sprintf("%s-%s.log", safeName, time.Now().Format("20060102-150405"))
	fullPath := filepath.Join(logDir, filename)
	if err := logger.start(fullPath, withTimestamps); err != nil {
		return "", err
	}
	return fullPath, nil
}

func (s *terminalServer) stopSessionLog(token string) (string, error) {
	s.mu.Lock()
	ticket := s.tickets[token]
	var logger *terminalSessionLogger
	if ticket != nil {
		logger = ticket.logger
	}
	s.mu.Unlock()
	if logger == nil {
		return "", nil
	}
	return logger.stop(), nil
}

func (s *terminalServer) sessionLogPath(token string) string {
	s.mu.Lock()
	ticket := s.tickets[token]
	var logger *terminalSessionLogger
	if ticket != nil {
		logger = ticket.logger
	}
	s.mu.Unlock()
	return logger.path()
}

// StartTerminalSessionLog 为指定活跃终端会话开启实时磁盘日志录制并返回文件路径。
func (a *App) StartTerminalSessionLog(token, hostName string, withTimestamps bool) (string, error) {
	server, err := a.terminalService()
	if err != nil {
		return "", err
	}
	baseDir := a.dataDir
	if baseDir == "" {
		baseDir = a.GetDefaultWorkspaceDir()
	}
	logDir := filepath.Join(baseDir, "terminal-logs")
	return server.startSessionLog(token, logDir, hostName, withTimestamps)
}

// StopTerminalSessionLog 停止指定会话的实时日志录制并刷新落盘。
func (a *App) StopTerminalSessionLog(token string) (string, error) {
	server, err := a.terminalService()
	if err != nil {
		return "", err
	}
	return server.stopSessionLog(token)
}

// GetTerminalSessionLogPath 查询指定终端会话当前正在录制的日志路径。
func (a *App) GetTerminalSessionLogPath(token string) string {
	server, err := a.terminalService()
	if err != nil {
		return ""
	}
	return server.sessionLogPath(token)
}

// ExportTerminalLog 弹出文件保存对话框导出当前终端滚动缓冲文本。
func (a *App) ExportTerminalLog(hostName, content string) (string, error) {
	if len(content) > maxTerminalLogExportBytes {
		return "", fmt.Errorf("terminal log exceeds 20 MiB limit")
	}
	if a.ctx == nil {
		return "", errors.New("desktop context is unavailable")
	}
	defaultName := fmt.Sprintf("%s-%s.log", sanitizeTerminalLogName(hostName), time.Now().Format("20060102-150405"))
	filename, err := wailsRuntime.SaveFileDialog(a.ctx, wailsRuntime.SaveDialogOptions{
		Title:           "FleetKite · Export Terminal Log",
		DefaultFilename: defaultName,
		Filters: []wailsRuntime.FileFilter{
			{DisplayName: "Terminal Log (*.log, *.txt)", Pattern: "*.log;*.txt"},
		},
	})
	if err != nil || filename == "" {
		return "", err
	}
	if err := os.WriteFile(filename, []byte(content), 0600); err != nil {
		return "", err
	}
	return filename, nil
}
