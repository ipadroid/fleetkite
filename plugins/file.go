package plugins

import (
	"context"
	"fmt"
	"github.com/ipadroid/fleetkite/pkg/util"
	"path"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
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
	path, _ := config.GetStringArg(args, "path", "")
	state, _ := config.GetStringArg(args, "state", "file")
	mode, _ := config.GetStringArg(args, "mode", "")
	owner, _ := config.GetStringArg(args, "owner", "")
	group, _ := config.GetStringArg(args, "group", "")

	if _, local := plugin.LocalFromContext(ctx); local {
		return localFile(ctx, args, path, state)
	}
	store, err := privilegedStore(ctx, conn, args)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, err
	}
	if store != nil {
		changed, err := store.Manage(ctx, path, state, fileAttrs(args))
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, err
		}
		if !changed {
			return plugin.Result{Status: plugin.StatusOk, Msg: "Privileged path is already in the requested state"}, nil
		}
		msg := "Updated privileged path"
		if plugin.IsCheckMode(ctx) {
			msg = "[check mode] would update privileged path"
		}
		return plugin.Result{Status: plugin.StatusChanged, Msg: msg}, nil
	}

	needsStateChange := false

	// Pre-check for idempotency
	checkSession, err := conn.NewSession()
	if err == nil {
		switch state {
		case "directory":
			err := checkSession.Run(fmt.Sprintf("[ -d %s ]", util.ShellEscape(path)))
			if err != nil {
				needsStateChange = true
			}
		case "touch":
			err := checkSession.Run(fmt.Sprintf("[ -f %s ]", util.ShellEscape(path)))
			if err != nil {
				needsStateChange = true
			}
		case "absent":
			err := checkSession.Run(fmt.Sprintf("[ -e %s ]", util.ShellEscape(path)))
			if err == nil {
				needsStateChange = true // 存在则需要删除
			}
		case "file":
			err := checkSession.Run(fmt.Sprintf("[ -f %s ]", util.ShellEscape(path)))
			if err != nil {
				checkSession.Close()
				return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("file %s does not exist", path)
			}
		}
		checkSession.Close()
	} else {
		needsStateChange = true
	}

	needsAttrChange := (mode != "" || owner != "" || group != "")
	if needsAttrChange && !needsStateChange {
		session, err := conn.NewSession()
		if err == nil {
			out, statErr := session.CombinedOutput(fmt.Sprintf("stat -c '%%a:%%U:%%G' -- %s", util.ShellEscape(path)))
			session.Close()
			fields := strings.Split(strings.TrimSpace(string(out)), ":")
			if statErr == nil && len(fields) == 3 {
				needsAttrChange = (mode != "" && strings.TrimLeft(mode, "0") != fields[0]) || (owner != "" && owner != fields[1]) || (group != "" && group != fields[2])
			}
		}
	}

	if !needsStateChange && !needsAttrChange {
		return plugin.Result{
			Status: plugin.StatusOk,
			Msg:    fmt.Sprintf("File/Directory %s is already in target state", path),
		}, nil
	}

	var cmds []string
	if needsStateChange {
		switch state {
		case "directory":
			cmds = append(cmds, fmt.Sprintf("mkdir -p %s", util.ShellEscape(path)))
		case "touch":
			cmds = append(cmds, fmt.Sprintf("touch %s", util.ShellEscape(path)))
		case "absent":
			// 安全检查：防止删除系统关键目录
			if isDangerousPath(path) {
				return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("refusing to remove dangerous path: %s", path)
			}
			if plugin.IsCheckMode(ctx) {
				return plugin.Result{
					Status: plugin.StatusChanged,
					Msg:    fmt.Sprintf("[check mode] would remove %s", path),
				}, nil
			}
			cmds = append(cmds, fmt.Sprintf("rm -rf %s", util.ShellEscape(path)))
			return p.runCommands(conn, cmds)
		}
	}

	// 处理属性
	if mode != "" {
		cmds = append(cmds, fmt.Sprintf("chmod %s %s", util.ShellEscape(mode), util.ShellEscape(path)))
	}
	if owner != "" {
		cmds = append(cmds, fmt.Sprintf("chown %s %s", util.ShellEscape(owner), util.ShellEscape(path)))
	}
	if group != "" {
		cmds = append(cmds, fmt.Sprintf("chgrp %s %s", util.ShellEscape(group), util.ShellEscape(path)))
	}

	if plugin.IsCheckMode(ctx) {
		return plugin.Result{
			Status: plugin.StatusChanged,
			Msg:    fmt.Sprintf("[check mode] would modify file/directory %s (state: %s)", path, state),
		}, nil
	}

	return p.runCommands(conn, cmds)
}

func (p *FilePlugin) runCommands(conn plugin.ServerConnection, cmds []string) (plugin.Result, error) {
	if len(cmds) == 0 {
		return plugin.Result{Status: plugin.StatusOk}, nil
	}

	fullCmd := strings.Join(cmds, " && ")
	session, err := conn.NewSession()
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to create session: %w", err)
	}
	defer session.Close()

	output, err := session.CombinedOutput(fullCmd)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("file command failed: %w, output: %s", err, string(output))
	}

	return plugin.Result{
		Status: plugin.StatusChanged,
		Msg:    fmt.Sprintf("File/Directory modified: %s", fullCmd),
	}, nil
}

func (p *FilePlugin) SupportsCheckMode() bool { return true }
