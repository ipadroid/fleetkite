package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ipadroid/fleetkite/sdk"
)

const defaultMacroSettleDelay = 120 * time.Millisecond

type terminalMacroStateEvent struct {
	Name  string `json:"name"`
	Phase string `json:"phase"` // "running" | "done" | "timeout" | "stopped" | "error"
	Step  int    `json:"step"`
	Total int    `json:"total"`
	Error string `json:"error,omitempty"`
}

type terminalMacroAction struct {
	macroName   string
	stepIndex   int
	totalSteps  int
	actionType  string
	sendText    string
	secretRef   int64
	commandID   string
	appendEnter bool
	generation  uint64
}

type compiledMacroStep struct {
	sdk.TerminalMacroStep
	regex *regexp.Regexp
}

// terminalMacroRunner 负责在单个 SSH PTY 会话内执行多步 Send-Expect 交互宏。
type terminalMacroRunner struct {
	mu           sync.Mutex
	generation   uint64
	active       bool
	macroName    string
	steps        []compiledMacroStep
	stepIndex    int
	line         []byte
	mode         byte
	suppressLine bool
	closed       bool
	settleDelay  time.Duration
	settleTimer  *time.Timer
	stepTimer    *time.Timer
	delayTimer   *time.Timer
	actions      chan terminalMacroAction
	states       chan terminalMacroStateEvent
}

func newTerminalMacroRunner() *terminalMacroRunner {
	return &terminalMacroRunner{
		settleDelay: defaultMacroSettleDelay,
		actions:     make(chan terminalMacroAction, 8),
		states:      make(chan terminalMacroStateEvent, 16),
	}
}

func (r *terminalMacroRunner) stopTimersLocked() {
	if r.settleTimer != nil {
		r.settleTimer.Stop()
		r.settleTimer = nil
	}
	if r.stepTimer != nil {
		r.stepTimer.Stop()
		r.stepTimer = nil
	}
	if r.delayTimer != nil {
		r.delayTimer.Stop()
		r.delayTimer = nil
	}
}

func (r *terminalMacroRunner) emitStateLocked(event terminalMacroStateEvent) {
	select {
	case r.states <- event:
	default:
	}
}

func (r *terminalMacroRunner) isActive() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.active
}

func (r *terminalMacroRunner) close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	r.active = false
	r.stopTimersLocked()
}

// start 启动一条多步交互宏；若之前有运行中的宏则先停止。
func (r *terminalMacroRunner) start(macro sdk.TerminalMacro) error {
	if r == nil {
		return errors.New("macro runner unavailable")
	}
	if len(macro.Steps) == 0 {
		return errors.New("macro has no steps")
	}
	compiled := make([]compiledMacroStep, 0, len(macro.Steps))
	for _, step := range macro.Steps {
		entry := compiledMacroStep{TerminalMacroStep: step}
		if step.Expect != "" && step.IsRegex {
			re, err := regexp.Compile(step.Expect)
			if err != nil {
				return err
			}
			entry.regex = re
		}
		compiled = append(compiled, entry)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return errors.New("session closed")
	}
	r.generation++
	r.stopTimersLocked()
	r.active = true
	r.macroName = macro.Name
	r.steps = compiled
	r.stepIndex = 0
	r.suppressLine = false
	r.beginStepLocked()
	return nil
}

func (r *terminalMacroRunner) stop(phase string, errMsg string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.active {
		return
	}
	name := r.macroName
	step := r.stepIndex + 1
	total := len(r.steps)
	r.generation++
	r.active = false
	r.stopTimersLocked()
	r.emitStateLocked(terminalMacroStateEvent{
		Name:  name,
		Phase: phase,
		Step:  step,
		Total: total,
		Error: errMsg,
	})
}

func (r *terminalMacroRunner) noteUserInput(data []byte) {
	if r == nil || len(data) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.suppressLine = true
	if bytes.IndexByte(data, 3) >= 0 || bytes.IndexByte(data, 4) >= 0 {
		r.line = r.line[:0]
	}
	if !r.active {
		return
	}
	// 用户手动输入时立即中止正在运行的交互宏，防止输入交错错位。
	name := r.macroName
	step := r.stepIndex + 1
	total := len(r.steps)
	r.generation++
	r.active = false
	r.stopTimersLocked()
	r.emitStateLocked(terminalMacroStateEvent{
		Name:  name,
		Phase: "stopped",
		Step:  step,
		Total: total,
	})
}

func (r *terminalMacroRunner) current(action terminalMacroAction) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.closed && r.active && r.generation == action.generation && r.stepIndex == action.stepIndex
}

// advance 在后端成功把当前步骤写入 stdin 后推进到下一步或结束。
func (r *terminalMacroRunner) advance(action terminalMacroAction) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || !r.active || r.generation != action.generation || r.stepIndex != action.stepIndex {
		return
	}
	r.stopTimersLocked()
	r.line = r.line[:0]
	r.suppressLine = false
	r.stepIndex++
	if r.stepIndex >= len(r.steps) {
		name := r.macroName
		total := len(r.steps)
		r.active = false
		r.emitStateLocked(terminalMacroStateEvent{
			Name:  name,
			Phase: "done",
			Step:  total,
			Total: total,
		})
		return
	}
	r.beginStepLocked()
}

