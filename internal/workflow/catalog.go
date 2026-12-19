package workflow

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	_ "github.com/ipadroid/fleetkite/plugins"
)

type Argument struct {
	Name        string   `json:"name"`
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Required    bool     `json:"required,omitempty"`
	Default     any      `json:"default,omitempty"`
	Values      []string `json:"values,omitempty"`
}

type PluginInfo struct {
	Manifest    *extension.Manifest `json:"manifest,omitempty"`
	Version     string              `json:"version,omitempty"`
	SHA256      string              `json:"sha256,omitempty"`
	Publisher   string              `json:"publisher,omitempty"`
	Name        string              `json:"name"`
	Description string              `json:"description"`
	Kind        string              `json:"kind"`
	CheckMode   string              `json:"check_mode"`
	Diff        bool                `json:"diff"`
	Arguments   []Argument          `json:"arguments"`
	Example     map[string]any      `json:"example"`
	Notes       string              `json:"notes,omitempty"`
}

func arg(name, kind, description string) Argument {
	return Argument{Name: name, Type: kind, Description: description}
}
func required(name, kind, description string) Argument {
	a := arg(name, kind, description)
	a.Required = true
	return a
}
func optional(name, kind string, value any, description string) Argument {
	a := arg(name, kind, description)
	a.Default = value
	return a
}
func choices(name, value string, values ...string) Argument {
	return Argument{Name: name, Type: "string", Description: "Desired state or operation.", Default: value, Values: values}
}
func info(description string, example map[string]any, args ...Argument) PluginInfo {
	if example == nil {
		example = map[string]any{}
	}
	if args == nil {
		args = []Argument{}
	}
	return PluginInfo{Description: description, Arguments: args, Example: map[string]any{"args": example}}
}

var pathArg = required("path", "string", "Remote filesystem path.")
var packageArgs = []Argument{
	required("name", "string", "Package name. apt also accepts a local .deb path on the target."),
	choices("state", "present", "present", "absent"),
	optional("update_cache", "boolean", false, "Refresh package metadata before a change. Accepts booleans and yes/no."),
}
var filePermissions = []Argument{
	arg("mode", "string", "Octal mode as a quoted string, for example '0644'."),
	arg("owner", "string", "Remote owner."),
	arg("group", "string", "Remote group."),
}
var serviceArgs = []Argument{
	required("name", "string", "Remote service or systemd unit name."),
	choices("state", "", "started", "stopped", "restarted", "reloaded"),
	arg("enabled", "boolean", "Whether to enable startup at boot. Omit to leave it unchanged."),
}
var containerArgs = []Argument{
	required("name", "string", "Container name."),
	arg("image", "string", "Container image. Provide for state started."),
	choices("state", "started", "started", "stopped", "absent"),
	arg("ports", "array of strings", "Published port mappings."),
	arg("env", "object", "Container environment values."),
}

