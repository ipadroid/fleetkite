package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

var (
	userActionParams = []string{"name", "state", "uid", "group", "groups", "shell", "home", "comment"}
	userNamePattern  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*[$]?$`)
)

type userOptions struct {
	name            string
	state           string
	uid             string
	group           string
	groups          []string
	groupsSpecified bool
	shell           string
	home            string
	comment         string
	createHome      bool
	remove          bool
	password        string
}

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

// parseUserOptions 校验并解析 user 插件参数；仅在 Validate 阶段允许未渲染的模板值。
func parseUserOptions(args map[string]any, allowTemplates bool) (userOptions, error) {
	hasAction := false
	for _, param := range userActionParams {
		if _, ok := args[param]; ok {
			hasAction = true
			break
		}
	}
	if !hasAction {
		return userOptions{}, fmt.Errorf("user module requires at least one parameter: name, state, uid, group, groups, shell, home, or comment")
	}

	var opts userOptions
	var err error

	if opts.name, err = config.GetStringArg(args, "name", ""); err != nil {
		return userOptions{}, err
	}
	if opts.name == "" {
		return userOptions{}, fmt.Errorf("user parameter 'name' is required")
	}
	if (!allowTemplates || !strings.Contains(opts.name, "{{")) && !userNamePattern.MatchString(opts.name) {
		return userOptions{}, fmt.Errorf("invalid user name")
	}

	if opts.state, err = config.GetStringArg(args, "state", "present"); err != nil {
		return userOptions{}, err
	}
	if (!allowTemplates || !strings.Contains(opts.state, "{{")) && opts.state != "present" && opts.state != "absent" {
		return userOptions{}, fmt.Errorf("state must be 'present' or 'absent'")
	}

	if rawUID, exists := args["uid"]; exists {
		if opts.uid, err = parseUserUID(rawUID, allowTemplates); err != nil {
			return userOptions{}, err
		}
	}

	if opts.group, err = config.GetStringArg(args, "group", ""); err != nil {
		return userOptions{}, err
	}
	if rawGroups, exists := args["groups"]; exists {
		if value, isStr := rawGroups.(string); isStr && allowTemplates && strings.Contains(value, "{{") {
			opts.groupsSpecified = false
		} else {
			groups, err := config.GetStringSliceArg(args, "groups")
			if err != nil {
				return userOptions{}, err
			}
			opts.groupsSpecified = true
			opts.groups = groups
		}
	}
	if opts.shell, err = config.GetStringArg(args, "shell", ""); err != nil {
		return userOptions{}, err
	}
	if opts.home, err = config.GetStringArg(args, "home", ""); err != nil {
		return userOptions{}, err
	}
	if opts.comment, err = config.GetStringArg(args, "comment", ""); err != nil {
		return userOptions{}, err
	}
	if opts.password, err = config.GetStringArg(args, "password", ""); err != nil {
		return userOptions{}, err
	}
	if opts.createHome, err = parseUserBoolOption(args, "create_home", true, allowTemplates); err != nil {
		return userOptions{}, err
	}
	if opts.remove, err = parseBoolOption(args, "remove", allowTemplates); err != nil {
		return userOptions{}, err
	}

	return opts, nil
}

// parseUserBoolOption 解析带默认值的布尔参数；仅在 Validate 阶段允许未渲染的布尔模板。
func parseUserBoolOption(args map[string]any, key string, defaultValue, allowTemplates bool) (bool, error) {
	if raw, ok := args[key]; ok {
		if value, isStr := raw.(string); isStr && allowTemplates && strings.Contains(value, "{{") {
			return defaultValue, nil
		}
		return config.GetBoolArg(args, key, defaultValue)
	}
	return defaultValue, nil
}

// parseUserUID 解析 uint32 范围内的十进制字符串或 YAML/JSON 整数输入，错误不回显原始值。
func parseUserUID(raw any, allowTemplates bool) (string, error) {
	switch v := raw.(type) {
	case string:
		if allowTemplates && strings.Contains(v, "{{") {
			return "", nil
		}
		parsed, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			return "", fmt.Errorf("invalid uid")
		}
		return strconv.FormatUint(parsed, 10), nil
	case json.Number:
		parsed, err := strconv.ParseUint(v.String(), 10, 32)
		if err != nil {
			return "", fmt.Errorf("invalid uid")
		}
		return strconv.FormatUint(parsed, 10), nil
	case int:
		if v < 0 || uint64(v) > math.MaxUint32 {
			return "", fmt.Errorf("invalid uid")
		}
		return strconv.FormatUint(uint64(v), 10), nil
	case int8:
		if v < 0 {
			return "", fmt.Errorf("invalid uid")
		}
		return strconv.FormatUint(uint64(v), 10), nil
	case int16:
		if v < 0 {
			return "", fmt.Errorf("invalid uid")
		}
		return strconv.FormatUint(uint64(v), 10), nil
	case int32:
		if v < 0 {
			return "", fmt.Errorf("invalid uid")
		}
		return strconv.FormatUint(uint64(v), 10), nil
	case int64:
		if v < 0 || uint64(v) > math.MaxUint32 {
			return "", fmt.Errorf("invalid uid")
		}
		return strconv.FormatUint(uint64(v), 10), nil
	case uint:
		if uint64(v) > math.MaxUint32 {
			return "", fmt.Errorf("invalid uid")
		}
		return strconv.FormatUint(uint64(v), 10), nil
	case uint8:
		return strconv.FormatUint(uint64(v), 10), nil
	case uint16:
		return strconv.FormatUint(uint64(v), 10), nil
	case uint32:
		return strconv.FormatUint(uint64(v), 10), nil
	case uint64:
		if v > math.MaxUint32 {
			return "", fmt.Errorf("invalid uid")
		}
		return strconv.FormatUint(v, 10), nil
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v || v < 0 || v > math.MaxUint32 {
			return "", fmt.Errorf("invalid uid")
		}
		return strconv.FormatUint(uint64(v), 10), nil
	default:
		return "", fmt.Errorf("invalid uid")
	}
}

func (p *UserPlugin) Validate(args map[string]interface{}) error {
	_, err := parseUserOptions(args, true)
	return err
}

// ValidateRendered 在模板渲染完成后以严格模式校验 user 参数。
func (p *UserPlugin) ValidateRendered(args map[string]any) error {
	_, err := parseUserOptions(args, false)
	return err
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
	opts, err := parseUserOptions(args, false)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}

	exists, err := p.userExists(ctx, conn, opts.name)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("failed to check user existence: %w", err)
	}
	var commands []string
	if opts.state == "absent" {
		if !exists {
			return plugin.Result{Status: plugin.StatusOk, Msg: "User already absent"}, writes, nil
		}
		// Handle user removal
		if opts.remove {
			// Remove user and home directory
			commands = append(commands, fmt.Sprintf("userdel -r -f -- %s", util.ShellEscape(opts.name)))
		} else {
			// Remove user only, keep home directory
			commands = append(commands, fmt.Sprintf("userdel -f -- %s", util.ShellEscape(opts.name)))
		}

	} else if !exists {
		// Create new user
		cmd := "useradd"
		if opts.createHome {
			cmd += " -m"
		} else {
			cmd += " -M"
		}
		if opts.uid != "" {
			cmd += fmt.Sprintf(" -u %s", util.ShellEscape(opts.uid))
		}
		if opts.group != "" {
			cmd += fmt.Sprintf(" -g %s", util.ShellEscape(opts.group))
		}
		if len(opts.groups) > 0 {
			cmd += fmt.Sprintf(" -G %s", util.ShellEscape(strings.Join(opts.groups, ",")))
		}
		if opts.shell != "" {
			cmd += fmt.Sprintf(" -s %s", util.ShellEscape(opts.shell))
		}
		if opts.home != "" {
			cmd += fmt.Sprintf(" -d %s", util.ShellEscape(opts.home))
		}
		if opts.comment != "" {
			cmd += fmt.Sprintf(" -c '%s'", strings.ReplaceAll(opts.comment, "'", "'\\''"))
		}
		if opts.password != "" {
			cmd += fmt.Sprintf(" -p '%s'", strings.ReplaceAll(opts.password, "'", "'\\''"))
		}
		cmd += fmt.Sprintf(" -- %s", util.ShellEscape(opts.name))

		commands = append(commands, cmd)

	} else {
		commands, err = p.buildModifyCommands(ctx, conn, opts)
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, writes, err
		}
	}

	// Execute commands
	if len(commands) == 0 {
		return plugin.Result{
			Status: plugin.StatusOk,
			Msg:    fmt.Sprintf("User '%s' is already in desired state", opts.name),
		}, writes, nil
	}

	var output strings.Builder
	for _, cmd := range commands {
		wrapped := plugin.WrapWithBecome(cmd, plugin.GetBecomeConfigFromArgs(args))
		out, err := runRemoteCommand(ctx, conn, wrapped, &writes)
		if err != nil {
			// 仅保留操作名和底层错误，避免回显含密码参数的命令或原始输出。
			op, _, _ := strings.Cut(cmd, " ")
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

	return plugin.Result{
		Status: plugin.StatusChanged,
		Msg:    fmt.Sprintf("User '%s' %s", opts.name, p.getActionMessage(opts.state, exists)),
		Data:   map[string]interface{}{"stdout": output.String()},
	}, writes, nil
}

// userExists checks if a user exists on the remote system
func (p *UserPlugin) userExists(ctx context.Context, conn plugin.ServerConnection, name string) (bool, error) {
	// getent returns 2 for a missing key. A broken lookup or missing
	// executable must never be translated into permission to create a user.
	cmd := "getent passwd " + util.ShellEscape(name) + " >/dev/null && echo exists"
	output, err := runRemoteCommand(ctx, conn, cmd, nil)
	if err != nil {
		if hasRemoteExitStatus(err, 2) && output == "" {
			return false, nil
		}
		return false, err
	}
	if strings.TrimSpace(output) != "exists" {
		return false, fmt.Errorf("unexpected output from user existence check")
	}
	return true, nil
}

// buildModifyCommands builds commands to modify an existing user
func (p *UserPlugin) buildModifyCommands(ctx context.Context, conn plugin.ServerConnection, opts userOptions) ([]string, error) {
	var commands []string

	// Get current user info
	currentInfo, err := p.getUserInfo(ctx, conn, opts.name)
	if err != nil {
		return nil, fmt.Errorf("failed to get user info: %w", err)
	}

	// Check UID
	if opts.uid != "" {
		if currentInfo["uid"] != opts.uid {
			commands = append(commands, fmt.Sprintf("usermod -u %s %s", util.ShellEscape(opts.uid), util.ShellEscape(opts.name)))
		}
	}

	// Check group
	if opts.group != "" {
		output, err := runRemoteCommand(ctx, conn, "entry=$(getent group "+util.ShellEscape(opts.group)+") && printf '%s\\n' \"$entry\" | cut -d: -f3", nil)
		if err != nil {
			return nil, fmt.Errorf("failed to query group: %w", err)
		}
		desiredGID := strings.TrimSpace(output)
		if desiredGID == "" {
			return nil, fmt.Errorf("group does not exist")
		}
		if _, err := strconv.ParseUint(desiredGID, 10, 32); err != nil {
			return nil, fmt.Errorf("unexpected output from group query")
		}
		if currentInfo["gid"] != desiredGID {
			commands = append(commands, fmt.Sprintf("usermod -g %s %s", util.ShellEscape(opts.group), util.ShellEscape(opts.name)))
		}
	}

	// Check groups
	if opts.groupsSpecified {
		currentGroups := []string{}
		for _, group := range strings.Split(currentInfo["groups"], ",") {
			if group != "" && group != currentInfo["primary_group"] {
				currentGroups = append(currentGroups, group)
			}
		}
		if !p.groupsMatch(currentGroups, opts.groups) {
			commands = append(commands, fmt.Sprintf("usermod -G %s %s", util.ShellEscape(strings.Join(opts.groups, ",")), util.ShellEscape(opts.name)))
		}
	}

	// Check shell
	if opts.shell != "" {
		if currentInfo["shell"] != opts.shell {
			commands = append(commands, fmt.Sprintf("usermod -s %s %s", util.ShellEscape(opts.shell), util.ShellEscape(opts.name)))
		}
	}

	// Check home
	if opts.home != "" {
		if currentInfo["home"] != opts.home {
			commands = append(commands, fmt.Sprintf("usermod -d %s %s", util.ShellEscape(opts.home), util.ShellEscape(opts.name)))
		}
	}

	// Check comment
	if opts.comment != "" {
		if currentInfo["comment"] != opts.comment {
			escapedComment := strings.ReplaceAll(opts.comment, "'", "'\\''")
			commands = append(commands, fmt.Sprintf("usermod -c '%s' %s", escapedComment, util.ShellEscape(opts.name)))
		}
	}

	// Check password
	if opts.password != "" {
		// Note: Password comparison is not done for security reasons
		// Always set if provided
		escapedPassword := strings.ReplaceAll(opts.password, "'", "'\\''")
		commands = append(commands, fmt.Sprintf("usermod -p '%s' %s", escapedPassword, util.ShellEscape(opts.name)))
	}

	return commands, nil
}

// getUserInfo retrieves current user information
func (p *UserPlugin) getUserInfo(ctx context.Context, conn plugin.ServerConnection, name string) (map[string]string, error) {
	// Read a single account record and propagate each lookup failure.
	cmd := "name=" + util.ShellEscape(name) + "\n" + `entry=$(getent passwd "$name") || exit $?
IFS=: read -r account unused uid gid comment home shell <<EOF
$entry
EOF
[ "$account" = "$name" ] || exit 1
groups=$(id -Gn "$name") || exit $?
primary=$(id -gn "$name") || exit $?
printf '%s:%s:%s:%s:%s:%s:%s\n' "$uid" "$gid" "$shell" "$home" "$comment" "$groups" "$primary"`

	output, err := runRemoteCommand(ctx, conn, cmd, nil)
	if err != nil {
		return nil, err
	}

	parts := strings.Split(strings.TrimSpace(output), ":")
	if len(parts) != 7 || parts[5] == "" || parts[6] == "" || strings.ContainsAny(strings.TrimSpace(output), "\r\n") {
		return nil, fmt.Errorf("unexpected output format from user info query")
	}

	for _, id := range parts[:2] {
		if _, err := strconv.ParseUint(id, 10, 32); err != nil {
			return nil, fmt.Errorf("invalid numeric user or group ID")
		}
	}
	return map[string]string{
		"uid":           parts[0],
		"gid":           parts[1],
		"shell":         parts[2],
		"home":          parts[3],
		"comment":       parts[4],
		"groups":        strings.ReplaceAll(parts[5], " ", ","),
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
