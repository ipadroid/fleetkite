package config

import (
	"fmt"
	"math"
	"time"

	"github.com/ipadroid/fleetkite/pkg/extension"
	"gopkg.in/yaml.v3"
)

var strictTaskControls = [...]string{
	"no_log", "become", "run_once", "async", "poll",
	"ignore_errors", "timeout", "retries", "delay",
}

// UnmarshalYAML preserves typed task decoding for static roles while checking
// controls that YAML would otherwise coerce or silently treat as absent.
func (task *Task) UnmarshalYAML(node *yaml.Node) error {
	type plainTask Task
	decodeErr := node.Decode((*plainTask)(task))
	var fields map[string]yaml.Node
	if err := node.Decode(&fields); err != nil {
		return err
	}
	controls := make(map[string]any, len(strictTaskControls))
	for _, key := range strictTaskControls {
		if field, ok := fields[key]; ok {
			var value any
			if err := field.Decode(&value); err != nil {
				return err
			}
			controls[key] = value
		}
	}
	task.readExecutionControls(controls)
	// Typed YAML errors omit the field name. Prefer the same task-specific
	// diagnostic as inline tasks, retaining unrelated decoding errors.
	if decodeErr != nil && (task.invalidControl != "" || task.invalidTimeout) {
		return task.validateExecutionControls()
	}
	return decodeErr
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
	if raw, ok := data["timeout"]; ok {
		task.Timeout, task.invalidTimeout = parseTaskTimeout(raw)
	}
}

func readTaskControl[T bool | int](task *Task, data map[string]any, key string) (T, bool) {
	raw, exists := data[key]
	value, ok := raw.(T)
	if exists && !ok && task.invalidControl == "" {
		task.invalidControl = fmt.Sprintf("%s must be of type %T", key, value)
	}
	return value, ok
}

func parseTaskTimeout(raw any) (string, bool) {
	switch value := raw.(type) {
	case int:
		if value > 0 && int64(value) <= math.MaxInt64/int64(time.Second) {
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
	const maxDurationSeconds = math.MaxInt64 / int64(time.Second)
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
	if task.Async > 0 {
		if len(task.Block) > 0 {
			return fmt.Errorf("task %q: blocks do not support async", task.Name)
		}
		if task.Type != "shell" && !extension.ValidID(task.Type) {
			return fmt.Errorf("task %q: %s does not support async (only shell supports async)", task.Name, task.Type)
		}
	}
	return nil
}