var catalogue = map[string]PluginInfo{
	"apt": info("Install or remove a Debian-family package.", map[string]any{"name": "ca-certificates", "state": "present"}, packageArgs...),
	"assert": info("Require one or more CEL expressions to be true.", map[string]any{"that": []string{"true"}},
		required("that", "string or array of strings", "One CEL expression or a list of expressions."),
		arg("success_msg", "string", "Message on success."), arg("fail_msg", "string", "Message on failure."),
		optional("quiet", "boolean", false, "Suppress the default success message.")),
	"async_status": info("Query the status and output of a detached async task on the target.", map[string]any{"jid": "fleetkite_async_1700000000000000000"},
		required("jid", "string", "Job ID returned by an async task with poll: 0 (fleetkite_async_<nanoseconds>).")),
	"cron": info("Manage a named crontab entry.", map[string]any{"name": "fleetkite-example", "state": "absent"},
		required("name", "string", "FleetKite crontab entry name."), arg("job", "string", "Command required when state is present."),
		optional("minute", "string", "*", "Cron minute."), optional("hour", "string", "*", "Cron hour."),
		optional("day", "string", "*", "Day of month."), optional("month", "string", "*", "Cron month."),
		optional("weekday", "string", "*", "Day of week."), arg("user", "string", "Crontab owner. Omit for the current user."),
		choices("state", "present", "present", "absent"), optional("disabled", "boolean", false, "Keep the entry commented out.")),
	"debug": info("Print a message or variable.", map[string]any{"msg": "Hello from FleetKite"},
		arg("msg", "string", "Message."), arg("var", "string", "Variable name or dotted path."),
		optional("verbosity", "integer or string", 0, "Nonnegative integer. Positive values skip the message.")),
	"docker": info("Start, stop, or remove a Docker container.", map[string]any{"name": "fleetkite-example", "image": "nginx:alpine"}, containerArgs...),
	"expect": info("Respond to known prompts in an interactive command.", map[string]any{"command": "printf 'Ready\\n'", "responses": map[string]any{}},
		required("command", "string", "Remote command."), required("responses", "object", "Map regular expressions to string responses."),
		optional("timeout", "integer or string", 30, "Positive timeout in seconds, also accepted as decimal text."), arg("end_prompt", "string", "Completion prompt pattern."),
		arg("chdir", "string", "Remote working directory."), arg("output_var", "string", "Variable to receive output.")),
	"fail": info("Fail a task with an explicit message.", map[string]any{"msg": "Required configuration is missing"},
		arg("msg", "string", "Failure message."), arg("when", "string", "Plugin-local condition. Prefer task-level when.")),
	"file": info("Manage paths and their permissions.", map[string]any{"path": "/tmp/fleetkite-example", "state": "directory"},
		append([]Argument{pathArg, choices("state", "file", "file", "directory", "touch", "absent")}, filePermissions...)...),
	"get_url": info("Download a URL to the target.", map[string]any{"url": "https://example.com/", "dest": "/tmp/fleetkite-example.html"},
		append([]Argument{required("url", "string", "HTTP or HTTPS URL."), required("dest", "string", "Remote destination file."),
			arg("checksum", "string", "Expected checksum, for example sha256:<hex>."),
			optional("force", "boolean", false, "Download even if the destination already exists."),
			optional("timeout", "integer or string", 30, "Positive whole seconds or a decimal string."), arg("headers", "object or string", "Map of headers or a single header line.")}, filePermissions...)...),
	"git": info("Clone or update a Git checkout on the target.", map[string]any{"repo": "https://example.com/example.git", "dest": "/tmp/fleetkite-example"},
		required("repo", "string", "Repository URL or remote-local path."), required("dest", "string", "Remote checkout directory."),
		optional("version", "string", "HEAD", "Git branch, tag or revision."), optional("force", "boolean", false, "Reset local changes before updating.")),
	"http": info("Probe a service or send an HTTP request from the control host or an SSH target.", map[string]any{"url": "http://127.0.0.1:8080/healthz", "location": "target"},
		required("url", "string", "HTTP(S) endpoint. Do not put credentials in the URL."),
		choices("method", "GET", "GET", "HEAD", "OPTIONS", "POST", "PUT", "PATCH", "DELETE"),
		choices("location", "control", "control", "target"), arg("headers", "object", "Map from header name to string value."),
		optional("status_code", "integer or string or array of status codes", 200, "One to 100 HTTP codes from 100 to 599. Decimal strings are accepted."),
		optional("timeout", "integer or string", 10, "Whole seconds from 1 to 600, also accepted as decimal text."),
		choices("body_format", "text", "text", "json"), optional("return_content", "boolean", false, "Expose raw response content in the registered result."),
		arg("json_body", "any", "JSON body for a write method.")),
	"include_role": info("Load and run a role's tasks, variables, and handlers at execution time.", map[string]any{"name": "common", "tasks_from": "main"},
		required("name", "string", "Role name."),
		optional("tasks_from", "string", "main", "Task file under roles/<name>/tasks/ without requiring a .yml/.yaml suffix."),
		arg("vars_from", "string", "Variable file under roles/<name>/vars/."),
		arg("handlers_from", "string", "Handler file under roles/<name>/handlers/.")),
	"include_tasks": info("Load a YAML task list when execution reaches this step.", map[string]any{"file": "tasks/check.yml"},
		required("file", "string", "Task file. Relative paths are based on the current task source.")),
	"include_vars": info("Merge variables from a YAML mapping at execution time.", map[string]any{"file": "vars/defaults.yml"},
		required("file", "string", "Variable file. Relative paths are based on the current task source.")),
	"lineinfile": info("Ensure a line is present or remove matching lines.", map[string]any{"path": "/tmp/fleetkite-example.conf", "line": "enabled=true", "create": true},
		append([]Argument{pathArg, arg("line", "string", "Required when state is present."),
			arg("regexp", "string", "Go regular expression for the target line."),
			choices("state", "present", "present", "absent"), optional("create", "boolean", false, "Allow creating a missing file."),
			optional("backup", "boolean", false, "Save the previous content before replacing the file."),
			arg("insertafter", "string", "Insertion pattern or EOF."), arg("insertbefore", "string", "Insertion pattern or BOF.")}, filePermissions...)...),
	"podman":  info("Start, stop, or remove a Podman container.", map[string]any{"name": "fleetkite-example", "image": "docker.io/library/nginx:alpine"}, containerArgs...),
	"service": info("Manage a service and its startup state.", map[string]any{"name": "nginx", "state": "started"}, serviceArgs...),
	"set_fact": info("Store arbitrary named values for subsequent tasks on this host.", map[string]any{"maintenance": true},
		optional("cacheable", "boolean", false, "Allow the assigned facts to be cached."), arg("*", "any", "Supply at least one fact. Each name becomes a variable and keeps its value type.")),
	"setup": info("Collect Linux system facts into fleetkite_* variables.", nil),
	"shell": info("Run a command via SSH and return stdout and the exit code.", map[string]any{"command": "printf 'hello\\n'"},
		required("command", "string", "Remote command."),
		arg("expect_pairs", "array of objects", "Synchronous SSH only. Each entry needs a prompt regex and a string answer."),
		optional("end_prompt", "string", "[#$]\\s*$", "Synchronous SSH completion pattern. Omit for detached jobs.")),
	"stat": info("Read remote file metadata.", map[string]any{"path": "/etc/os-release"}, pathArg,
		optional("get_checksum", "boolean", false, "Calculate SHA-256."), optional("get_md5", "boolean", false, "Calculate MD5."),
		optional("follow", "boolean", false, "Follow symbolic links.")),
	"systemd": info("Manage a systemd unit on the target.", map[string]any{"name": "nginx.service", "state": "started"},
		append(append([]Argument{arg("name", "string", "Systemd unit name. Omit only for a standalone daemon reload.")}, serviceArgs[1:]...), optional("daemon_reload", "boolean", false, "Reload systemd unit definitions."))...),
	"template": info("Render a controller-side template to a remote file.", map[string]any{"src": "templates/example.j2", "dest": "/tmp/fleetkite-example.conf"},
		required("src", "string", "Local template source."), required("dest", "string", "Remote destination."),
		filePermissions[0], filePermissions[1], filePermissions[2],
		choices("engine", "default", "default", "gotmpl"), arg("delimiters", "array of strings", "Custom opening and closing Go template delimiters.")),
	"transfer_file": info("Upload or download a file over SFTP.", map[string]any{"local_path": "artifacts/os-release", "remote_path": "/etc/os-release", "direction": "download"},
		required("local_path", "string", "Controller-side path."), required("remote_path", "string", "Absolute path on the target."),
		choices("direction", "upload", "upload", "download"),
		optional("recursive", "boolean", false, "Upload a workspace directory."),
		Argument{Name: "compression", Type: "string", Default: "none", Values: []string{"none", "gzip"},
			Description: "Use gzip only for recursive uploads where saving bandwidth matters."},
		arg("exclude", "array of strings", "Exclude matching names or workspace-relative paths during recursive upload."),
		filePermissions[0], filePermissions[1], filePermissions[2]),
	"unarchive": info("Extract an archive into a remote directory.", map[string]any{"src": "app.tar.gz", "dest": "/tmp/fleetkite-example"},
		append([]Argument{required("src", "string", "Archive path."), required("dest", "string", "Remote destination directory."),
			optional("remote_src", "boolean", false, "Read src on the target instead of uploading it."),
			arg("creates", "string", "Skip when this remote path already exists."), arg("extra_opts", "string", "Additional archive tool options.")},
			filePermissions...)...),
	"user": info("Create, update, or remove a Linux account.", map[string]any{"name": "fleetkite-demo", "state": "present", "create_home": false},
		required("name", "string", "Target account name."), choices("state", "present", "present", "absent"),
		arg("uid", "integer or string", "Numeric user ID."), arg("group", "string", "Primary group."),
		arg("groups", "array of strings", "Supplementary groups. Omit to preserve existing membership."),
		arg("shell", "string", "Login shell."), arg("home", "string", "Home directory."),
		arg("comment", "string", "Account description."), optional("create_home", "boolean", true, "Create the home directory."),
		optional("remove", "boolean", false, "Also remove the home directory when the account is removed."),
		arg("password", "string", "Account password hash. Prefer a Vault reference.")),
	"wait_for": info("Wait for a TCP port or remote file condition.", map[string]any{"path": "/etc/os-release", "state": "present"},
		arg("host", "string", "Endpoint for TCP checks. Defaults to 127.0.0.1 from the target."),
		arg("port", "integer or string", "TCP port from 1 to 65535. Omit to use the default probes for a host."), arg("path", "string", "Remote file to check."),
		choices("state", "started", "started", "stopped", "present", "absent"),
		optional("timeout", "integer or string", 300, "Nonnegative seconds. Zero checks once."), optional("delay", "integer or string", 0, "Nonnegative initial delay in seconds."),
		arg("search_regex", "string", "Required file content pattern."), arg("exclude_regex", "string", "Forbidden file content pattern.")),
	"yum": info("Install or remove a Red Hat-family package.", map[string]any{"name": "ca-certificates", "state": "present"},
		required("name", "string", "Package name."), choices("state", "present", "present", "absent"),
		optional("update_cache", "boolean", false, "Refresh package metadata before a change. Accepts booleans and yes/no.")),
	"dnf": info("Install or remove a Red Hat-family package using the available DNF or YUM frontend.", map[string]any{"name": "ca-certificates", "state": "present"}, packageArgs...),
}

