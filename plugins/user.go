package plugins

import (
	"context"
	"fmt"
	"github.com/ipadroid/fleetkite/pkg/util"
	"regexp"
	"strconv"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

// UserPlugin implements the user management functionality
// Compatible with Ansible's user module parameters
type UserPlugin struct{}

var _ plugin.WriteAwarePlugin = (*UserPlugin)(nil)

func init() {
	plugin.Register(&UserPlugin{})
}

func (p *UserPlugin) Name() string {
	return "user"
}

func (p *UserPlugin) Validate(args map[string]interface{}) error {
	// At least one action parameter must be specified
	actionParams := []string{"name", "state", "uid", "group", "groups", "shell", "home", "comment"}
	hasAction := false

	for _, param := range actionParams {
		if _, ok := args[param]; ok {
			hasAction = true
			break
		}
	}

	if !hasAction {
		return fmt.Errorf("user module requires at least one parameter: name, state, uid, group, groups, shell, home, or comment")
	}

	// name is required for most operations
	name, _ := config.GetStringArg(args, "name", "")
	if name == "" {
		return fmt.Errorf("user parameter 'name' is required")
	}

	if !strings.Contains(name, "{{") && !regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*[$]?$`).MatchString(name) {
		return fmt.Errorf("invalid user name")
	}

	// Validate state if provided
	state, _ := config.GetStringArg(args, "state", "present")
	if state != "present" && state != "absent" {
		return fmt.Errorf("state must be 'present' or 'absent', got: %s", state)
	}

	return nil
}

func (p *UserPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	result, _, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
	return result, err
}

// ExecuteWithWriteOutcome 执行用户管理操作并单独返回远端写入证据。
func (p *UserPlugin) ExecuteWithWriteOutcome(ctx context.Context, conn plugin.ServerConnection, args map[string]any) (plugin.Result, plugin.WriteOutcome, error) {
	var writes plugin.WriteOutcome
	if plugin.IsCheckMode(ctx) {
		return plugin.Result{Status: plugin.StatusSkipped, Msg: "[check mode] user mutation skipped"}, writes, nil
	}
	if err := p.Validate(args); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}
	argsCopy := make(map[string]interface{}, len(args))
	for k, v := range args {
		argsCopy[k] = v
	}
	args = argsCopy
	if uid, exists := args["uid"]; exists {
		value := fmt.Sprint(uid)
		if _, err := strconv.ParseUint(value, 10, 32); err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("invalid uid")
		}
		args["uid"] = value
	}
	// Extract parameters
	name, _ := config.GetStringArg(args, "name", "")
	state, _ := config.GetStringArg(args, "state", "present")
	uid, _ := config.GetStringArg(args, "uid", "")
	group, _ := config.GetStringArg(args, "group", "")
	groups, _ := config.GetStringSliceArg(args, "groups")
	shell, _ := config.GetStringArg(args, "shell", "")
	home, _ := config.GetStringArg(args, "home", "")
	comment, _ := config.GetStringArg(args, "comment", "")
	createHome, _ := config.GetBoolArg(args, "create_home", true)
	remove, _ := config.GetBoolArg(args, "remove", false)
	// force, _ := config.GetBoolArg(args, "force", false)  // Currently unused but reserved for future
	password, _ := config.GetStringArg(args, "password", "")

	// Validate state
	if state != "present" && state != "absent" {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("state must be 'present' or 'absent', got: %s", state)
	}

	// Build commands based on state
	var commands []string
	var changed bool
	var exists bool

	if state == "absent" {
		exists, err := p.userExists(ctx, conn, name)
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, writes, err
		}
		if !exists {
			return plugin.Result{Status: plugin.StatusOk, Msg: "User already absent"}, writes, nil
		}
		// Handle user removal
		if remove {
			// Remove user and home directory
			commands = append(commands, fmt.Sprintf("userdel -r -f -- %s", util.ShellEscape(name)))
		} else {
			// Remove user only, keep home directory
			commands = append(commands, fmt.Sprintf("userdel -f -- %s", util.ShellEscape(name)))
		}
		changed = true

	} else if state == "present" {
		// Check if user exists
		var err error
		exists, err = p.userExists(ctx, conn, name)
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("failed to check user existence: %w", err)
		}

		if !exists {
			// Create new user
			cmd := fmt.Sprintf("useradd")
			if createHome {
				cmd += " -m"
			} else {
				cmd += " -M"
			}
			if uid != "" {
				cmd += fmt.Sprintf(" -u %s", util.ShellEscape(uid))
			}
			if group != "" {
				cmd += fmt.Sprintf(" -g %s", util.ShellEscape(group))
			}
			if len(groups) > 0 {
				cmd += fmt.Sprintf(" -G %s", util.ShellEscape(strings.Join(groups, ",")))
			}
			if shell != "" {
				cmd += fmt.Sprintf(" -s %s", util.ShellEscape(shell))
			}
			if home != "" {
				cmd += fmt.Sprintf(" -d %s", util.ShellEscape(home))
			}
			if comment != "" {
				cmd += fmt.Sprintf(" -c '%s'", strings.ReplaceAll(comment, "'", "'\\''"))
			}
			if password != "" {
				cmd += fmt.Sprintf(" -p '%s'", strings.ReplaceAll(password, "'", "'\\''"))
			}
			cmd += fmt.Sprintf(" -- %s", util.ShellEscape(name))

			commands = append(commands, cmd)
			changed = true

		} else {
			// Modify existing user
			modifyCmds, modifyChanged, err := p.buildModifyCommands(ctx, conn, name, args)
			if err != nil {
				return plugin.Result{Status: plugin.StatusFailed}, writes, err
			}
			commands = append(commands, modifyCmds...)
			changed = modifyChanged
		}
	}

	// Execute commands
	if len(commands) == 0 {
		return plugin.Result{
			Status: plugin.StatusOk,
			Msg:    fmt.Sprintf("User '%s' is already in desired state", name),
		}, writes, nil
	}

	var output strings.Builder
	for _, cmd := range commands {
		wrapped := plugin.WrapWithBecome(cmd, plugin.GetBecomeConfigFromArgs(args))
		out, err := runRemoteCommand(ctx, conn, wrapped, &writes)
		if err != nil {
			// 仅保留操作名和底层错误，避免回显含密码参数的命令或原始输出。
			op := cmd
			if idx := strings.IndexByte(op, ' '); idx >= 0 {
				op = op[:idx]
			}
			return plugin.Result{
				Status: plugin.StatusFailed,
				Data:   map[string]interface{}{"stdout": output.String()},
			}, writes, fmt.Errorf("%s command failed: %w", op, err)
		}
		if len(out) > 0 {
			output.WriteString(out)
			output.WriteString("\n")
		}
	}

	if changed {
		return plugin.Result{
			Status: plugin.StatusChanged,
			Msg:    fmt.Sprintf("User '%s' %s", name, p.getActionMessage(state, exists)),
			Data:   map[string]interface{}{"stdout": output.String()},
		}, writes, nil
	}

	return plugin.Result{
		Status: plugin.StatusOk,
		Msg:    fmt.Sprintf("User '%s' already exists and is configured correctly", name),
	}, writes, nil
}

// userExists checks if a user exists on the remote system
func (p *UserPlugin) userExists(ctx context.Context, conn plugin.ServerConnection, name string) (bool, error) {
	// Check using id command
	cmd := fmt.Sprintf("id %s >/dev/null 2>&1 && echo 'exists' || echo 'not_exists'", util.ShellEscape(name))
	output, err := runRemoteCommand(ctx, conn, cmd, nil)
	if err != nil {
		return false, err
	}

	switch strings.TrimSpace(output) {
	case "exists":
		return true, nil
	case "not_exists":
		return false, nil
	default:
		// 仅接受明确的查询回执，防止异常或空输出误判为不存在后触发写入。
		return false, fmt.Errorf("unexpected output from user existence check")
	}
}

// buildModifyCommands builds commands to modify an existing user
func (p *UserPlugin) buildModifyCommands(ctx context.Context, conn plugin.ServerConnection, name string, args map[string]interface{}) ([]string, bool, error) {
	var commands []string
	changed := false

	// Get current user info
	currentInfo, err := p.getUserInfo(ctx, conn, name)
	if err != nil {
		return nil, false, fmt.Errorf("failed to get user info: %w", err)
	}

	// Check UID
	if uid, _ := config.GetStringArg(args, "uid", ""); uid != "" {
		if currentInfo["uid"] != uid {
			commands = append(commands, fmt.Sprintf("usermod -u %s %s", util.ShellEscape(uid), util.ShellEscape(name)))
			changed = true
		}
	}

	// Check group
	if group, _ := config.GetStringArg(args, "group", ""); group != "" {
		desiredGID := group
		output, err := runRemoteCommand(ctx, conn, "getent group "+util.ShellEscape(group)+" | cut -d: -f3", nil)
		if err != nil {
			return nil, false, fmt.Errorf("failed to query group: %w", err)
		}
		desiredGID = strings.TrimSpace(output)
		if desiredGID == "" {
			return nil, false, fmt.Errorf("group does not exist")
		}
		if _, err := strconv.ParseUint(desiredGID, 10, 32); err != nil {
			return nil, false, fmt.Errorf("unexpected output from group query")
		}
		if currentInfo["gid"] != desiredGID {
			commands = append(commands, fmt.Sprintf("usermod -g %s %s", util.ShellEscape(group), util.ShellEscape(name)))
			changed = true
		}
	}

	// Check groups
	if _, specified := args["groups"]; specified {
		groups, _ := config.GetStringSliceArg(args, "groups")
		currentGroups := []string{}
		for _, group := range strings.Split(currentInfo["groups"], ",") {
			if group != "" && group != currentInfo["primary_group"] {
				currentGroups = append(currentGroups, group)
			}
		}
		if !p.groupsMatch(currentGroups, groups) {
			commands = append(commands, fmt.Sprintf("usermod -G %s %s", util.ShellEscape(strings.Join(groups, ",")), util.ShellEscape(name)))
			changed = true
		}
	}

	// Check shell
	if shell, _ := config.GetStringArg(args, "shell", ""); shell != "" {
		if currentInfo["shell"] != shell {
			commands = append(commands, fmt.Sprintf("usermod -s %s %s", util.ShellEscape(shell), util.ShellEscape(name)))
			changed = true
		}
	}

	// Check home
	if home, _ := config.GetStringArg(args, "home", ""); home != "" {
		if currentInfo["home"] != home {
			commands = append(commands, fmt.Sprintf("usermod -d %s %s", util.ShellEscape(home), util.ShellEscape(name)))
			changed = true
		}
	}

	// Check comment
	if comment, _ := config.GetStringArg(args, "comment", ""); comment != "" {
		if currentInfo["comment"] != comment {
			escapedComment := strings.ReplaceAll(comment, "'", "'\\''")
			commands = append(commands, fmt.Sprintf("usermod -c '%s' %s", escapedComment, util.ShellEscape(name)))
			changed = true
		}
	}

	// Check password
	if password, _ := config.GetStringArg(args, "password", ""); password != "" {
		// Note: Password comparison is not done for security reasons
		// Always set if provided
		escapedPassword := strings.ReplaceAll(password, "'", "'\\''")
		commands = append(commands, fmt.Sprintf("usermod -p '%s' %s", escapedPassword, util.ShellEscape(name)))
		changed = true
	}

	return commands, changed, nil
}

// getUserInfo retrieves current user information
func (p *UserPlugin) getUserInfo(ctx context.Context, conn plugin.ServerConnection, name string) (map[string]string, error) {
	// Get user info using getent and id commands
	cmd := fmt.Sprintf(`
		uid=$(getent passwd %s | cut -d: -f3)
		gid=$(getent passwd %s | cut -d: -f4)
		shell=$(getent passwd %s | cut -d: -f7)
		home=$(getent passwd %s | cut -d: -f6)
		comment=$(getent passwd %s | cut -d: -f5)
		groups=$(id -Gn %s 2>/dev/null | tr ' ' ',')
 primary=$(id -gn %s)
		echo "$uid:$gid:$shell:$home:$comment:$groups:$primary"
	`, util.ShellEscape(name), util.ShellEscape(name), util.ShellEscape(name), util.ShellEscape(name), util.ShellEscape(name), util.ShellEscape(name), util.ShellEscape(name))

	output, err := runRemoteCommand(ctx, conn, cmd, nil)
	if err != nil {
		return nil, err
	}

	parts := strings.Split(strings.TrimSpace(output), ":")
	if len(parts) != 7 || parts[0] == "" || parts[1] == "" {
		return nil, fmt.Errorf("unexpected output format from user info query")
	}

	return map[string]string{
		"uid":           parts[0],
		"gid":           parts[1],
		"shell":         parts[2],
		"home":          parts[3],
		"comment":       parts[4],
		"groups":        parts[5],
		"primary_group": parts[6],
	}, nil
}

// groupsMatch checks if current groups match desired groups
func (p *UserPlugin) groupsMatch(current, desired []string) bool {
	if len(current) != len(desired) {
		return false
	}

	currentMap := make(map[string]bool)
	for _, g := range current {
		currentMap[g] = true
	}

	for _, g := range desired {
		if !currentMap[g] {
			return false
		}
	}

	return true
}

// getActionMessage returns a descriptive message based on action
func (p *UserPlugin) getActionMessage(state string, exists bool) string {
	if state == "absent" {
		return "removed"
	}
	if !exists {
		return "created"
	}
	return "modified"
}
