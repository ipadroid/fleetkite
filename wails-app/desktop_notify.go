package main

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// DesktopNotificationPayload 为推送至前端 toast 与系统原生通知的结构化消息。
type DesktopNotificationPayload struct {
	TaskID      int64  `json:"task_id"`
	TaskName    string `json:"task_name"`
	TargetName  string `json:"target_name"`
	ExecutionID int64  `json:"execution_id"`
	Status      string `json:"status"`
	CheckMode   bool   `json:"check_mode"`
	SummaryText string `json:"summary_text"`
	Error       string `json:"error,omitempty"`
	Timestamp   string `json:"timestamp"`
}

func dispatchDesktopNotification(a *App, payload DesktopNotificationPayload) {
	if a == nil {
		return
	}
	a.emitEvent("scheduled:notification", payload)

	// 仅在真实 Wails 事件上下文存在时异步触发操作系统原生通知，避免单元测试弹窗干扰。
	if a.ctx == nil || a.ctx.Value("events") == nil {
		return
	}
	go func(p DesktopNotificationPayload) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		title, body := formatDesktopNotificationText(p)
		if err := sendOSNativeNotification(ctx, title, body); err != nil {
			log.Printf("desktop native notification: %v", err)
		}
	}(payload)
}

func formatDesktopNotificationText(p DesktopNotificationPayload) (string, string) {
	mode := ""
	if p.CheckMode {
		mode = " [预检]"
	}
	title := fmt.Sprintf("FleetKite 定时任务 · %s%s", p.TaskName, mode)
	parts := []string{fmt.Sprintf("状态: %s", p.Status)}
	if p.TargetName != "" {
		parts = append(parts, fmt.Sprintf("剧本: %s", p.TargetName))
	}
	if p.SummaryText != "" {
		parts = append(parts, p.SummaryText)
	}
	if p.Error != "" {
		parts = append(parts, truncateRunes(p.Error, 160))
	}
	return title, strings.Join(parts, " | ")
}

func sendOSNativeNotification(ctx context.Context, title, body string) error {
	switch runtime.GOOS {
	case "darwin":
		script := buildAppleScriptNotification(title, body)
		return exec.CommandContext(ctx, "osascript", "-e", script).Run()
	case "linux":
		path, err := exec.LookPath("notify-send")
		if err != nil {
			return nil
		}
		return exec.CommandContext(ctx, path, title, body).Run()
	default:
		// Windows 或其他平台静默回退至应用内 scheduled:notification 事件。
		return nil
	}
}

func buildAppleScriptNotification(title, body string) string {
	return fmt.Sprintf(`display notification "%s" with title "%s"`, escapeAppleScriptString(body), escapeAppleScriptString(title))
}

func escapeAppleScriptString(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}