var notes = map[string]string{
	"assert":        "A check-mode run can still fail when an assertion depends on a skipped task.",
	"async_status":  "Read-only query; repeatable without removing /tmp/<jid>. Non-zero rc from the queried job is returned as data while the query succeeds. poll: 0 job directories still require manual cleanup.",
	"debug":         "Use msg or var. Sensitive variables are masked by the variable store and logger.",
	"expect":        "Use Vault references for answers and task-level no_log for sensitive output.",
	"file":          "state absent may remove a directory recursively. Verify the target path.",
	"get_url":       "HTTPS and checksum verification are appropriate for release artifacts.",
	"http":          "Check mode skips write methods. Redirects are not followed. Registered results include status_code and optional json or content.",
	"include_role":  "The offline validator checks the visible include_role declaration. Role files are loaded at execution time.",
	"include_tasks": "The offline validator checks the visible include declaration. Included files are loaded at execution time.",
	"include_vars":  "The offline validator checks the visible include declaration. The file is loaded at execution time.",
	"lineinfile":    "With state absent provide line or regexp to identify the entries to remove.",
	"setup":         "Facts include fleetkite_os_family, fleetkite_processor_vcpus, fleetkite_memtotal_mb and fleetkite_default_ipv4.address when available.",
	"shell":         "Task-level register captures stdout, stdout_lines, rc and status. Use changed_when: 'false' for read-only commands. In check mode the command is skipped.",
	"stat":          "Task-level register exposes stat.exists and other file metadata under stat.",
	"template":      "src is relative to the playbook/role task source. dest refers to the target host.",
	"transfer_file": "Folders and SSH permissions must allow the transfer. Transfer-security settings can restrict paths and sizes.",
	"wait_for":      "TCP checks require reachable endpoints and SSH forwarding permission. File checks run on the target.",
}

