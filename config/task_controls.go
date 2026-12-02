package config

import (
	"fmt"
	"math"
	"time"
)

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
	if task.invalidTimeout || (task.Timeout != "" && task.ActionTimeout() <= 0) {
		return fmt.Errorf("task %q: timeout must be a positive duration or integer seconds", task.Name)
	}
	if len(task.Block) > 0 && task.Loop != nil {
		return fmt.Errorf("task %q: loop is not supported on a block", task.Name)
	}
	return nil
}
