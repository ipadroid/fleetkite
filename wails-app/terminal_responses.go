package main

import (
	"bytes"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ipadroid/fleetkite/sdk"
)

const defaultAutoRespondSettleDelay = 120 * time.Millisecond

type terminalResponseMatch struct {
	id, name, action, reply, commandID string
	secretRef                          int64
	enter                              bool
	generation                         uint64
}

type compiledTerminalResponse struct {
	sdk.AutoRespondRule
	regex *regexp.Regexp
}

// One matcher belongs to one PTY. Counters survive pause and rule edits within that PTY.
type terminalResponses struct {
	mu           sync.Mutex
	generation   uint64
	rules        []compiledTerminalResponse
	hits         map[string]time.Time
	approvals    map[string]time.Time
	pending      chan terminalResponseMatch
	line         []byte
	mode         byte
	matched      bool
	suppressLine bool
	closed       bool
	settleDelay  time.Duration
	settleTimer  *time.Timer
}

func newTerminalResponses() *terminalResponses {
	return &terminalResponses{
		hits:        map[string]time.Time{},
		pending:     make(chan terminalResponseMatch, 8),
		settleDelay: defaultAutoRespondSettleDelay,
	}
}

func (r *terminalResponses) stopTimerLocked() {
	if r.settleTimer != nil {
		r.settleTimer.Stop()
		r.settleTimer = nil
	}
}

func (r *terminalResponses) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	r.stopTimerLocked()
}

func (r *terminalResponses) configure(rules []sdk.AutoRespondRule) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.generation++
	r.stopTimerLocked()
	r.rules = nil
	r.approvals = map[string]time.Time{}
	r.line, r.mode, r.matched, r.suppressLine = nil, 0, false, false
	for _, rule := range rules {
		entry := compiledTerminalResponse{AutoRespondRule: rule}
		if rule.IsRegex {
			var err error
			if entry.regex, err = regexp.Compile(rule.Pattern); err != nil {
				continue
			}
		}
		r.rules = append(r.rules, entry)
	}
}

// noteUserInput 标记当前未换行输入行已被用户输入污染，避免命令回显触发自动应答。
func (r *terminalResponses) noteUserInput(data []byte) {
	if len(data) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.suppressLine = true
	r.stopTimerLocked()
	// 如果用户发送了控制中断（如 Ctrl+C / Ctrl+D），清除残留缓冲等待新行。
	if bytes.IndexByte(data, 3) >= 0 || bytes.IndexByte(data, 4) >= 0 {
		r.line = r.line[:0]
		r.matched = false
	}
}

func (r *terminalResponses) current(match terminalResponseMatch) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.generation == match.generation
}

func (r *terminalResponses) receive(output []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || len(r.rules) == 0 {
		return
	}
	// 新输出到达，说明上一个未换行片段并非静默等待提示，先取消待触发的提示匹配定时器。
	r.stopTimerLocked()

	for _, char := range output {
		switch r.mode {
		case 'e':
			switch char {
			case '[':
				r.mode = 'c'
			case ']', 'P', 'X', '^', '_':
				r.mode = 's'
			default:
				r.mode = 0
			}
		case 'c':
			if char >= '@' && char <= '~' {
				r.mode = 0
			}
		case 's':
			if char == 7 {
				r.mode = 0
			} else if char == 27 {
				r.mode = 't'
			}
		case 't':
			if char == '\\' {
				r.mode = 0
			} else {
				r.mode = 's'
			}
		default:
			switch char {
			case 27:
				r.mode = 'e'
			case '\r', '\n':
				// 换行滚动过去的普通输出行仅允许“仅通知(notify)”规则匹配，
				// 避免 ls/cat/logs 等刷屏内容误触发自动输入（send_text/send_secret）。
				if !r.suppressLine {
					r.matchLocked(true)
				}
				r.line = r.line[:0]
				r.matched = false
				if char == '\n' {
					r.suppressLine = false
				}
			case '\b':
				if len(r.line) > 0 {
					r.line = r.line[:len(r.line)-1]
				}
			default:
				if char >= ' ' && char != 127 && len(r.line) < 4096 {
					r.line = append(r.line, char)
				}
			}
		}
	}

	if r.suppressLine || r.matched || r.mode != 0 || len(r.line) == 0 {
		return
	}
	// 仅通知规则可在当前行实时触发。
	r.matchLocked(true)
	if r.matched {
		return
	}
	// 自动输入类规则（send_text / send_secret）需等待输出静默，确认远端程序停在当前提示行等待输入。
	if r.settleDelay <= 0 {
		r.matchLocked(false)
		return
	}
	gen := r.generation
	r.settleTimer = time.AfterFunc(r.settleDelay, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.closed || r.generation != gen || r.suppressLine || r.matched || r.mode != 0 || len(r.line) == 0 {
			return
		}
		r.matchLocked(false)
	})
}

func (r *terminalResponses) matchLocked(notifyOnly bool) {
	if r.matched || r.mode != 0 || len(r.line) == 0 {
		return
	}
	line := strings.TrimRight(string(r.line), " ")
	now := time.Now()
	for _, rule := range r.rules {
		if notifyOnly && rule.ActionType != "notify" {
			continue
		}
		if !notifyOnly && rule.ActionType == "notify" {
			continue
		}
		last, hit := r.hits[rule.ID]
		if hit && (rule.OneShot || now.Sub(last) < time.Duration(rule.CooldownMS)*time.Millisecond) {
			continue
		}
		matched := line == strings.TrimRight(rule.Pattern, " ")
		if rule.regex != nil {
			matched = rule.regex.MatchString(line)
		} else if rule.ActionType != "send_secret" {
			matched = strings.Contains(line, strings.TrimRight(rule.Pattern, " "))
		}
		if !matched {
			continue
		}
		select {
		case r.pending <- terminalResponseMatch{id: rule.ID, name: rule.Name, action: rule.ActionType, reply: rule.ResponseText,
			secretRef: rule.SecretRef, commandID: rule.CommandID, enter: rule.AppendEnter, generation: r.generation}:
			r.hits[rule.ID] = now
			if rule.ActionType == "send_secret" {
				r.approvals[rule.ID] = now
			}
		default:
		}
		r.matched = true
		return
	}
}

func (r *terminalResponses) approve(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	approved, exists := r.approvals[id]
	delete(r.approvals, id)
	return exists && time.Since(approved) <= 30*time.Second
}