func ListPlugins() []PluginInfo {
	names := append(plugin.Names(), "include_tasks", "include_vars", "include_role")
	slices.Sort(names)
	result := make([]PluginInfo, 0, len(names))
	for _, name := range names {
		if entry, ok := DescribePlugin(name); ok {
			result = append(result, entry)
		}
	}
	return result
}

func DescribePlugin(name string) (PluginInfo, bool) {
	entry, ok := catalogue[name]
	if !ok {
		return PluginInfo{}, false
	}
	entry.Name, entry.Notes = name, notes[name]
	entry.Example = map[string]any{"name": "Example " + name, "type": name, "args": entry.Example["args"]}
	if name == "shell" || name == "stat" || name == "async_status" {
		entry.Example["register"] = "result"
	}
	if name == "shell" {
		entry.Example["changed_when"] = "false"
	}
	entry.Kind, entry.CheckMode = "plugin", "skipped"
	if p, found := plugin.GetPlugin(name); found {
		if plugin.SupportsCheckMode(p) {
			entry.CheckMode = "supported"
		}
	} else {
		entry.Kind, entry.CheckMode = "directive", "inherits task behavior"
	}
	entry.Diff = name == "lineinfile" || name == "template" || name == "transfer_file"
	return entry, true
}

func TaskFields() []Argument {
	descriptions := map[string]string{
		"name": "Human-readable task name.", "type": "Plugin or include directive.", "args": "Plugin arguments.",
		"when": "CEL condition or list of conditions.", "register": "Store the task result under this variable name.",
		"changed_when": "CEL expression overriding change reporting. Quote it as a string.",
		"failed_when":  "CEL expression overriding failure reporting. Quote it as a string.",
		"loop":         "Values to iterate over. Access the current element via item.",
		"block":        "Nested tasks.", "rescue": "Steps to run after a block fails.",
		"always": "Steps to run when leaving the block.", "compensate": "Explicit steps to reverse an earlier changed task.",
		"no_log": "Suppress task output and diffs.", "run_once": "Execute once on the first active host in each serial batch and share the resulting variables.",
		"become": "Override privilege escalation for this task.", "until": "Retry until the CEL expression is true.",
		"tags": "Task labels selected by run --tags.", "notify": "Names of handlers to notify on a change.",
		"diff": "Enable or suppress this task's diff when --diff is used.", "loop_control": "Configure indexed loop values and labels.",
		"ignore_errors": "Allow the play to continue after a failed task.", "retries": "Maximum attempts when using until.",
		"delay": "Seconds between retries.", "delegate_to": "Execute on a specific inventory host instead.",
		"become_method": "Privilege escalation method, sudo or su.", "become_user": "Account to run as after escalation.",
		"become_password": "Escalation secret, preferably a Vault reference.", "async": "Background-task timeout in seconds.",
		"poll":    "Seconds between background-task polls, or zero for fire and forget.",
		"timeout": "Task action timeout as a duration (e.g. 30s) or integer seconds.",
	}
	model := reflect.TypeOf(config.Task{})
	fields := []Argument{}
	for i := 0; i < model.NumField(); i++ {
		field := model.Field(i)
		name, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
		if name == "" || name == "-" {
			continue
		}
		kind := field.Type.String()
		switch field.Type.Kind() {
		case reflect.Bool:
			kind = "boolean"
		case reflect.Int:
			kind = "integer"
		case reflect.Slice:
			kind = "array"
		case reflect.Map, reflect.Struct:
			kind = "object"
		case reflect.Interface:
			kind = "varies"
		case reflect.Pointer:
			kind = field.Type.Elem().Name()
			if kind == "bool" {
				kind = "boolean"
			}
		}
		if name == "timeout" {
			kind = "string or integer"
		}
		fields = append(fields, arg(name, kind, descriptions[name]))
	}
	return fields
}

