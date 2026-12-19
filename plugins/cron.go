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

func (p *CronPlugin) Validate(args map[string]interface{}) error {
	name, _ := config.GetStringArg(args, "name", "")
	if name == "" {
		return fmt.Errorf("name is required for cron plugin")
	}

	state, _ := config.GetStringArg(args, "state", "present")
	if state == "present" {
		job, _ := config.GetStringArg(args, "job", "")
		if job == "" {
			return fmt.Errorf("job is required when state is present")
		}
	} else if state != "absent" {
		return fmt.Errorf("invalid state '%s': must be present or absent", state)
	}

	return nil
}

func (p *CronPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	result, _, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
	return result, err
}

// ExecuteWithWriteOutcome 执行 crontab 变更并单独返回远端写入证据。
func (p *CronPlugin) ExecuteWithWriteOutcome(ctx context.Context, conn plugin.ServerConnection, args map[string]any) (plugin.Result, plugin.WriteOutcome, error) {
	var writes plugin.WriteOutcome
	name, _ := config.GetStringArg(args, "name", "")
	job, _ := config.GetStringArg(args, "job", "")
	minute, _ := config.GetStringArg(args, "minute", "*")
	hour, _ := config.GetStringArg(args, "hour", "*")
	day, _ := config.GetStringArg(args, "day", "*")
	month, _ := config.GetStringArg(args, "month", "*")
	weekday, _ := config.GetStringArg(args, "weekday", "*")
	user, _ := config.GetStringArg(args, "user", "")
	state, _ := config.GetStringArg(args, "state", "present")

	disabled := false
	if v, exists := args["disabled"]; exists {
		switch val := v.(type) {
		case bool:
			disabled = val
		case string:
			lower := strings.ToLower(val)
			disabled = (lower == "yes" || lower == "true" || lower == "1")
		}
	}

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

	writeSession, err := conn.NewSession()
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("failed to create write session: %w", err)
	}
	defer writeSession.Close()

	stdin, err := writeSession.StdinPipe()
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("failed to get stdin pipe: %w", err)
	}

	if err := ctx.Err(); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}

	if err := writeSession.Start(writeCmd); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("failed to start crontab command: %w", err)
	}

	// 写入命令已启动，后续任意写入/关闭/等待失败或回执丢失均视为未确认
	writes.Unconfirmed = true

	if _, err := stdin.Write([]byte(newCrontab)); err != nil {
		_ = stdin.Close()
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("failed to write crontab data: %w", err)
	}
	if err := stdin.Close(); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("failed to close crontab stdin: %w", err)
	}

	if err := writeSession.Wait(); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("crontab write failed: %w", err)
	}

	return plugin.Result{
		Status: plugin.StatusChanged,
		Msg:    msg,
	}, plugin.WriteOutcome{Applied: true}, nil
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
	line := strings.TrimRight(stderr, "\r\n")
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
	lines := strings.Split(content, "\n")

	// 清理尾部多余空行
	var cleanLines []string
	for _, l := range lines {
		cleanLines = append(cleanLines, l)
	}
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
