package workflow

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/executor"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"gopkg.in/yaml.v3"
)

const MaxDocumentBytes = 1 << 20

type Target struct {
	IP     string   `json:"ip"`
	Port   int      `json:"port"`
	User   string   `json:"user"`
	Groups []string `json:"groups,omitempty"`
}

type Step struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Section    string `json:"section"`
	CheckMode  string `json:"check_mode"`
	Register   string `json:"register,omitempty"`
	Connection string `json:"connection,omitempty"`
}

type PlayPlan struct {
	Name       string   `json:"name"`
	Hosts      string   `json:"hosts"`
	Targets    []Target `json:"targets"`
	Connection string   `json:"connection,omitempty"`
	Steps      []Step   `json:"steps"`
}

type Inspection struct {
	Scope    string     `json:"scope"`
	Valid    bool       `json:"valid"`
	Plays    []PlayPlan `json:"plays"`
	Warnings []string   `json:"warnings,omitempty"`
}

func Inspect(cfg *config.Config, resolved bool, strict bool) (Inspection, error) {
	return InspectWithTags(cfg, resolved, strict, config.TaskTags{})
}

func InspectWithTags(cfg *config.Config, resolved bool, strict bool, filter config.TaskTags) (Inspection, error) {
	result := Inspection{Scope: "inline", Valid: true, Plays: []PlayPlan{}}
	if resolved {
		result.Scope = "resolved"
		result.Warnings = append(result.Warnings, cfg.InventoryWarnings...)
	}
	if err := cfg.ValidatePlayTasks(); err != nil {
		return result, err
	}
	plugins, err := cfg.ResolvePlugins(false)
	if err != nil {
		return result, err
	}
	if !resolved && len(cfg.Roles) > 0 {
		result.Warnings = append(result.Warnings, "Inline validation does not load roles.")
	}
	for _, play := range cfg.Plays {
		p := PlayPlan{Name: play.Name, Hosts: play.Hosts, Steps: []Step{}, Connection: play.Connection}
		local := play.Connection == "local"
		if resolved {
			p.Targets = []Target{}
			for _, server := range executor.MatchExecutionTargets(cfg, play.Hosts) {
				server := cfg.GetEffectiveServer(server)
				groups := slices.Clone(server.Groups)
				slices.Sort(groups)
				p.Targets = append(p.Targets, Target{server.IP, server.Port, server.User, groups})
			}
			slices.SortFunc(p.Targets, func(a, b Target) int {
				return cmp.Or(cmp.Compare(a.IP, b.IP), cmp.Compare(a.Port, b.Port), cmp.Compare(a.User, b.User))
			})
			if len(p.Targets) == 0 {
				result.Warnings = append(result.Warnings, fmt.Sprintf("Play %q currently matches no targets.", play.Name))
			}
		} else if len(play.Roles) > 0 {
			result.Warnings = append(result.Warnings, fmt.Sprintf("Play %q references roles that were not loaded.", play.Name))
		}
		for _, section := range []struct {
			name  string
			tasks []config.Task
		}{{"tasks", play.Tasks}, {"handlers", play.Handlers}} {
			if err := walkTasks(&p, &result, section.name, section.tasks, strict, plugins, filter, nil, true, section.name == "handlers"); err != nil {
				return result, err
			}
		}
		for _, step := range p.Steps {
			local = local || step.Connection == "local"
		}
		if local {
			result.Warnings = append(result.Warnings, fmt.Sprintf("Play %q includes local execution on the controller.", play.Name))
		}
		result.Plays = append(result.Plays, p)
	}
	return result, nil
}

