package plugins

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/executor"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

type UnarchivePlugin struct{}

var _ plugin.WriteAwarePlugin = (*UnarchivePlugin)(nil)

func init() {
	plugin.Register(&UnarchivePlugin{})
}

func (p *UnarchivePlugin) Name() string {
	return "unarchive"
}

type unarchiveOptions struct {
	src       string
	dest      string
	creates   string
	extraOpts string
	owner     string
	group     string
	mode      string
	remoteSrc bool
}

// parseUnarchiveOptions 校验并解析 unarchive 插件参数；仅在 Validate 阶段允许未渲染的布尔模板。
func parseUnarchiveOptions(args map[string]interface{}, allowTemplates bool) (unarchiveOptions, error) {
	var opts unarchiveOptions
	var err error

	if opts.src, err = config.GetStringArg(args, "src", ""); err != nil {
		return unarchiveOptions{}, err
	}
	if opts.src == "" {
		return unarchiveOptions{}, fmt.Errorf("src is required for unarchive plugin")
	}
	if opts.dest, err = config.GetStringArg(args, "dest", ""); err != nil {
		return unarchiveOptions{}, err
	}
	if opts.dest == "" {
		return unarchiveOptions{}, fmt.Errorf("dest is required for unarchive plugin")
	}
	if opts.creates, err = config.GetStringArg(args, "creates", ""); err != nil {
		return unarchiveOptions{}, err
	}
	if opts.extraOpts, err = config.GetStringArg(args, "extra_opts", ""); err != nil {
		return unarchiveOptions{}, err
	}
	if opts.owner, err = config.GetStringArg(args, "owner", ""); err != nil {
		return unarchiveOptions{}, err
	}
	if opts.group, err = config.GetStringArg(args, "group", ""); err != nil {
		return unarchiveOptions{}, err
	}
	if opts.mode, err = config.GetStringArg(args, "mode", ""); err != nil {
		return unarchiveOptions{}, err
	}
	if opts.remoteSrc, err = parseBoolOption(args, "remote_src", allowTemplates); err != nil {
		return unarchiveOptions{}, err
	}
	return opts, nil
}

func (p *UnarchivePlugin) Validate(args map[string]interface{}) error {
	_, err := parseUnarchiveOptions(args, true)
	return err
}

func (p *UnarchivePlugin) ValidateRendered(args map[string]interface{}) error {
	_, err := parseUnarchiveOptions(args, false)
	return err
}

func (p *UnarchivePlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	result, _, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
	return result, err
}

