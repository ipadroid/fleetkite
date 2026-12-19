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

func init() {
	plugin.Register(&UnarchivePlugin{})
}

func (p *UnarchivePlugin) Name() string {
	return "unarchive"
}

func (p *UnarchivePlugin) Validate(args map[string]interface{}) error {
	src, _ := config.GetStringArg(args, "src", "")
	if src == "" {
		return fmt.Errorf("src is required for unarchive plugin")
	}
	dest, _ := config.GetStringArg(args, "dest", "")
	if dest == "" {
		return fmt.Errorf("dest is required for unarchive plugin")
	}
	return nil
}

func (p *UnarchivePlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	src, _ := config.GetStringArg(args, "src", "")
	dest, _ := config.GetStringArg(args, "dest", "")
	creates, _ := config.GetStringArg(args, "creates", "")
	owner, _ := config.GetStringArg(args, "owner", "")
	group, _ := config.GetStringArg(args, "group", "")
	mode, _ := config.GetStringArg(args, "mode", "")
	extraOpts, _ := config.GetStringArg(args, "extra_opts", "")

	if _, local := plugin.LocalFromContext(ctx); local {
		return localUnarchive(ctx, args, src, dest, creates, extraOpts)
	}

	remoteSrc := false
	if v, exists := args["remote_src"]; exists {
		switch val := v.(type) {
		case bool:
			remoteSrc = val
		case string:
			lower := strings.ToLower(val)
			remoteSrc = (lower == "yes" || lower == "true" || lower == "1")
		}
	}

	// 1. 幂等性预检：如果指定了 creates，探测受控机上该文件或目录是否已经存在
	if creates != "" {
		checkSession, err := conn.NewSession()
		if err == nil {
			errRun := checkSession.Run(fmt.Sprintf("[ -e %s ]", util.ShellEscape(creates)))
			checkSession.Close()
			if errRun == nil {
				return plugin.Result{
					Status: plugin.StatusOk,
					Msg:    fmt.Sprintf("Path %s already exists, skipping unarchive", creates),
				}, nil
			}
		}
	}

	// 2. 试运行模式检查 (Check Mode)
	if plugin.IsCheckMode(ctx) {
		return plugin.Result{
			Status: plugin.StatusChanged,
			Msg:    fmt.Sprintf("[check mode] would unarchive %s to %s", src, dest),
		}, nil
	}

	remoteArchivePath := src
	var cleanupRemoteArchive string

	// 3. 本地包上传（当 remote_src 为 false 时，先通过 SFTP 上传到远程临时目录）
	if !remoteSrc {
		if _, err := os.Stat(src); err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("local source file '%s' not found: %w", src, err)
		}

		baseName := filepath.Base(src)
		tempDest := fmt.Sprintf("/tmp/fleetkite-unarchive-%d-%s", time.Now().UnixNano(), baseName)
		if conn.GetClient() != nil {
			if err := executor.TransferFileWithContext(ctx, conn.GetClient(), src, tempDest, transferSecurity(ctx)); err != nil {
				return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to upload archive to %s: %w", tempDest, err)
			}
			remoteArchivePath = tempDest
			cleanupRemoteArchive = tempDest
		}
	}

	// 4. 根据归档文件后缀生成解压命令
	extractCmd, err := buildExtractCommand(remoteArchivePath, dest, extraOpts)
	if err != nil {
		if cleanupRemoteArchive != "" {
			_ = removeRemoteFile(conn, cleanupRemoteArchive)
		}
		return plugin.Result{Status: plugin.StatusFailed}, err
	}

	var cmds []string
	cmds = append(cmds, fmt.Sprintf("mkdir -p %s", util.ShellEscape(dest)))
	cmds = append(cmds, extractCmd)

	// 属性应用
	if owner != "" || group != "" {
		ownership := owner
		if group != "" {
			ownership = fmt.Sprintf("%s:%s", owner, group)
		}
		cmds = append(cmds, fmt.Sprintf("chown -R %s %s", util.ShellEscape(ownership), util.ShellEscape(dest)))
	}

	if mode != "" {
		cmds = append(cmds, fmt.Sprintf("chmod -R %s %s", util.ShellEscape(mode), util.ShellEscape(dest)))
	}

	if cleanupRemoteArchive != "" {
		cmds = append(cmds, fmt.Sprintf("rm -f %s", util.ShellEscape(cleanupRemoteArchive)))
	}

	fullCmd := strings.Join(cmds, " && ")
	fullCmd = plugin.WrapWithBecome(fullCmd, plugin.GetBecomeConfigFromArgs(args))

	session, err := conn.NewSession()
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to create session: %w", err)
	}
	defer session.Close()

	output, err := session.CombinedOutput(fullCmd)
	if err != nil {
		return plugin.Result{
			Status: plugin.StatusFailed,
			Msg:    strings.TrimSpace(string(output)),
		}, fmt.Errorf("unarchive command failed: %w (output: %s)", err, strings.TrimSpace(string(output)))
	}

	return plugin.Result{
		Status: plugin.StatusChanged,
		Msg:    fmt.Sprintf("Successfully unarchived %s to %s", src, dest),
		Data: map[string]interface{}{
			"src":  src,
			"dest": dest,
		},
	}, nil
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
	session, err := conn.NewSession()
	if err != nil {
		return err
	}
	defer session.Close()
	return session.Run(fmt.Sprintf("rm -f %s", util.ShellEscape(path)))
}

func (p *UnarchivePlugin) SupportsCheckMode() bool { return true }
func (p *UnarchivePlugin) SupportsLocalMode() bool { return true }
