package sdk

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/executor"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/sdk/store"
	"gopkg.in/yaml.v3"
)

// ProjectCheckIssue identifies a source location, never a task's argument values.
type ProjectCheckIssue struct {
	Location string `json:"location"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

// ProjectCheckReport counts static task occurrences, not host or loop executions.
// Approved and AddedPermissions describe a candidate plugin only.
type ProjectCheckReport struct {
	Checked          int                 `json:"checked"`
	Issues           []ProjectCheckIssue `json:"issues"`
	AddedPermissions []string            `json:"addedPermissions"`
	Approved         bool                `json:"approved"`
}

func newProjectCheck() ProjectCheckReport {
	return ProjectCheckReport{Issues: []ProjectCheckIssue{}, AddedPermissions: []string{}}
}

func (r *ProjectCheckReport) add(location, severity, message string) {
	// Never let an earlier flood of warnings hide a blocking result.
	const limit = 200
	if len(r.Issues) >= limit {
		if len(r.Issues) == limit {
			r.Issues = append(r.Issues, ProjectCheckIssue{"project", "error", "Issue limit exceeded. Review the project before continuing."})
		}
		return
	}
	r.Issues = append(r.Issues, ProjectCheckIssue{location, severity, message})
}

func (r *ProjectCheckReport) HasErrors() bool {
	return slices.ContainsFunc(r.Issues, func(i ProjectCheckIssue) bool { return i.Severity == "error" })
}

// PreviewPluginChange verifies the exact candidate without modifying pins or approvals.
func (a *FleetKite) PreviewPluginChange(projectID int64, id, digest string) (ProjectCheckReport, error) {
	report := newProjectCheck()
	if !extension.ValidID(id) || digest == "" {
		return report, errors.New("an exact plugin and digest are required")
	}
	project, err := a.store.GetProject(projectID)
	if err != nil {
		return report, err
	}
	packages := extension.Store(a.store.DataDir())
	next, err := packages.Select(id, "", digest)
	if err != nil {
		return report, err
	}
	lock, err := extension.ReadLock(a.pluginProjectDirectory(project))
	if err != nil {
		return report, errors.New("cannot read project plugin lock")
	}
	var previous []string
	if pin, ok := lock.Plugins[id]; ok {
		old, err := packages.Select(id, pin.Version, pin.Digest)
		if err != nil {
			report.add(extension.LockName, "warning", "Previous package unavailable. Review all requested permissions.")
		} else {
			previous = old.Manifest.Permissions
		}
	}
	for _, permission := range next.Manifest.Permissions {
		if !slices.Contains(previous, permission) {
			report.AddedPermissions = append(report.AddedPermissions, permission)
		}
	}
	slices.Sort(report.AddedPermissions)
	approvals, err := packages.Approvals([]extension.VerifiedBundle{next})
	if err != nil {
		return report, errors.New("cannot read plugin approvals")
	}
	_, report.Approved = approvals[next.Digest]
	source, err := a.checkSource(project)
	if err != nil {
		return report, err
	}
	a.scanProjectTasks(projectID, source, func(location string, task config.Task) {
		if task.Type != id {
			return
		}
		report.Checked++
		report.checkArguments(location, task, next)
	}, report.add)
	return report, nil
}

// Older projects can store plays and tasks as database rows instead of YAML.
func (a *FleetKite) checkSource(project *store.Project) (string, error) {
	if strings.TrimSpace(project.Config) != "" {
		return project.Config, nil
	}
	root, err := a.Runner().projectConfigRoot(project, &store.GlobalConfig{})
	if err != nil {
		return "", errors.New("no readable project configuration")
	}
	data, err := yaml.Marshal(root)
	return string(data), err
}

func (r *ProjectCheckReport) checkArguments(location string, task config.Task, bundle extension.VerifiedBundle) {
	if issues := bundle.DraftIssues(task.Args); len(issues) > 0 {
		// Only show keys declared by the schema. Raw messages and arbitrary
		// JSON pointers can contain user-provided values or sensitive map keys.
		field := incompatibleField(bundle.Manifest.ArgsSchema, task.Args, issues)
		if field != "" {
			location += ".args." + field
		}
		r.add(location, "error", task.Type+": incompatible plugin arguments. Review the task against this version.")
	} else if extension.ContainsDraftTemplate(task.Args) {
		r.add(location, "deferred", "Template arguments require validation after rendering.")
	}
}

var reportFieldName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_.-]{0,79}$`)

