package plugins

import (
	"context"
	"fmt"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

type CronPlugin struct{}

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

	// 读取当前受控机用户的 crontab 列表
	readCmd := "crontab -l"
	if user != "" {
		readCmd = fmt.Sprintf("crontab -u %s -l", util.ShellEscape(user))
	}
	readCmd = plugin.WrapWithBecome(readCmd, plugin.GetBecomeConfigFromArgs(args))

	currentCrontab := ""
	readSession, err := conn.NewSession()
	if err == nil {
		out, _ := readSession.CombinedOutput(readCmd)
		readSession.Close()
		currentCrontab = string(out)
		// 如果提示 no crontab for user，则视为空文本
		if strings.Contains(currentCrontab, "no crontab for") {
			currentCrontab = ""
		}
	}

	newCrontab, changed, msg := processCrontab(currentCrontab, name, job, minute, hour, day, month, weekday, state, disabled)
	if !changed {
		return plugin.Result{
			Status: plugin.StatusOk,
			Msg:    msg,
		}, nil
	}

	// 试运行检查
	if plugin.IsCheckMode(ctx) {
		return plugin.Result{
			Status: plugin.StatusChanged,
			Msg:    fmt.Sprintf("[check mode] %s", msg),
		}, nil
	}

	// 回写受控机 crontab
	writeCmd := "crontab -"
	if user != "" {
		writeCmd = fmt.Sprintf("crontab -u %s -", util.ShellEscape(user))
	}
	writeCmd = plugin.WrapWithBecome(writeCmd, plugin.GetBecomeConfigFromArgs(args))

	writeSession, err := conn.NewSession()
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to create write session: %w", err)
	}
	defer writeSession.Close()

	stdin, err := writeSession.StdinPipe()
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to get stdin pipe: %w", err)
	}

	if err := writeSession.Start(writeCmd); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to start crontab command: %w", err)
	}

	if _, err := stdin.Write([]byte(newCrontab)); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to write crontab data: %w", err)
	}
	stdin.Close()

	if err := writeSession.Wait(); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("crontab write failed: %w", err)
	}

	return plugin.Result{
		Status: plugin.StatusChanged,
		Msg:    msg,
	}, nil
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
