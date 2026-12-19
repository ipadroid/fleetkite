package logger

import (
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"gopkg.in/natefinch/lumberjack.v2"
)

// Config 日志配置
type LogConfig struct {
	// 输出路径,为空则只输出到控制台
	OutputPath string
	// 日志级别: debug, info, warn, error, fatal, panic
	Level string
	// 日志文件最大大小(MB)
	MaxSize int
	// 保留的最大日志文件数
	MaxBackups int
	// 保留的最大天数
	MaxAge int
	// 是否压缩旧日志
	Compress bool
	// 是否输出到控制台
	Console       bool
	ConsoleOutput io.Writer
	NoColor       bool
}

// Logger 封装zerolog
type Logger struct {
	logger  zerolog.Logger
	secrets *secretValues
	file    io.Closer
}

// NewLogger 创建日志器
func NewLogger(config *LogConfig) *Logger {
	var writers []io.Writer
	var file io.Closer
	consoleOutput := config.ConsoleOutput
	if consoleOutput == nil {
		consoleOutput = os.Stdout
	}

	// 控制台输出
	if config.Console {
		consoleWriter := zerolog.ConsoleWriter{
			Out:        consoleOutput,
			TimeFormat: "2006-01-02 15:04:05",
			NoColor:    config.NoColor,
		}
		writers = append(writers, consoleWriter)
	}

	// 文件输出
	if config.OutputPath != "" {
		// 使用lumberjack实现日志滚动
		rollingLogger := &lumberjack.Logger{
			Filename:   config.OutputPath,
			MaxSize:    config.MaxSize,    // MB
			MaxBackups: config.MaxBackups, // 保留文件数
			MaxAge:     config.MaxAge,     // 天数
			Compress:   config.Compress,   // 压缩
		}
		writers = append(writers, rollingLogger)
		file = rollingLogger
	}

	// 如果没有指定输出,默认输出到控制台
	if len(writers) == 0 {
		consoleWriter := zerolog.ConsoleWriter{
			Out:        consoleOutput,
			TimeFormat: time.RFC3339,
			NoColor:    config.NoColor,
		}
		writers = append(writers, consoleWriter)
	}

	// 创建多writer
	var multiWriter io.Writer
	if len(writers) == 1 {
		multiWriter = writers[0]
	} else {
		multiWriter = io.MultiWriter(writers...)
	}

	// 解析日志级别
	level := parseLogLevel(config.Level)

	// 创建zerolog实例
	zlogger := zerolog.New(multiWriter).Level(level).With().Timestamp().Logger()

	return &Logger{
		logger:  zlogger,
		secrets: &secretValues{},
		file:    file,
	}
}

// DefaultLogger 创建默认配置的日志器
func DefaultLogger(logFile string) *Logger {
	config := &LogConfig{
		OutputPath: logFile,
		Level:      "info",
		MaxSize:    100, // 100MB
		MaxBackups: 10,  // 保留10个文件
		MaxAge:     30,  // 30天
		Compress:   true,
		Console:    true, // 同时输出到控制台
	}
	return NewLogger(config)
}

// parseLogLevel 解析日志级别字符串
func parseLogLevel(level string) zerolog.Level {
	switch level {
	case "debug", "DEBUG":
		return zerolog.DebugLevel
	case "info", "INFO", "":
		return zerolog.InfoLevel
	case "warn", "WARN":
		return zerolog.WarnLevel
	case "error", "ERROR":
		return zerolog.ErrorLevel
	case "fatal", "FATAL":
		return zerolog.FatalLevel
	case "panic", "PANIC":
		return zerolog.PanicLevel
	default:
		return zerolog.InfoLevel
	}
}

// Info 记录信息日志
func (l *Logger) Info(msg string) {
	l.logger.Info().Msg(l.Redact(msg))
}

// Infof 记录格式化信息日志
func (l *Logger) Infof(format string, v ...interface{}) {
	l.logger.Info().Msg(l.Redact(fmt.Sprintf(format, v...)))
}

// Error 记录错误日志
func (l *Logger) Error(msg string) {
	l.logger.Error().Msg(l.Redact(msg))
}