func (r *terminalMacroRunner) beginStepLocked() {
	step := r.steps[r.stepIndex]
	gen := r.generation
	idx := r.stepIndex
	total := len(r.steps)
	r.emitStateLocked(terminalMacroStateEvent{
		Name:  r.macroName,
		Phase: "running",
		Step:  idx + 1,
		Total: total,
	})

	if step.Expect == "" {
		delay := time.Duration(step.DelayMS) * time.Millisecond
		if delay <= 0 {
			r.dispatchCurrentLocked()
			return
		}
		r.delayTimer = time.AfterFunc(delay, func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.closed || !r.active || r.generation != gen || r.stepIndex != idx {
				return
			}
			r.dispatchCurrentLocked()
		})
		return
	}

	timeout := time.Duration(step.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	r.stepTimer = time.AfterFunc(timeout, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.closed || !r.active || r.generation != gen || r.stepIndex != idx {
			return
		}
		name := r.macroName
		r.generation++
		r.active = false
		r.stopTimersLocked()
		r.emitStateLocked(terminalMacroStateEvent{
			Name:  name,
			Phase: "timeout",
			Step:  idx + 1,
			Total: total,
		})
	})

	// 如果当前已经停在匹配该步骤 expect 的静默提示行（例如先连接出现 login: 再按快捷键），立即安排静默校验。
	if len(r.line) > 0 && r.mode == 0 && !r.suppressLine {
		r.scheduleExpectCheckLocked()
	}
}

func (r *terminalMacroRunner) receive(output []byte) {
	if r == nil || len(output) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	if r.settleTimer != nil {
		r.settleTimer.Stop()
		r.settleTimer = nil
	}

	for _, ch := range output {
		switch r.mode {
		case 'e':
			switch ch {
			case '[':
				r.mode = 'c'
			case ']', 'P', 'X', '^', '_':
				r.mode = 's'
			default:
				r.mode = 0
			}
		case 'c':
			if ch >= '@' && ch <= '~' {
				r.mode = 0
			}
		case 's':
			if ch == 7 {
				r.mode = 0
			} else if ch == 27 {
				r.mode = 't'
			}
		case 't':
			if ch == '\\' {
				r.mode = 0
			} else {
				r.mode = 's'
			}
		default:
			switch ch {
			case 27:
				r.mode = 'e'
			case '\r', '\n':
				r.line = r.line[:0]
				if ch == '\n' {
					r.suppressLine = false
				}
			case '\b':
				if len(r.line) > 0 {
					r.line = r.line[:len(r.line)-1]
				}
			default:
				if ch >= ' ' && ch != 127 && len(r.line) < 4096 {
					r.line = append(r.line, ch)
				}
			}
		}
	}

	if !r.active || r.suppressLine || r.mode != 0 || len(r.line) == 0 {
		return
	}
	if r.stepIndex < len(r.steps) && r.steps[r.stepIndex].Expect != "" {
		r.scheduleExpectCheckLocked()
	}
}

func (r *terminalMacroRunner) scheduleExpectCheckLocked() {
	if r.settleTimer != nil {
		r.settleTimer.Stop()
		r.settleTimer = nil
	}
	gen := r.generation
	idx := r.stepIndex
	if r.settleDelay <= 0 {
		r.tryMatchLocked()
		return
	}
	r.settleTimer = time.AfterFunc(r.settleDelay, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.closed || !r.active || r.generation != gen || r.stepIndex != idx || r.suppressLine || r.mode != 0 || len(r.line) == 0 {
			return
		}
		r.tryMatchLocked()
	})
}

func (r *terminalMacroRunner) tryMatchLocked() {
	if !r.active || r.stepIndex >= len(r.steps) {
		return
	}
	step := r.steps[r.stepIndex]
	if step.Expect == "" {
		return
	}
	line := strings.TrimRight(string(r.line), " ")
	var matched bool
	if step.IsRegex && step.regex != nil {
		matched = step.regex.MatchString(line)
	} else {
		matched = strings.Contains(line, step.Expect)
	}
	if !matched {
		return
	}
	delay := time.Duration(step.DelayMS) * time.Millisecond
	if delay <= 0 {
		r.dispatchCurrentLocked()
		return
	}
	gen := r.generation
	idx := r.stepIndex
	if r.delayTimer != nil {
		r.delayTimer.Stop()
	}
	r.delayTimer = time.AfterFunc(delay, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.closed || !r.active || r.generation != gen || r.stepIndex != idx {
			return
		}
		r.dispatchCurrentLocked()
	})
}

func (r *terminalMacroRunner) dispatchCurrentLocked() {
	if !r.active || r.stepIndex >= len(r.steps) {
		return
	}
	step := r.steps[r.stepIndex]
	action := terminalMacroAction{
		macroName:   r.macroName,
		stepIndex:   r.stepIndex,
		totalSteps:  len(r.steps),
		actionType:  step.ActionType,
		sendText:    step.SendText,
		secretRef:   step.SecretRef,
		commandID:   step.CommandID,
		appendEnter: step.AppendEnter,
		generation:  r.generation,
	}
	select {
	case r.actions <- action:
	default:
	}
}

func marshalMacroState(event terminalMacroStateEvent) string {
	data, _ := json.Marshal(event)
	return string(data)
}

// macroHasSecret 判断宏是否包含凭据下发步骤（用于限制全局 RunOnConnect 自动静默释放密码）。
func macroHasSecret(macro sdk.TerminalMacro) bool {
	for _, step := range macro.Steps {
		if step.ActionType == "send_secret" {
			return true
		}
	}
	return false
}
