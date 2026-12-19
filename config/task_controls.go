package config

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/ipadroid/fleetkite/pkg/extension"
	"gopkg.in/yaml.v3"
)

// UnmarshalYAML uses the same scalar and collection rules as playbooks.
func (task *Task) UnmarshalYAML(node *yaml.Node) error {
	var fields map[string]any
	if err := node.Decode(&fields); err != nil {
		return err
	}
	parsed, err := parseTask(fields)
	if err != nil {
		return err
	}
	if parsed.invalidControl != "" || parsed.invalidTimeout {
		return parsed.validateExecutionControls()
	}
	*task = parsed
	return nil
}

func (task *Task) readExecutionControls(data map[string]any) {
	task.NoLog, _ = readTaskControl[bool](task, data, "no_log")
	if value, ok := readTaskControl[bool](task, data, "become"); ok {
		task.Become = &value
	}
	task.RunOnce, _ = readTaskControl[bool](task, data, "run_once")
	task.Async, _ = readTaskControl[int](task, data, "async")
	task.Poll, _ = readTaskControl[int](task, data, "poll")
	task.IgnoreErrors, task.ignoreErrorsSet = readTaskControl[bool](task, data, "ignore_errors")
	task.Retries, _ = readTaskControl[int](task, data, "retries")
	task.Delay, _ = readTaskControl[int](task, data, "delay")
	if raw, exists := data["when"]; exists && !validWhen(raw) && task.invalidControl == "" {
		task.invalidControl = "when must be a string, boolean or list of conditions"
	}
	task.FailedWhen = task.condition(data, "failed_when")
	task.ChangedWhen = task.condition(data, "changed_when")
	task.Until = task.condition(data, "until")
	if raw, ok := data["timeout"]; ok {
		task.Timeout, task.invalidTimeout = parseTaskTimeout(raw)
	}
}

func validWhen(raw any) bool {
	switch value := raw.(type) {
	case bool, string:
		return true
	case []any:
		for _, item := range value {
			if !validWhen(item) {
				return false
			}
		}
		return true
	}
	return false
}

func (task *Task) condition(data map[string]any, key string) string {
	raw, exists := data[key]
	switch value := raw.(type) {
	case string:
		return value
	case bool:
		return strconv.FormatBool(value)
	}
	if exists && task.invalidControl == "" {
		task.invalidControl = key + " must be a string or boolean"
	}
	return ""
}

func readTaskControl[T bool | int](task *Task, data map[string]any, key string) (T, bool) {
	raw, exists := data[key]
	value, ok := raw.(T)
	if exists && !ok && task.invalidControl == "" {
		task.invalidControl = fmt.Sprintf("%s must be of type %T", key, value)
	}
	return value, ok
}

const maxDurationSeconds = math.MaxInt64 / int64(time.Second)

func parseTaskTimeout(raw any) (string, bool) {
	switch value := raw.(type) {
	case int:
		if value > 0 && int64(value) <= maxDurationSeconds {
			return (time.Duration(value) * time.Second).String(), false
		}
	case string:
		if duration, err := time.ParseDuration(value); err == nil && duration > 0 {
			return duration.String(), false
		}
	}
	return "", true
}

// ActionTimeout returns the validated per-attempt override.
func (task Task) ActionTimeout() time.Duration {
	duration, _ := time.ParseDuration(task.Timeout)
	return duration
}

// InheritIgnoreErrors preserves an explicit false in a child task.
func (task *Task) InheritIgnoreErrors(parent Task) {
	if !task.ignoreErrorsSet {
		task.IgnoreErrors = task.IgnoreErrors || parent.IgnoreErrors
	}
}

// ValidateExecutionControls also applies to tasks loaded dynamically during a run.
func (task Task) ValidateExecutionControls() error {
	if err := task.validateExecutionControls(); err != nil {
		return err
	}
	if task.Async > 0 && extension.ValidID(task.Type) {
		return fmt.Errorf("external plugin %s does not support async", task.Type)
	}
	return nil
}

// Static validation checks external async after resolving the plugin pin.
func (task Task) validateExecutionControls() error {
	if task.invalidControl != "" {
		return fmt.Errorf("task %q: %s", task.Name, task.invalidControl)
	}
	if task.invalidTimeout || (task.Timeout != "" && task.ActionTimeout() <= 0) {
		return fmt.Errorf("task %q: timeout must be a positive duration or integer seconds", task.Name)
	}
	if len(task.Block) > 0 && task.Loop != nil {
		return fmt.Errorf("task %q: loop is not supported on a block", task.Name)
	}
	// Non-positive retry delays retain the existing five-second default.
	if int64(task.Delay) > maxDurationSeconds {
		return fmt.Errorf("task %q: delay exceeds the supported duration range", task.Name)
	}
	if task.Async < 0 || int64(task.Async) > maxDurationSeconds {
		return fmt.Errorf("task %q: async must be non-negative seconds within the supported duration range", task.Name)
	}
	if task.Poll < 0 || int64(task.Poll) > maxDurationSeconds {
		return fmt.Errorf("task %q: poll must be non-negative seconds within the supported duration range", task.Name)
	}
	if task.Poll > 0 && task.Async == 0 {
		return fmt.Errorf("task %q: positive poll requires positive async", task.Name)
	}
	if task.Async > 0 {
		if len(task.Block) > 0 {
			return fmt.Errorf("task %q: blocks do not support async", task.Name)
		}
		// A launch is never retried. Conditions belong on the read-only status query.
		if task.Type == "shell" {
			// The detached worker has no terminal or prompt reader.
			for _, key := range []string{"expect_pairs", "end_prompt"} {
				if _, set := task.Args[key]; set {
					return fmt.Errorf("task %q: async shell does not support %s", task.Name, key)
				}
			}
			if task.Until != "" || task.Retries != 0 || task.Delay != 0 {
				return fmt.Errorf("task %q: async shell does not support until, retries or delay; use poll: 0 and retry async_status", task.Name)
			}
			if task.FailedWhen != "" || task.ChangedWhen != "" || len(task.Notify) > 0 {
				return fmt.Errorf("task %q: async shell does not support failed_when, changed_when or notify; use a follow-up task", task.Name)
			}
		} else if !extension.ValidID(task.Type) {
			return fmt.Errorf("task %q: %s does not support async (only shell supports async)", task.Name, task.Type)
		}
	}
	return nil
}
