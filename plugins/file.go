package plugins

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/executor"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

// dangerousPaths 包含不允许删除的系统关键路径
var dangerousPaths = []string{
	"/",
	"/bin",
	"/sbin",
	"/usr",
	"/lib",
	"/lib64",
	"/etc",
	"/root",
	"/home",
	"/boot",
	"/dev",
	"/proc",
	"/sys",
	"/var",
	"/srv",
	"/opt",
}

// isDangerousPath 检查路径是否为危险路径（系统关键目录）
func isDangerousPath(value string) bool {
	value = path.Clean(value)
	path := value
	// 精确匹配危险路径
	for _, d := range dangerousPaths {
		if path == d {
			return true
		}
		// 检查是否以危险路径开头（防止 /etc/passwd 这样的）
		if strings.HasPrefix(path, d+"/") {
			return true
		}
	}
	return false
}

type FilePlugin struct{}

func init() {
	plugin.Register(&FilePlugin{})
}

func (p *FilePlugin) Name() string {
	return "file"
}

func (p *FilePlugin) Validate(args map[string]interface{}) error {
	path, _ := config.GetStringArg(args, "path", "")
	if path == "" {
		return fmt.Errorf("path is required for file plugin")
	}
	return nil
}

func (p *FilePlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	result, _, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
	return result, err
}

func (p *FilePlugin) ExecuteWithWriteOutcome(ctx context.Context, conn plugin.ServerConnection, args map[string]any) (plugin.Result, plugin.WriteOutcome, error) {
	var writes plugin.WriteOutcome
	failed := plugin.Result{Status: plugin.StatusFailed}
	if err := p.Validate(args); err != nil {
		return failed, writes, err
	}
	path, _ := config.GetStringArg(args, "path", "")
	state, err := config.GetStringArg(args, "state", "file")
	if err != nil {
		return failed, writes, err
	}
	if _, local := plugin.LocalFromContext(ctx); local {
		return localFile(ctx, args, path, state)
	}
	attrs := fileAttrs(args)
	store, err := privilegedStore(ctx, conn, args)
	if err != nil {
		return failed, writes, err
	}
	if store != nil {
		changed, writes, err := store.ManageWithOutcome(ctx, path, state, attrs)
		if err != nil {
			return failed, writes, err
		}
		if !changed {
			return plugin.Result{Status: plugin.StatusOk, Msg: "Privileged path is already in the requested state"}, writes, nil
		}
		msg := "Updated privileged path"
		if plugin.IsCheckMode(ctx) {
			msg = "[check mode] would update privileged path"
		}
		return plugin.Result{Status: plugin.StatusChanged, Msg: msg}, writes, nil
	}

	return manageRemotePath(ctx, conn, path, state, attrs)
}

func manageRemotePath(ctx context.Context, conn plugin.ServerConnection, path, state string, attrs executor.FileAttributes) (plugin.Result, plugin.WriteOutcome, error) {
	var writes plugin.WriteOutcome
	failed := plugin.Result{Status: plugin.StatusFailed}
	mode, owner, group := attrs.Mode, attrs.Owner, attrs.Group
	escaped := util.ShellEscape(path)
	test := "-f"
	switch state {
	case "file", "touch":
	case "directory":
		test = "-d"
	case "absent":
		test = "-e"
	default:
		return failed, writes, fmt.Errorf("unsupported file state %q", state)
	}
	out, err := runRemoteCommand(ctx, conn, "[ "+test+" "+escaped+" ]", nil)
	if err != nil && !hasRemoteExitStatus(err, 1) {
		return failed, writes, fmt.Errorf("file probe failed: %w", err)
	}
	if out != "" {
		return failed, writes, fmt.Errorf("unexpected file probe output")
	}
	exists := err == nil
	unchanged := plugin.Result{Status: plugin.StatusOk, Msg: fmt.Sprintf("File/Directory %s is already in target state", path)}
	var cmds []string
	if state == "absent" {
		if !exists {
			return unchanged, writes, nil
		}
		if isDangerousPath(path) {
			return failed, writes, fmt.Errorf("refusing to remove dangerous path: %s", path)
		}
		if plugin.IsCheckMode(ctx) {
			return plugin.Result{Status: plugin.StatusChanged, Msg: fmt.Sprintf("[check mode] would remove %s", path)}, writes, nil
		}
		return applyFileCommands(ctx, conn, []string{"rm -rf -- " + escaped})
	}
	if !exists {
		switch state {
		case "file":
			return failed, writes, fmt.Errorf("file %s does not exist", path)
		case "directory":
			cmds = append(cmds, "mkdir -p -- "+escaped)
		case "touch":
			cmds = append(cmds, "touch -- "+escaped)
		}
	} else if mode != "" || owner != "" || group != "" {
		matches, err := remoteAttributesMatch(ctx, conn, escaped, attrs)
		if err != nil {
			return failed, writes, err
		}
		if matches {
			return unchanged, writes, nil
		}
	}
	if mode != "" {
		cmds = append(cmds, "chmod -- "+util.ShellEscape(mode)+" "+escaped)
	}
	if owner != "" {
		cmds = append(cmds, "chown -- "+util.ShellEscape(owner)+" "+escaped)
	}
	if group != "" {
		cmds = append(cmds, "chgrp -- "+util.ShellEscape(group)+" "+escaped)
	}
	if len(cmds) == 0 {
		return unchanged, writes, nil
	}
	if plugin.IsCheckMode(ctx) {
		return plugin.Result{Status: plugin.StatusChanged, Msg: fmt.Sprintf("[check mode] would modify file/directory %s (state: %s)", path, state)}, writes, nil
	}
	return applyFileCommands(ctx, conn, cmds)
}

func remoteAttributesMatch(ctx context.Context, conn plugin.ServerConnection, escaped string, attrs executor.FileAttributes) (bool, error) {
	out, err := runRemoteCommand(ctx, conn, "stat -c '%a:%U:%G' -- "+escaped, nil)
	if err != nil {
		return false, fmt.Errorf("file stat failed: %w", err)
	}
	out = strings.TrimSpace(out)
	fields := strings.Split(out, ":")
	if len(fields) != 3 || fields[1] == "" || fields[2] == "" || strings.ContainsAny(out, "\r\n") {
		return false, fmt.Errorf("invalid file stat output")
	}
	mode := fields[0]
	if mode == "" || len(mode) > 4 || strings.Trim(mode, "01234567") != "" {
		return false, fmt.Errorf("invalid file stat mode")
	}
	return (attrs.Mode == "" || strings.TrimLeft(attrs.Mode, "0") == strings.TrimLeft(mode, "0")) &&
		(attrs.Owner == "" || attrs.Owner == fields[1]) && (attrs.Group == "" || attrs.Group == fields[2]), nil
}

func applyFileCommands(ctx context.Context, conn plugin.ServerConnection, cmds []string) (plugin.Result, plugin.WriteOutcome, error) {
	fullCmd := strings.Join(cmds, " && ")
	return applyRemoteChangeWithOutcome(ctx, conn, "file", fullCmd, "File/Directory modified: "+fullCmd)
}

func (p *FilePlugin) SupportsCheckMode() bool { return true }
func (p *FilePlugin) SupportsLocalMode() bool { return true }
