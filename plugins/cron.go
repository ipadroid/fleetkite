package plugins

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

type CronPlugin struct{}

var _ plugin.WriteAwarePlugin = (*CronPlugin)(nil)

var crontabUserPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*[$]?$`)

func init() {
	plugin.Register(&CronPlugin{})
}

func (p *CronPlugin) Name() string {
	return "cron"
}

type cronArgs struct {
	name, job, user, state            string
	minute, hour, day, month, weekday string
	disabled                          bool
}

func parseCronStringArg(args map[string]any, key, defaultValue string) (string, error) {
	value, err := config.GetStringArg(args, key, defaultValue)
	if err != nil {
		return "", err
	}
	if strings.ContainsAny(value, "\r\n\x00") {
		return "", fmt.Errorf("argument '%s' must not contain newline, carriage return, or NUL", key)
	}
	return value, nil
}

// parseCronArgs 解析并校验 cron 参数；仅在静态 Validate 阶段容许模板化的 state 和 disabled。
func parseCronArgs(args map[string]any, allowTemplates bool) (cronArgs, error) {
	var spec cronArgs
	var err error

	if spec.name, err = parseCronStringArg(args, "name", ""); err != nil {
		return spec, err
	}
	if spec.name == "" {
		return spec, fmt.Errorf("name is required for cron plugin")
	}
	if spec.state, err = parseCronStringArg(args, "state", "present"); err != nil {
		return spec, err
	}
	if spec.job, err = parseCronStringArg(args, "job", ""); err != nil {
		return spec, err
	}
	if spec.user, err = parseCronStringArg(args, "user", ""); err != nil {
		return spec, err
	}
	if spec.minute, err = parseCronStringArg(args, "minute", "*"); err != nil {
		return spec, err
	}
	if spec.hour, err = parseCronStringArg(args, "hour", "*"); err != nil {
		return spec, err
	}
	if spec.day, err = parseCronStringArg(args, "day", "*"); err != nil {
		return spec, err
	}
	if spec.month, err = parseCronStringArg(args, "month", "*"); err != nil {
		return spec, err
	}
	if spec.weekday, err = parseCronStringArg(args, "weekday", "*"); err != nil {
		return spec, err
	}

	switch spec.state {
	case "present":
		if spec.job == "" {
			return spec, fmt.Errorf("job is required when state is present")
		}
	case "absent":
	default:
		if !allowTemplates || !strings.Contains(spec.state, "{{") {
			return spec, fmt.Errorf("argument 'state' must be present or absent")
		}
	}

	if spec.disabled, err = parseBoolOption(args, "disabled", allowTemplates); err != nil {
		return spec, err
	}

	return spec, nil
}

func (p *CronPlugin) Validate(args map[string]interface{}) error {
	_, err := parseCronArgs(args, true)
	return err
}

func (p *CronPlugin) ValidateRendered(args map[string]interface{}) error {
	_, err := parseCronArgs(args, false)
	return err
}

func (p *CronPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	result, _, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
	return result, err
}

// ExecuteWithWriteOutcome 执行 crontab 变更并单独返回远端写入证据。
func (p *CronPlugin) ExecuteWithWriteOutcome(ctx context.Context, conn plugin.ServerConnection, args map[string]any) (plugin.Result, plugin.WriteOutcome, error) {
	var writes plugin.WriteOutcome
	spec, err := parseCronArgs(args, false)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}
	name, job, user, state := spec.name, spec.job, spec.user, spec.state
	minute, hour, day, month, weekday := spec.minute, spec.hour, spec.day, spec.month, spec.weekday
	disabled := spec.disabled

	if err := ctx.Err(); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}

	// 读取当前受控机用户的 crontab 列表（固定 C locale 并分离 stdout/stderr）
	become := plugin.GetBecomeConfigFromArgs(args)
	readCmd := "LC_ALL=C crontab -l"
	if user != "" {
		readCmd = fmt.Sprintf("LC_ALL=C crontab -u %s -l", util.ShellEscape(user))
	}
	readCmd = plugin.WrapWithBecome(readCmd, become)

	currentCrontab, err := readCrontab(ctx, conn, readCmd, expectedCrontabUser(ctx, user, become))
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}

	newCrontab, changed, msg := processCrontab(currentCrontab, name, job, minute, hour, day, month, weekday, state, disabled)
	if !changed {
		return plugin.Result{
			Status: plugin.StatusOk,
			Msg:    msg,
		}, writes, nil
	}

	// 试运行检查
	if plugin.IsCheckMode(ctx) {
		return plugin.Result{
			Status: plugin.StatusChanged,
			Msg:    fmt.Sprintf("[check mode] %s", msg),
		}, writes, nil
	}

	if err := ctx.Err(); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}

	// 回写受控机 crontab
	writeCmd := "LC_ALL=C crontab -"
	if user != "" {
		writeCmd = fmt.Sprintf("LC_ALL=C crontab -u %s -", util.ShellEscape(user))
	}
	writeCmd = plugin.WrapWithBecome(writeCmd, become)

	if err := runRemoteInput(ctx, conn, writeCmd, newCrontab, &writes); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("crontab write failed: %w", err)
	}
	return plugin.Result{Status: plugin.StatusChanged, Msg: msg}, writes, nil
}

// readCrontab 读取目标用户当前 crontab，仅在 exit 1 且 stderr 为单行 "no crontab for USER" 时视为空表。
// 出错时不回显原始 stdout/stderr 内容，避免泄露任务中的敏感信息。
func readCrontab(ctx context.Context, conn plugin.ServerConnection, readCmd, expectedUser string) (string, error) {
	readSession, err := conn.NewSession()
	if err != nil {
		return "", fmt.Errorf("failed to create read session: %w", err)
	}
	defer readSession.Close()

	var stdout, stderr bytes.Buffer
	readSession.Stdout = &stdout
	readSession.Stderr = &stderr

	if err := ctx.Err(); err != nil {
		return "", err
	}

	err = readSession.Run(readCmd)
	if err == nil {
		return stdout.String(), nil
	}
	if hasRemoteExitStatus(err, 1) && isNoCrontabForUser(stdout.String(), stderr.String(), expectedUser) {
		return "", nil
	}
	return "", fmt.Errorf("failed to read crontab: %w", err)
}

func expectedCrontabUser(ctx context.Context, user string, become plugin.BecomeConfig) string {
	if user != "" {
		return user
	}
	if become.Enabled {
		if become.User != "" {
			return become.User
		}
		return "root"
	}
	if ctx != nil {
		if sshUser, ok := ctx.Value(plugin.ContextKeySSHUser).(string); ok && sshUser != "" {
			return sshUser
		}
	}
	return ""
}

func isNoCrontabForUser(stdout, stderr, expectedUser string) bool {
	if stdout != "" {
		return false
	}
	line := strings.TrimSuffix(strings.TrimSuffix(stderr, "\n"), "\r")
	if strings.ContainsAny(line, "\r\n") {
		return false
	}
	const prefix = "no crontab for "
	if !strings.HasPrefix(line, prefix) {
		return false
	}
	gotUser := strings.TrimPrefix(line, prefix)
	if expectedUser != "" {
		return gotUser == expectedUser
	}
	return crontabUserPattern.MatchString(gotUser)
}

// processCrontab 解析并更新 crontab 文本内容
func processCrontab(content, name, job, minute, hour, day, month, weekday, state string, disabled bool) (string, bool, string) {
	tag := fmt.Sprintf("# FleetKite: %s", name)
	cleanLines := strings.Split(content, "\n")

	// 清理尾部多余空行
	for len(cleanLines) > 0 && strings.TrimSpace(cleanLines[len(cleanLines)-1]) == "" {
		cleanLines = cleanLines[:len(cleanLines)-1]
	}

	// 查找现有注释 tag 所在位置
	tagIdx := -1
	for i, l := range cleanLines {
		if strings.TrimSpace(l) == tag {
			tagIdx = i
			break
		}
	}

	expectedJobLine := fmt.Sprintf("%s %s %s %s %s %s", minute, hour, day, month, weekday, job)
	if disabled {
		expectedJobLine = "#" + expectedJobLine
	}

	if state == "absent" {
		if tagIdx == -1 {
			return content, false, fmt.Sprintf("Cron job '%s' is already absent", name)
		}
		// 移除 tag 及其后紧随的任务行
		removeCount := 1
		if tagIdx+1 < len(cleanLines) && (strings.HasPrefix(strings.TrimSpace(cleanLines[tagIdx+1]), "#") || isCronScheduleLine(cleanLines[tagIdx+1])) {
			removeCount = 2
		}
		newLines := append(cleanLines[:tagIdx], cleanLines[tagIdx+removeCount:]...)
		result := strings.Join(newLines, "\n")
		if len(result) > 0 && !strings.HasSuffix(result, "\n") {
			result += "\n"
		}
		return result, true, fmt.Sprintf("Cron job '%s' removed", name)
	}

	// state == "present"
	if tagIdx != -1 {
		// 已存在 tag
		if tagIdx+1 < len(cleanLines) {
			currentJobLine := strings.TrimSpace(cleanLines[tagIdx+1])
			if currentJobLine == expectedJobLine {
				return content, false, fmt.Sprintf("Cron job '%s' is already up to date", name)
			}
			// 内容不同，更新
			cleanLines[tagIdx+1] = expectedJobLine
			result := strings.Join(cleanLines, "\n") + "\n"
			return result, true, fmt.Sprintf("Cron job '%s' updated", name)
		}
		// 只有 tag 没有任务行，补全
		cleanLines = append(cleanLines, expectedJobLine)
		result := strings.Join(cleanLines, "\n") + "\n"
		return result, true, fmt.Sprintf("Cron job '%s' updated", name)
	}

	// 不存在 tag，追加新任务
	cleanLines = append(cleanLines, tag, expectedJobLine)
	result := strings.Join(cleanLines, "\n") + "\n"
	return result, true, fmt.Sprintf("Cron job '%s' added", name)
}

func isCronScheduleLine(line string) bool {
	fields := strings.Fields(line)
	return len(fields) >= 6
}

func (p *CronPlugin) SupportsCheckMode() bool { return true }
