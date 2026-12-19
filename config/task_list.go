package config

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// ParseTaskList decodes the whole file before exposing any of its tasks.
// Control validation is separate so callers can inspect unvalidated drafts.
func ParseTaskList(data []byte) ([]Task, error) {
	var items []any
	if err := yaml.Unmarshal(data, &items); err != nil {
		return nil, err
	}
	return parseObjects("tasks", items, parseTask)
}

func parseExecutionLists(data map[string]any, tasks, handlers *[]Task, roles *[]string) error {
	var err error
	if *tasks, err = parseObjects("tasks", data["tasks"], parseTask); err != nil {
		return err
	}
	if *handlers, err = parseObjects("handlers", data["handlers"], parseTask); err != nil {
		return err
	}
	*roles, err = parseStrings("roles", data["roles"])
	return err
}

// Optional lists can be omitted or null, including nil slices encoded by JSON.
// Never drop a malformed element or return a partially decoded list.
func parseObjects[T any](key string, raw any, parse func(map[string]any) (T, error)) ([]T, error) {
	if raw == nil {
		return nil, nil
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("%s must be a list of objects", key)
	}
	var out []T
	for i, item := range items {
		fields, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s[%d] must be an object", key, i)
		}
		value, err := parse(fields)
		if err != nil {
			return nil, fmt.Errorf("%s[%d].%w", key, i, err)
		}
		out = append(out, value)
	}
	return out, nil
}

func parseStrings(key string, raw any) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("%s must be a list of strings", key)
	}
	var out []string
	for i, item := range items {
		value, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("%s[%d] must be a string", key, i)
		}
		out = append(out, value)
	}
	return out, nil
}

func parseTask(data map[string]any) (Task, error) {
	task := Task{Connection: ReadConnection(data), When: data["when"], Loop: data["loop"]}
	task.readExecutionControls(data)
	for _, field := range []struct {
		key string
		dst *string
	}{
		{"name", &task.Name}, {"type", &task.Type}, {"register", &task.Register},
		{"delegate_to", &task.DelegateTo}, {"become_method", &task.BecomeMethod},
		{"become_user", &task.BecomeUser}, {"become_password", &task.BecomePassword},
	} {
		if raw := data[field.key]; raw != nil {
			value, ok := raw.(string)
			if !ok {
				return Task{}, fmt.Errorf("%s must be a string", field.key)
			}
			*field.dst = value
		}
	}
	if raw := data["diff"]; raw != nil {
		v, ok := raw.(bool)
		if !ok {
			return Task{}, fmt.Errorf("diff must be a boolean")
		}
		task.Diff = &v
	}
	if raw := data["args"]; raw != nil {
		args, ok := raw.(map[string]any)
		if !ok {
			return Task{}, fmt.Errorf("args must be an object")
		}
		task.Args = args
	}
	if raw := data["loop_control"]; raw != nil {
		fields, ok := raw.(map[string]any)
		if !ok {
			return Task{}, fmt.Errorf("loop_control must be an object")
		}
		task.LoopControl = &LoopControl{}
		if v := fields["indexed_items"]; v != nil {
			if task.LoopControl.IndexedItems, ok = v.(bool); !ok {
				return Task{}, fmt.Errorf("loop_control.indexed_items must be a boolean")
			}
		}
		if v := fields["label"]; v != nil {
			if task.LoopControl.Label, ok = v.(string); !ok {
				return Task{}, fmt.Errorf("loop_control.label must be a string")
			}
		}
	}
	var err error
	if task.Tags, err = parseStrings("tags", data["tags"]); err != nil {
		return Task{}, err
	}
	if task.Notify, err = parseStrings("notify", data["notify"]); err != nil {
		return Task{}, err
	}
	for _, field := range []struct {
		key string
		dst *[]Task
	}{
		{"block", &task.Block}, {"rescue", &task.Rescue}, {"always", &task.Always}, {"compensate", &task.Compensate},
	} {
		raw, exists := data[field.key]
		if !exists {
			continue
		}
		if raw == nil {
			return Task{}, fmt.Errorf("%s must be a list of tasks", field.key)
		}
		if *field.dst, err = parseObjects(field.key, raw, parseTask); err != nil {
			return Task{}, err
		}
	}
	return task, nil
}