func incompatibleField(schema, args map[string]any, issues []extension.PluginDraftIssue) string {
	properties, _ := schema["properties"].(map[string]any)
	required, _ := schema["required"].([]any)
	for _, value := range required {
		key, _ := value.(string)
		if _, found := args[key]; !found && reportFieldName.MatchString(key) {
			return key
		}
	}
	for _, issue := range issues {
		key, _, _ := strings.Cut(strings.TrimPrefix(issue.Path, "/"), "/")
		if _, ok := properties[key]; ok && reportFieldName.MatchString(key) {
			return key
		}
	}
	return ""
}

// PreflightProject only reads the saved project and local metadata. It does not
// execute inventory scripts, render templates, contact hosts or invoke plugins.
func (a *FleetKite) PreflightProject(projectID int64) (ProjectCheckReport, error) {
	report := newProjectCheck()
	project, err := a.store.GetProject(projectID)
	if err != nil {
		return report, err
	}
	source, err := a.checkSource(project)
	if err != nil {
		return report, err
	}
	defaults, err := a.store.GetGlobalConfig()
	if err != nil {
		return report, err
	}
	runner := a.Runner()
	base, err := runner.projectWorkspace(project, defaults)
	if err != nil {
		return report, errors.New("cannot open project workspace")
	}
	root, err := runner.projectConfigRoot(project, defaults)
	if err != nil {
		report.add("playbook.yml", "error", "Invalid project configuration.")
		return report, nil
	}
	report.checkTargets(runner, root)
	cfg, err := config.ParseInlineDocument(source)
	if err != nil {
		report.add("playbook.yml", "error", "Invalid playbook structure or control fields.")
		return report, nil
	}
	global, _ := root["global"].(map[string]any)
	if become, ok := global["become"].(bool); ok {
		cfg.Global.Become = become
		if become {
			report.add("global.become", "warning", "Privilege escalation enabled by default.")
		}
	}
	if err := cfg.ValidateDraftStructure(); err != nil {
		report.add("playbook.yml", "error", "Invalid task or connection. Check the YAML draft for details.")
	}
	lock, lockErr := extension.ReadLock(a.pluginProjectDirectory(project))
	if lockErr != nil {
		report.add(extension.LockName, "error", "Cannot read the plugin lock.")
	}
	packages := extension.Store(a.store.DataDir())
	resolver := packages.NewResolver(lock, false)
	execution := packages.NewResolver(lock, true)
	verified := make(map[string]bool)
	a.scanProjectTasks(projectID, source, func(location string, task config.Task) {
		report.Checked++
		if field, err := task.ValidateConditionSyntax(); err != nil {
			report.add(location+"."+field, "error", err.Error())
		}
		if !extension.ValidID(task.Type) {
			report.checkBuiltin(location, task, base, a.privateRoleWorkspace(project))
			return
		}
		if lockErr != nil {
			return
		}
		if _, pinned := lock.Plugins[task.Type]; !pinned {
			report.add(location, "error", task.Type+": missing project pin.")
			return
		}
		selected, err := resolver.Resolve(task.Type)
		if err != nil {
			report.add(location, "error", task.Type+": pinned package missing or invalid.")
			return
		}
		if !verified[task.Type] {
			if _, err := execution.Resolve(task.Type); err != nil {
				report.add(location, "error", task.Type+": approval missing or invalid.")
			}
			verified[task.Type] = true
		}
		report.checkArguments(location, task, selected.Bundle)
	}, report.add)
	if len(cfg.Plays) == 0 && len(cfg.Roles) == 0 {
		report.add("playbook.yml", "error", "No plays or tasks defined.")
	} else if report.Checked == 0 {
		report.add("playbook.yml", "warning", "No static tasks found.")
	}
	return report, nil
}