// ExecuteWithWriteOutcome 执行归档解压并单独返回目标写入证据。
func (p *UnarchivePlugin) ExecuteWithWriteOutcome(ctx context.Context, conn plugin.ServerConnection, args map[string]any) (plugin.Result, plugin.WriteOutcome, error) {
	var writes plugin.WriteOutcome
	failed := plugin.Result{Status: plugin.StatusFailed}
	opts, err := parseUnarchiveOptions(args, false)
	if err != nil {
		return failed, writes, err
	}
	if err := ctx.Err(); err != nil {
		return failed, writes, err
	}

	if _, local := plugin.LocalFromContext(ctx); local {
		return localUnarchive(ctx, args, opts.src, opts.dest, opts.creates, opts.extraOpts)
	}

	// 1. 幂等性预检：如果指定了 creates，只有明确返回 0/1 才视为合法探测结果
	if opts.creates != "" {
		exists, err := probeRemotePath(ctx, conn, "-e", util.ShellEscape(opts.creates))
		if err != nil {
			return failed, writes, err
		}
		if exists {
			return plugin.Result{
				Status: plugin.StatusOk,
				Msg:    fmt.Sprintf("Path %s already exists, skipping unarchive", opts.creates),
			}, writes, nil
		}
	}

	// 2. 试运行模式检查 (Check Mode)
	if plugin.IsCheckMode(ctx) {
		return plugin.Result{
			Status: plugin.StatusChanged,
			Msg:    fmt.Sprintf("[check mode] would unarchive %s to %s", opts.src, opts.dest),
		}, writes, nil
	}

	remoteArchivePath := opts.src
	var cleanupRemoteArchive string

	// 3. 本地包上传（远程暂存不算目标写；缺少上传连接时禁止回退使用同名远端路径）
	if !opts.remoteSrc {
		if _, err := os.Stat(opts.src); err != nil {
			return failed, writes, fmt.Errorf("local source file '%s' not found: %w", opts.src, err)
		}
		if conn.GetClient() == nil {
			return failed, writes, fmt.Errorf("ssh client is required to upload local archive %q", opts.src)
		}

		baseName := filepath.Base(opts.src)
		tempDest := fmt.Sprintf("/tmp/fleetkite-unarchive-%d-%s", time.Now().UnixNano(), baseName)
		if err := executor.TransferFileWithContext(ctx, conn.GetClient(), opts.src, tempDest, transferSecurity(ctx)); err != nil {
			return failed, writes, fmt.Errorf("failed to upload archive to %s: %w", tempDest, err)
		}
		remoteArchivePath = tempDest
		cleanupRemoteArchive = tempDest
	}

	// 4. 根据归档文件后缀生成解压命令
	extractCmd, err := buildExtractCommand(remoteArchivePath, opts.dest, opts.extraOpts)
	if err != nil {
		if cleanupRemoteArchive != "" {
			_ = removeRemoteFile(conn, cleanupRemoteArchive)
		}
		return failed, writes, err
	}

	var cmds []string
	cmds = append(cmds, fmt.Sprintf("mkdir -p %s", util.ShellEscape(opts.dest)))
	cmds = append(cmds, extractCmd)

	// 属性应用
	if opts.owner != "" || opts.group != "" {
		ownership := opts.owner
		if opts.group != "" {
			ownership = fmt.Sprintf("%s:%s", opts.owner, opts.group)
		}
		cmds = append(cmds, fmt.Sprintf("chown -R %s %s", util.ShellEscape(ownership), util.ShellEscape(opts.dest)))
	}

	if opts.mode != "" {
		cmds = append(cmds, fmt.Sprintf("chmod -R %s %s", util.ShellEscape(opts.mode), util.ShellEscape(opts.dest)))
	}

	if cleanupRemoteArchive != "" {
		cmds = append(cmds, fmt.Sprintf("rm -f %s", util.ShellEscape(cleanupRemoteArchive)))
	}

	fullCmd := strings.Join(cmds, " && ")
	fullCmd = plugin.WrapWithBecome(fullCmd, plugin.GetBecomeConfigFromArgs(args))

	output, err := runRemoteCommand(ctx, conn, fullCmd, &writes)
	if err != nil {
		if cleanupRemoteArchive != "" && ctx.Err() == nil {
			_ = removeRemoteFile(conn, cleanupRemoteArchive)
		}
		trimmed := strings.TrimSpace(output)
		return plugin.Result{
			Status: plugin.StatusFailed,
			Msg:    trimmed,
		}, writes, fmt.Errorf("unarchive command failed: %w (output: %s)", err, trimmed)
	}

	return plugin.Result{
		Status: plugin.StatusChanged,
		Msg:    fmt.Sprintf("Successfully unarchived %s to %s", opts.src, opts.dest),
		Data: map[string]interface{}{
			"src":  opts.src,
			"dest": opts.dest,
		},
	}, writes, nil
}

func buildExtractCommand(archivePath, destDir, extraOpts string) (string, error) {
	eArchive := util.ShellEscape(archivePath)
	eDest := util.ShellEscape(destDir)
	lower := strings.ToLower(archivePath)

	extra := ""
	if extraOpts != "" {
		extra = " " + extraOpts
	}

	if strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz") {
		return fmt.Sprintf("tar -zxvf %s -C %s%s", eArchive, eDest, extra), nil
	} else if strings.HasSuffix(lower, ".tar.bz2") || strings.HasSuffix(lower, ".tbz2") {
		return fmt.Sprintf("tar -jxvf %s -C %s%s", eArchive, eDest, extra), nil
	} else if strings.HasSuffix(lower, ".tar.xz") || strings.HasSuffix(lower, ".txz") {
		return fmt.Sprintf("tar -Jxvf %s -C %s%s", eArchive, eDest, extra), nil
	} else if strings.HasSuffix(lower, ".tar") {
		return fmt.Sprintf("tar -xvf %s -C %s%s", eArchive, eDest, extra), nil
	} else if strings.HasSuffix(lower, ".zip") {
		return fmt.Sprintf("unzip -q -o %s -d %s%s", eArchive, eDest, extra), nil
	}

	// 默认 fallback 尝试 tar
	return fmt.Sprintf("tar -xvf %s -C %s%s", eArchive, eDest, extra), nil
}

func removeRemoteFile(conn plugin.ServerConnection, path string) error {
	_, err := runRemote(conn, fmt.Sprintf("rm -f %s", util.ShellEscape(path)))
	return err
}

func (p *UnarchivePlugin) SupportsCheckMode() bool { return true }
func (p *UnarchivePlugin) SupportsLocalMode() bool { return true }
