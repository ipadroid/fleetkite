package plugins

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

// asyncJobIDPattern 严格匹配 ASCII 格式的异步作业 ID（fleetkite_async_<十进制纳秒>）。
var asyncJobIDPattern = regexp.MustCompile(`\Afleetkite_async_[0-9]+\z`)

// AsyncStatusPlugin 查询目标主机上 poll: 0 异步作业的状态与输出，不清理也不终止作业。
type AsyncStatusPlugin struct{}

func init() {
	plugin.Register(&AsyncStatusPlugin{})
}

func (p *AsyncStatusPlugin) Name() string {
	return "async_status"
}

// SupportsCheckMode 表明 async_status 为只读查询，可在 check 模式下安全执行。
func (p *AsyncStatusPlugin) SupportsCheckMode() bool {
	return true
}

// parseAsyncStatusJID 统一校验 async_status 的 jid 参数；
// 仅在静态 Validate 阶段允许包含 "{{" 的未渲染模板，错误不回显原始值。
func parseAsyncStatusJID(args map[string]any, allowTemplates bool) (string, error) {
	jid, err := config.GetStringArg(args, "jid", "")
	if err != nil {
		return "", err
	}
	if jid == "" {
		return "", fmt.Errorf("async_status requires 'jid' parameter")
	}
	if (!allowTemplates || !strings.Contains(jid, "{{")) && !asyncJobIDPattern.MatchString(jid) {
		return "", fmt.Errorf("invalid async jid: expected fleetkite_async_<nanoseconds>")
	}
	return jid, nil
}

func (p *AsyncStatusPlugin) Validate(args map[string]interface{}) error {
	_, err := parseAsyncStatusJID(args, true)
	return err
}

// ValidateRendered 严格校验模板渲染后的 async_status 参数，拒绝未渲染模板与非法 jid。
func (p *AsyncStatusPlugin) ValidateRendered(args map[string]any) error {
	_, err := parseAsyncStatusJID(args, false)
	return err
}

func (p *AsyncStatusPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	failed := plugin.Result{Status: plugin.StatusFailed}

	jid, err := parseAsyncStatusJID(args, true)
	if err != nil {
		return failed, err
	}
	if strings.Contains(jid, "{{") {
		if vs, ok := ctx.Value(plugin.ContextKeyVars).(*plugin.VariableStore); ok && vs != nil {
			jid = plugin.RenderString(jid, vs.GetAll())
		}
	}
	if !asyncJobIDPattern.MatchString(jid) {
		return failed, fmt.Errorf("invalid async jid: expected fleetkite_async_<nanoseconds>")
	}

	if err := ctx.Err(); err != nil {
		return failed, err
	}
	if conn == nil {
		return failed, fmt.Errorf("SSH connection is required for async_status")
	}

	// 仅基于校验后的 jid 与固定后缀构造远端文件路径。
	jobDir := "/tmp/" + jid
	rcPath := jobDir + "/rc"
	stdoutPath := jobDir + "/stdout"
	dir := util.ShellEscape(jobDir)
	exitStatus := util.ShellEscape(rcPath)

	probeCmd := fmt.Sprintf(
		"if [ ! -d %[1]s ]; then echo missing; elif [ -L %[1]s ] || [ ! -r %[1]s ] || [ ! -x %[1]s ]; then echo unreadable; elif [ -L %[2]s ]; then echo invalid_rc; elif [ -f %[2]s ]; then echo done; elif [ -e %[2]s ]; then echo invalid_rc; else echo running; fi",
		dir, exitStatus,
	)

	probeOut, err := runAsyncStatusSSH(ctx, conn, probeCmd)
	if err != nil {
		return failed, fmt.Errorf("failed to query async job %s: %w", jid, err)
	}

	switch state := strings.TrimSpace(string(probeOut)); state {
	case "missing":
		return failed, fmt.Errorf("async job %s not found: %s does not exist", jid, jobDir)
	case "unreadable":
		return failed, fmt.Errorf("async job directory %s is not readable", jobDir)
	case "invalid_rc":
		return failed, fmt.Errorf("invalid async exit status path %s", rcPath)
	case "running":
		return plugin.Result{
			Status: plugin.StatusOk,
			Msg:    fmt.Sprintf("Async job %s is still running", jid),
			Data: map[string]interface{}{
				"fleetkite_job_id": jid,
				"finished":         false,
			},
		}, nil
	case "done":
	default:
		return failed, fmt.Errorf("unexpected async status probe output for %s", jid)
	}

	rcOut, err := runAsyncStatusSSH(ctx, conn, asyncStatusReadCommand(jobDir, rcPath))
	if err != nil {
		return failed, fmt.Errorf("failed to read async exit status for %s: %w", jid, err)
	}
	rc, err := plugin.ParseAsyncExitStatus(rcOut)
	if err != nil {
		return failed, fmt.Errorf("%w for %s", err, jid)
	}

	stdoutOut, err := runAsyncStatusSSH(ctx, conn, asyncStatusReadCommand(jobDir, stdoutPath))
	if err != nil {
		return failed, fmt.Errorf("failed to read async stdout for %s: %w", jid, err)
	}
	stdout := strings.TrimSpace(string(stdoutOut))

	return plugin.Result{
		Status: plugin.StatusOk,
		Msg:    fmt.Sprintf("Async job %s finished with rc=%d", jid, rc),
		Data: map[string]interface{}{
			"fleetkite_job_id": jid,
			"finished":         true,
			"rc":               rc,
			"stdout":           stdout,
		},
	}, nil
}

func asyncStatusReadCommand(dir, path string) string {
	return fmt.Sprintf(
		"[ ! -L %[1]s ] && [ -d %[1]s ] && [ ! -L %[2]s ] && [ -f %[2]s ] && cat %[2]s",
		util.ShellEscape(dir), util.ShellEscape(path),
	)
}

func runAsyncStatusSSH(ctx context.Context, conn plugin.ServerConnection, command string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	scopedConn, release := plugin.ContextConnection(ctx, conn)
	defer release()
	session, err := scopedConn.NewSession()
	if err != nil {
		return nil, err
	}
	defer session.Close()
	return plugin.CombinedOutputContext(ctx, session, command)
}