func walkTasks(plan *PlayPlan, result *Inspection, section string, tasks []config.Task, strict bool, plugins map[string]extension.Selected, filter config.TaskTags, inherited []string, parentVisible, conditional bool) error {
	for _, task := range tasks {
		task = config.InheritTags(task, inherited)
		visible := filter.Visit(task)
		if section == "handlers" {
			visible = !filter.Skipped(task)
		} else if conditional {
			visible = true
		}
		visible = visible && parentVisible
		step := Step{Name: task.Name, Type: task.Type, Register: task.Register, Section: section, Connection: task.Connection}
		if len(task.Block) != 0 {
			step.Type, step.CheckMode = "block", "inherits task behavior"
		} else if selected, ok := plugins[task.Type]; ok {
			step.CheckMode = ExternalPluginInfo(selected.Bundle).CheckMode
		} else if entry, ok := DescribePlugin(task.Type); ok {
			step.CheckMode = entry.CheckMode
			if task.Async > 0 {
				step.CheckMode = "skipped (async)"
			}
			if err := PluginArgumentError(task); err != nil {
				if strict {
					return err
				}
				result.Warnings = append(result.Warnings, err.Error())
			}
			if entry.Kind == "directive" {
				result.Warnings = append(result.Warnings, fmt.Sprintf("%q is resolved at runtime.", task.Name))
			}
		}
		if task.Register != "" && strings.HasPrefix(step.CheckMode, "skipped") {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("Check mode skips %q; its result variable %q is unavailable.", task.Name, task.Register))
		}
		if visible {
			plan.Steps = append(plan.Steps, step)
		}
		for _, nested := range []struct {
			name  string
			tasks []config.Task
		}{{"block", task.Block}, {"rescue", task.Rescue}, {"always", task.Always}, {"compensate", task.Compensate}} {
			if err := walkTasks(plan, result, section+"/"+nested.name, nested.tasks, strict, plugins,
				filter, task.Tags, visible, nested.name == "compensate" || conditional && section != "handlers"); err != nil {
				return err
			}
		}
	}
	return nil
}

// ValidateInline checks only the supplied document. It resolves no local files
// or inventory and does not start any remote connections.
func ValidateInline(document string) (Inspection, error) {
	return ValidateInlineWithTags(document, config.TaskTags{})
}

func ValidateInlineWithTags(document string, filter config.TaskTags) (Inspection, error) {
	if len(document) > MaxDocumentBytes {
		return Inspection{}, fmt.Errorf("playbook exceeds 1 MiB")
	}
	if err := CheckStructure(document); err != nil {
		return Inspection{}, err
	}
	cfg, err := config.ParseInlineDocument(document)
	if err != nil {
		return Inspection{}, err
	}
	return InspectWithTags(cfg, false, true, filter)
}

// CheckStructure reports malformed fields that the legacy loader may ignore.
func CheckStructure(document string) error {
	var root any
	if err := yaml.Unmarshal([]byte(document), &root); err != nil {
		return err
	}
	var plays []any
	switch value := root.(type) {
	case []any:
		plays = value
	case map[string]any:
		if err := checkTaskSections(value, "playbook"); err != nil {
			return err
		}
		if raw, ok := value["plays"]; ok {
			var valid bool
			plays, valid = raw.([]any)
			if !valid {
				return fmt.Errorf("plays must be a list")
			}
		}
	default:
		return fmt.Errorf("playbook must be a mapping or a play list")
	}
	for i, raw := range plays {
		play, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("plays[%d] must be a mapping", i)
		}
		if value, ok := play["hosts"]; ok {
			if _, ok := value.(string); !ok {
				return fmt.Errorf("plays[%d].hosts must be a string selector", i)
			}
		}
		if err := checkTaskSections(play, fmt.Sprintf("plays[%d]", i)); err != nil {
			return err
		}
	}
	return nil
}

func checkTaskSections(root map[string]any, path string) error {
	for _, key := range []string{"tasks", "handlers", "block", "rescue", "always", "compensate"} {
		raw, ok := root[key]
		if !ok {
			continue
		}
		list, ok := raw.([]any)
		if !ok {
			return fmt.Errorf("%s.%s must be a list of tasks", path, key)
		}
		for i, item := range list {
			taskPath := fmt.Sprintf("%s.%s[%d]", path, key, i)
			task, ok := item.(map[string]any)
			if !ok {
				return fmt.Errorf("%s must be a task mapping", taskPath)
			}
			if args, ok := task["args"]; ok {
				if _, ok := args.(map[string]any); !ok {
					return fmt.Errorf("%s.args must be a mapping", taskPath)
				}
			}
			if err := checkTaskSections(task, taskPath); err != nil {
				return err
			}
		}
	}
	return nil
}