// Errorf 记录格式化错误日志
func (l *Logger) Errorf(format string, v ...interface{}) {
	l.logger.Error().Msg(l.Redact(fmt.Sprintf(format, v...)))
}

// Debug 记录调试日志
func (l *Logger) Debug(msg string) {
	l.logger.Debug().Msg(l.Redact(msg))
}

// Debugf 记录格式化调试日志
func (l *Logger) Debugf(format string, v ...interface{}) {
	l.logger.Debug().Msg(l.Redact(fmt.Sprintf(format, v...)))
}

// Warn 记录警告日志
func (l *Logger) Warn(msg string) {
	l.logger.Warn().Msg(l.Redact(msg))
}

// Warnf 记录格式化警告日志
func (l *Logger) Warnf(format string, v ...interface{}) {
	l.logger.Warn().Msg(l.Redact(fmt.Sprintf(format, v...)))
}

// WithError 添加错误上下文
func (l *Logger) WithError(err error) *zerolog.Event {
	return l.logger.Error().Err(err)
}

// Close 关闭日志器(主要针对文件句柄)
func (l *Logger) Close() error {
	if l.file != nil {
		return l.file.Close()
	}
	return nil
}

// GetLogger 获取底层zerolog.Logger
func (l *Logger) GetLogger() zerolog.Logger {
	return l.logger
}

// CreateSubLogger 创建带字段的子日志器
func (l *Logger) CreateSubLogger(fields map[string]string) *Logger {
	event := l.logger.With()
	for k, v := range fields {
		event = event.Str(k, v)
	}
	return &Logger{
		logger:  event.Logger(),
		secrets: l.secrets,
	}
}

type secretValues struct {
	mu             sync.RWMutex
	values         []string
	inheritable    map[string]bool // false for values reported by child scopes
	childCount     map[string]int  // number of active direct children reporting each value
	reported       map[string]bool // values this scope has reported to parent
	parent         *secretValues
	activeChildren int  // number of active direct child scopes not yet detached
	scoped         bool // true for scopes created via WithSecretScope
	released       bool // true after ReleaseSecretScope is called on this scope
	detached       bool // true after this scope detached from its parent
}

func (l *Logger) AddSecrets(values ...string) {
	if l == nil || l.secrets == nil || len(values) == 0 {
		return
	}
	filtered := make([]string, 0, len(values))
	for _, value := range values {
		if value != "" {
			filtered = append(filtered, value)
		}
	}
	if len(filtered) == 0 {
		return
	}
	l.secrets.addFrom(true, filtered)
}

func (s *secretValues) addFrom(local bool, values []string) {
	var locked []*secretValues
	defer func() {
		for i := len(locked) - 1; i >= 0; i-- {
			locked[i].mu.Unlock()
		}
	}()

	cur := s
	isLocal := local
	pending := values
	for cur != nil && len(pending) > 0 {
		cur.mu.Lock()
		locked = append(locked, cur)

		cur.addLocked(isLocal, pending)

		// 已释放的子作用域只保留自身脱敏，不再向父级回传新增值。
		if isLocal && cur.released {
			return
		}
		if cur.parent == nil {
			return
		}

		var toReport []string
		for _, value := range pending {
			if cur.reported == nil {
				cur.reported = make(map[string]bool)
			}
			if !cur.reported[value] {
				cur.reported[value] = true
				toReport = append(toReport, value)
			}
		}
		if len(toReport) == 0 {
			return
		}
		pending = toReport
		cur = cur.parent
		isLocal = false
	}
}

func (s *secretValues) addLocked(local bool, values []string) {
	if s.inheritable == nil {
		s.inheritable = make(map[string]bool)
	}
	if !local && s.childCount == nil {
		s.childCount = make(map[string]int)
	}
	before := len(s.values)
	for _, value := range values {
		if value == "" {
			continue
		}
		if !local {
			s.childCount[value]++
		}
		if inherited, exists := s.inheritable[value]; exists {
			if local && !inherited {
				s.inheritable[value] = true
			}
			continue
		}
		s.inheritable[value] = local
		s.values = append(s.values, value)
	}
	if len(s.values) != before {
		sort.Slice(s.values, func(i, j int) bool { return len(s.values[i]) > len(s.values[j]) })
	}
}