func PluginArgumentError(task config.Task) error {
	entry, found := DescribePlugin(task.Type)
	if !found {
		return nil // The core reports unknown task types.
	}
	for _, key := range slices.Sorted(maps.Keys(task.Args)) {
		index := slices.IndexFunc(entry.Arguments, func(spec Argument) bool {
			return spec.Name == key || spec.Name == "*"
		})
		if index < 0 {
			if slices.ContainsFunc(TaskFields(), func(field Argument) bool { return field.Name == key }) {
				return fmt.Errorf("task %q: %s belongs beside args, not inside it", task.Name, key)
			}
			return fmt.Errorf("task %q: unknown %s argument %q", task.Name, task.Type, key)
		}
		spec := entry.Arguments[index]
		value := task.Args[key]
		// Static validation has already accepted this template. Only defer a
		// boolean when invocation will validate the rendered value again.
		if text, ok := value.(string); ok && spec.Type == "boolean" && strings.Contains(text, "{{") {
			p, _ := plugin.GetPlugin(task.Type)
			if _, strict := p.(plugin.RenderedValidator); strict {
				continue
			}
		}
		if !argumentType(spec.Type, value) {
			return fmt.Errorf("task %q: %s.%s expects %s", task.Name, task.Type, key, spec.Type)
		}
		if text, ok := value.(string); ok && len(spec.Values) != 0 && !strings.Contains(text, "{{") && !slices.Contains(spec.Values, text) {
			return fmt.Errorf("task %q: %s.%s expects one of %s", task.Name, task.Type, key, strings.Join(spec.Values, ", "))
		}
	}
	return nil
}

