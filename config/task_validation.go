package config

import (
	"fmt"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func validateTasks(tasks []Task, plugins map[string]extension.Selected) error {
	return taskValidator{plugins: plugins}.validate(tasks)
}

// ParseIncludedTasks checks the complete file before the executor publishes
// handlers or runs the first task. Plugin binding and argument rendering still
// belong to the running invocation, which may have a private registry snapshot.
func ParseIncludedTasks(data []byte) ([]Task, error) {
	tasks, err := ParseTaskList(data)
	if err != nil {
		return nil, err
	}
	if err := (taskValidator{dynamic: true}).validate(tasks); err != nil {
		return nil, err
	}
	return tasks, nil
}

type taskValidator struct {
	plugins map[string]extension.Selected
	dynamic bool
}

func (v taskValidator) validate(tasks []Task) error {
	for i := range tasks {
		task := &tasks[i]
		validateControls := task.validateExecutionControls
		if v.dynamic {
			validateControls = task.ValidateExecutionControls
		}
		if err := validateControls(); err != nil {
			return err
		}
		if err := ValidateConnection(task.Connection); err != nil {
			return fmt.Errorf("task %q: %w", task.Name, err)
		}
		if !v.dynamic && task.Name == "" {
			task.Name = fmt.Sprintf("Task %d", i)
		}
		if len(task.Compensate) > 0 {
			if task.Loop != nil || task.Async > 0 || task.DelegateTo != "" || len(task.Block) > 0 ||
				task.Type == "include_tasks" || task.Type == "include_vars" || task.Type == "include_role" {
				return fmt.Errorf("task %q: compensate requires a synchronous task on the current host", task.Name)
			}
			for _, action := range task.Compensate {
				if len(action.Compensate) > 0 || action.Loop != nil || action.Async > 0 || action.DelegateTo != "" ||
					action.RunOnce || action.IgnoreErrors || len(action.Block) > 0 || action.Type == "include_tasks" || action.Type == "include_vars" || action.Type == "include_role" {
					return fmt.Errorf("task %q: compensation steps must be synchronous tasks on the current host", task.Name)
				}
			}
			if err := v.validate(task.Compensate); err != nil {
				return fmt.Errorf("task %q compensation: %w", task.Name, err)
			}
		}

		if len(task.Block) > 0 {
			if err := v.validate(task.Block); err != nil {
				return err
			}
			if err := v.validate(task.Rescue); err != nil {
				return err
			}
			if err := v.validate(task.Always); err != nil {
				return err
			}
			continue
		}
		if len(task.Rescue) > 0 || len(task.Always) > 0 {
			return fmt.Errorf("task %q: rescue and always require a non-empty block", task.Name)
		}
		if task.Type == "include_tasks" || task.Type == "include_vars" {
			if file, ok := task.Args["file"].(string); !ok || file == "" {
				return fmt.Errorf("%s requires file", task.Type)
			}
			continue
		}
		if task.Type == "include_role" {
			rawName, ok := task.Args["name"]
			if !ok {
				return fmt.Errorf("task %q: include_role requires name", task.Name)
			}
			roleName, ok := rawName.(string)
			if !ok || strings.TrimSpace(roleName) == "" {
				return fmt.Errorf("task %q: include_role name must be a non-empty string", task.Name)
			}
			if !strings.Contains(roleName, "{{") && !ValidRoleName(roleName) {
				return fmt.Errorf("task %q: invalid role name %q", task.Name, roleName)
			}
			continue
		}
		if task.Type == "" {
			return fmt.Errorf("task %q: type is required", task.Name)
		}
		if v.dynamic {
			continue
		}
		if extension.ValidID(task.Type) {
			selected, ok := v.plugins[task.Type]
			if !ok {
				return fmt.Errorf("task %q: plugin %s has no pin in %s", task.Name, task.Type, extension.LockName)
			}
			if task.Async > 0 {
				return fmt.Errorf("task %q: external plugins do not support async", task.Name)
			}
			if err := selected.Bundle.ValidateDraft(task.Args); err != nil {
				return fmt.Errorf("task %q (%s): %w", task.Name, task.Type, err)
			}
			continue
		}
		if err := plugin.ValidateTask(task.Type, task.Args); err != nil {
			return fmt.Errorf("task %q: %w", task.Name, err)
		}
	}
	return nil
}