func (s *secretValues) decrementChildLocked(value string) bool {
	if count := s.childCount[value]; count <= 1 {
		delete(s.childCount, value)
	} else {
		s.childCount[value] = count - 1
	}
	if !s.inheritable[value] && s.childCount[value] == 0 {
		delete(s.inheritable, value)
		if s.reported[value] {
			delete(s.reported, value)
			return true
		}
	}
	return false
}

// ReleaseSecretScope releases sensitive values contributed solely by this
// child scope from its ancestors. The child retains its own redaction list,
// and values added after release are no longer propagated upward. Calling it
// on a root logger or multiple times is a safe no-op. If nested child scopes
// are still active, parent protection is retained until they are released.
func (l *Logger) ReleaseSecretScope() {
	if l == nil || l.secrets == nil {
		return
	}
	var locked []*secretValues
	defer func() {
		for i := len(locked) - 1; i >= 0; i-- {
			locked[i].mu.Unlock()
		}
	}()

	cur := l.secrets
	cur.mu.Lock()
	locked = append(locked, cur)

	if !cur.scoped || cur.released {
		return
	}
	cur.released = true
	if cur.activeChildren > 0 || cur.detached || cur.parent == nil {
		return
	}

	var dropped []string
	for {
		parent := cur.parent
		if parent == nil {
			break
		}

		detach := cur.released && cur.activeChildren == 0 && !cur.detached
		var toRelease map[string]bool
		if detach {
			cur.detached = true
			cur.parent = nil
			toRelease = cur.reported
			cur.reported = nil
		}

		if !detach && len(dropped) == 0 {
			break
		}

		parent.mu.Lock()
		locked = append(locked, parent)

		before := len(parent.inheritable)
		var nextDropped []string
		if detach {
			if parent.activeChildren > 0 {
				parent.activeChildren--
			}
			for value := range toRelease {
				if parent.decrementChildLocked(value) {
					nextDropped = append(nextDropped, value)
				}
			}
		}
		for _, value := range dropped {
			if parent.decrementChildLocked(value) {
				nextDropped = append(nextDropped, value)
			}
		}

		// Compact once per ancestor. DeleteFunc also clears the unused
		// backing array so released strings are no longer retained by GC.
		if len(parent.inheritable) != before {
			parent.values = slices.DeleteFunc(parent.values, func(v string) bool {
				_, keep := parent.inheritable[v]
				return !keep
			})
		}
		dropped = nextDropped
		cur = parent
	}
}

func (l *Logger) Redact(text string) string {
	if l.secrets == nil {
		return text
	}
	l.secrets.mu.RLock()
	defer l.secrets.mu.RUnlock()
	for _, value := range l.secrets.values {
		text = strings.ReplaceAll(text, value, "***MASKED***")
	}
	return text
}

// WithSecretScope borrows the parent's output and copies explicitly registered
// secrets. The parent also masks values discovered by its children, but those
// values never become defaults for another runner sharing the same logger.
func (l *Logger) WithSecretScope() *Logger {
	childSecrets := &secretValues{
		parent:      l.secrets,
		scoped:      l.secrets != nil,
		inheritable: make(map[string]bool),
	}
	if l.secrets != nil {
		l.secrets.mu.Lock()
		l.secrets.activeChildren++
		for _, v := range l.secrets.values {
			if l.secrets.inheritable[v] {
				childSecrets.inheritable[v] = true
				childSecrets.values = append(childSecrets.values, v)
			}
		}
		l.secrets.mu.Unlock()
	}
	return &Logger{logger: l.logger, secrets: childSecrets}
}

// WithoutOutput preserves the redaction registry for values used by later tasks.
func (l *Logger) WithoutOutput() *Logger {
	return &Logger{logger: zerolog.New(io.Discard), secrets: l.secrets}
}

func NewDiscardLogger() *Logger {
	return &Logger{logger: zerolog.New(io.Discard), secrets: &secretValues{}}
}