func (r *ProjectCheckReport) checkTargets(runner *ExecutionRunner, root map[string]any) {
	cfg, err := config.ResolveTargetInventory(root)
	if err != nil {
		r.add("playbook.yml", "error", "Invalid inventory or host configuration.")
		return
	}
	if len(cfg.Servers) == 0 {
		cfg.Servers, err = runner.assetServers()
		if err != nil {
			r.add("inventory", "error", "Cannot resolve asset inventory or SSH credentials.")
			return
		}
	}
	if len(cfg.Plays) == 0 {
		cfg.Plays = []config.Play{{Hosts: "all"}}
	}
	for i, server := range cfg.Servers {
		if server.IP == "" || config.ValidateConnection(server.Connection) != nil {
			r.add(fmt.Sprintf("servers[%d]", i), "error", "Invalid host address or connection mode.")
		}
	}
	matched := false
	for i, play := range cfg.Plays {
		location := fmt.Sprintf("plays[%d].hosts", i)
		if play.Hosts == "" {
			r.add(location, "error", "Missing target selector.")
			continue
		}
		if len(executor.MatchTargets(cfg, play.Hosts)) == 0 {
			r.add(location, "warning", "Play selects no hosts.")
			continue
		}
		matched = true
		if len(executor.UnmatchedTargets(cfg, play.Hosts)) > 0 {
			r.add(location, "warning", "Some target selectors did not match.")
		}
	}
	if !matched {
		r.add("inventory", "error", "No matching hosts.")
	}
}

func (r *ProjectCheckReport) checkBuiltin(location string, task config.Task, base, private string) {
	if task.Become != nil && *task.Become {
		r.add(location, "warning", "Task explicitly requests privilege escalation.")
	}
	if len(task.Block) > 0 {
		return
	}
	// Check each included leaf once, independent of the outer document.
	task.Compensate = nil
	if err := (&config.Config{Tasks: []config.Task{task}}).ValidateDraftStructure(); err != nil {
		r.add(location, "error", "Invalid task arguments or controls.")
		return
	}
	switch task.Type {
	case "apt", "yum", "dnf", "user", "file", "cron", "docker", "podman", "lineinfile":
		if task.Args["state"] == "absent" {
			r.add(location, "warning", "Task requests removal.")
		}
	case "git", "get_url":
		if force, _ := config.GetBoolArg(task.Args, "force", false); force {
			r.add(location, "warning", "Task enables force.")
		}
	}
	var key string
	var directory bool
	switch task.Type {
	case "include_vars":
		key = "file"
	case "template":
		key = "src"
	case "transfer_file":
		direction, _ := task.Args["direction"].(string)
		if direction == "download" {
			return
		}
		if strings.Contains(direction, "{{") {
			r.add(location, "deferred", "Source depends on runtime values.")
			return
		}
		key = "local_path"
		var err error
		directory, err = config.GetBoolArg(task.Args, "recursive", false)
		if err != nil {
			r.add(location, "deferred", "Source depends on runtime values.")
			return
		}
	case "unarchive":
		remote, err := config.GetBoolArg(task.Args, "remote_src", false)
		if err != nil {
			r.add(location, "deferred", "Source depends on runtime values.")
			return
		}
		if remote {
			return
		}
		key = "src"
	default:
		return
	}
	name, _ := task.Args[key].(string)
	if task.SourceDir != "" {
		base = task.SourceDir
	}
	if !filepath.IsLocal(name) || strings.HasPrefix(name, "~") || strings.Contains(name, "{{") || strings.Contains(name, "${") {
		r.add(location, "deferred", "Dynamic or external source was not inspected.")
		return
	}
	// Use the same include_vars search order as resolveIncludePath.
	candidates := []string{base}
	if task.Type == "include_vars" {
		if task.RoleDir != "" {
			candidates = []string{filepath.Join(task.RoleDir, "vars"), task.TaskFileDir, task.RoleDir}
		} else if task.SourceDir == "" && private != "" {
			candidates = []string{private, base}
		}
	}
	for _, dir := range candidates {
		if dir == "" {
			continue
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			continue
		}
		info, statErr := root.Stat(name)
		root.Close()
		if statErr == nil && (directory && info.IsDir() || !directory && info.Mode().IsRegular()) {
			return
		}
	}
	r.add(location, "error", "Local source missing, inaccessible or wrong type.")
}