func argumentType(kind string, value any) bool {
	switch kind {
	case "any":
		return true
	case "boolean":
		_, err := config.GetBoolArg(map[string]any{"value": value}, "value", false)
		return err == nil
	case "string", "integer", "object":
		switch value.(type) {
		case string:
			return kind == "string"
		case int, uint64:
			return kind == "integer"
		case float64:
			_, err := config.GetIntArg(map[string]any{"value": value}, "value", 0)
			return kind == "integer" && err == nil
		case map[string]any:
			return kind == "object"
		}
		return false
	case "array of strings", "array of objects", "array of status codes":
		items, ok := value.([]any)
		if !ok {
			return false
		}
		itemType := "string"
		switch kind {
		case "array of objects":
			itemType = "object"
		case "array of status codes":
			itemType = "integer or string"
		}
		for _, item := range items {
			if !argumentType(itemType, item) {
				return false
			}
		}
		return true
	default:
		for _, option := range strings.Split(kind, " or ") {
			if option != kind && argumentType(option, value) {
				return true
			}
		}
		return false
	}
}

type PluginListItem struct {
	Version     string `json:"version,omitempty"`
	SHA256      string `json:"sha256,omitempty"`
	Publisher   string `json:"publisher,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Kind        string `json:"kind"`
	CheckMode   string `json:"check_mode"`
}

func PluginList(entries []PluginInfo) []PluginListItem {
	items := make([]PluginListItem, 0, len(entries))
	for _, entry := range entries {
		items = append(items, PluginListItem{Name: entry.Name, Description: entry.Description, Kind: entry.Kind, CheckMode: entry.CheckMode, Version: entry.Version, SHA256: entry.SHA256, Publisher: entry.Publisher})
	}
	return items
}
