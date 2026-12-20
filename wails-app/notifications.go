package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ipadroid/fleetkite/sdk/store"
)

const (
	notificationHTTPTimeout = 10 * time.Second
	maxNotificationErrRunes = 500
	defaultTelegramBaseURL  = "https://api.telegram.org"
)

// NotificationCustomSummary 为自定义 Webhook 发送的结构化计数摘要。
type NotificationCustomSummary struct {
	OK          int `json:"ok"`
	Changed     int `json:"changed"`
	Failed      int `json:"failed"`
	Unreachable int `json:"unreachable"`
}

// SecurityNotificationSummary 为安全体检定时任务的脱敏摘要结构。
type SecurityNotificationSummary struct {
	ReleaseID        int64    `json:"release_id,omitempty"`
	ScoreUnavailable bool     `json:"score_unavailable"`
	ScoredHosts      int      `json:"scored_hosts"`
	AverageScore     int      `json:"average_score"`
	TotalHosts       int      `json:"total_hosts"`
	ScannedHosts     int      `json:"scanned_hosts"`
	UnreachableHosts int      `json:"unreachable_hosts"`
	HighCount        int      `json:"high_count"`
	MediumCount      int      `json:"medium_count"`
	LowCount         int      `json:"low_count"`
	TopRisks         []string `json:"top_risks,omitempty"`
}

// NotificationEvent 为单次定时任务执行结果的脱敏通知上下文。
type NotificationEvent struct {
	Event           string                       `json:"event"`
	TaskID          int64                        `json:"task_id"`
	TaskName        string                       `json:"task_name"`
	TargetType      string                       `json:"target_type"`
	TargetName      string                       `json:"target_name"`
	ExecutionID     int64                        `json:"execution_id"`
	Status          string                       `json:"status"`
	CheckMode       bool                         `json:"check_mode"`
	StartedAt       string                       `json:"started_at"`
	EndedAt         string                       `json:"ended_at"`
	OK              int                          `json:"ok"`
	Changed         int                          `json:"changed"`
	Failed          int                          `json:"failed"`
	Unreachable     int                          `json:"unreachable"`
	SecuritySummary *SecurityNotificationSummary `json:"security_summary,omitempty"`
	Error           string                       `json:"error,omitempty"`
}

type notificationCustomPayload struct {
	Event           string                       `json:"event"`
	TaskID          int64                        `json:"task_id"`
	TaskName        string                       `json:"task_name"`
	TargetType      string                       `json:"target_type"`
	TargetName      string                       `json:"target_name"`
	ExecutionID     int64                        `json:"execution_id"`
	Status          string                       `json:"status"`
	CheckMode       bool                         `json:"check_mode"`
	StartedAt       string                       `json:"started_at"`
	EndedAt         string                       `json:"ended_at"`
	Summary         NotificationCustomSummary    `json:"summary"`
	SecuritySummary *SecurityNotificationSummary `json:"security_summary,omitempty"`
	Error           string                       `json:"error,omitempty"`
}

func newNotificationHTTPClient() *http.Client {
	return &http.Client{
		Timeout: notificationHTTPTimeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			// 禁止自动跟随重定向，避免认证信息或 Webhook Token 泄露给第三方主机。
			return http.ErrUseLastResponse
		},
	}
}

func truncateRunes(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if maxLen <= 0 || utf8.RuneCountInString(s) <= maxLen {
		return s
	}
	runes := []rune(s)
	if maxLen <= 3 {
		return string(runes[:maxLen])
	}
	return string(runes[:maxLen-3]) + "..."
}

// resolveSecurityScore 区分显式无分报告与缺少 scored_hosts 字段的历史报告。
// 历史报告的已扫描主机均参与评分，不能把缺省 0 当作真实统计；显式无分时则保留真实参与台数。
func resolveSecurityScore(scoreUnavailable bool, scoredHosts, scannedHosts int) (bool, int) {
	if scoredHosts < 0 {
		scoredHosts = 0
	}
	if scoreUnavailable {
		return true, scoredHosts
	}
	if scoredHosts == 0 && scannedHosts > 0 {
		return false, scannedHosts
	}
	return false, scoredHosts
}

// securityScoreText 统一输出评分、未能评分与参与评分台数，避免缺测被显示为 0 分。
func securityScoreText(scoreUnavailable bool, averageScore, scoredHosts, totalHosts int) string {
	if scoreUnavailable {
		return fmt.Sprintf("未能评分 · 参与评分 %d/%d 台", scoredHosts, totalHosts)
	}
	return fmt.Sprintf("平均分 %d/100 · 参与评分 %d/%d 台", averageScore, scoredHosts, totalHosts)
}

func formatNotificationText(ev NotificationEvent) string {
	if ev.TargetType == store.TargetTypeSecurityAudit || ev.SecuritySummary != nil {
		var lines []string
		lines = append(lines, fmt.Sprintf("[FleetKite] 定时安全体检通知: %s", ev.TaskName))
		if ev.TargetName != "" {
			lines = append(lines, fmt.Sprintf("体检范围: %s", ev.TargetName))
		}
		if s := ev.SecuritySummary; s != nil {
			unavailable, scoredHosts := resolveSecurityScore(s.ScoreUnavailable, s.ScoredHosts, s.ScannedHosts)
			riskLabel := "风险统计"
			if unavailable {
				riskLabel = "已知风险统计"
			}
			lines = append(lines,
				fmt.Sprintf("报告状态: %s (报告 #%d · %s)", ev.Status, ev.ExecutionID, securityScoreText(unavailable, s.AverageScore, scoredHosts, s.TotalHosts)),
				fmt.Sprintf("主机覆盖: 已扫描 %d/%d 台 (不可达 %d 台)", s.ScannedHosts, s.TotalHosts, s.UnreachableHosts),
				fmt.Sprintf("%s: 高危=%d 中危=%d 低危=%d", riskLabel, s.HighCount, s.MediumCount, s.LowCount),
			)
			for i, risk := range s.TopRisks {
				if i >= 5 {
					break
				}
				lines = append(lines, fmt.Sprintf("• %s", truncateRunes(risk, 180)))
			}
		} else {
			lines = append(lines, fmt.Sprintf("报告状态: %s (#%d)", ev.Status, ev.ExecutionID))
		}
		if ev.StartedAt != "" {
			lines = append(lines, fmt.Sprintf("开始时间: %s", ev.StartedAt))
		}
		if ev.EndedAt != "" {
			lines = append(lines, fmt.Sprintf("结束时间: %s", ev.EndedAt))
		}
		if msg := truncateRunes(ev.Error, maxNotificationErrRunes); msg != "" {
			lines = append(lines, fmt.Sprintf("摘要说明: %s", msg))
		}
		return strings.Join(lines, "\n")
	}

	modeLabel := "正式执行"
	if ev.CheckMode {
		modeLabel = "差异预检 (Check)"
	}
	var lines []string
	lines = append(lines, fmt.Sprintf("[FleetKite] 定时任务通知: %s", ev.TaskName))
	if ev.TargetName != "" {
		lines = append(lines, fmt.Sprintf("目标剧本: %s", ev.TargetName))
	}
	lines = append(lines,
		fmt.Sprintf("执行状态: %s (#%d · %s)", ev.Status, ev.ExecutionID, modeLabel),
		fmt.Sprintf("统计计数: ok=%d changed=%d failed=%d unreachable=%d", ev.OK, ev.Changed, ev.Failed, ev.Unreachable),
	)
	if ev.StartedAt != "" {
		lines = append(lines, fmt.Sprintf("开始时间: %s", ev.StartedAt))
	}
	if ev.EndedAt != "" {
		lines = append(lines, fmt.Sprintf("结束时间: %s", ev.EndedAt))
	}
	if msg := truncateRunes(ev.Error, maxNotificationErrRunes); msg != "" {
		lines = append(lines, fmt.Sprintf("错误摘要: %s", msg))
	}
	return strings.Join(lines, "\n")
}

func formatNotificationMarkdown(ev NotificationEvent) (string, string) {
	if ev.TargetType == store.TargetTypeSecurityAudit || ev.SecuritySummary != nil {
		title := fmt.Sprintf("FleetKite 安全体检: %s (%s)", ev.TaskName, ev.Status)
		var lines []string
		lines = append(lines, fmt.Sprintf("### FleetKite 定时安全体检通知 · %s", ev.TaskName))
		if ev.TargetName != "" {
			lines = append(lines, fmt.Sprintf("- **范围**: %s", ev.TargetName))
		}
		if s := ev.SecuritySummary; s != nil {
			unavailable, scoredHosts := resolveSecurityScore(s.ScoreUnavailable, s.ScoredHosts, s.ScannedHosts)
			riskLabel := "风险"
			if unavailable {
				riskLabel = "已知风险"
			}
			lines = append(lines,
				fmt.Sprintf("- **状态**: %s (报告 `#%d` · %s)", ev.Status, ev.ExecutionID, securityScoreText(unavailable, s.AverageScore, scoredHosts, s.TotalHosts)),
				fmt.Sprintf("- **主机**: 已扫描 %d/%d 台，不可达 %d 台", s.ScannedHosts, s.TotalHosts, s.UnreachableHosts),
				fmt.Sprintf("- **%s**: 高危 %d · 中危 %d · 低危 %d", riskLabel, s.HighCount, s.MediumCount, s.LowCount),
			)
			for i, risk := range s.TopRisks {
				if i >= 5 {
					break
				}
				lines = append(lines, fmt.Sprintf("  - %s", truncateRunes(risk, 180)))
			}
		} else {
			lines = append(lines, fmt.Sprintf("- **状态**: %s (`#%d`)", ev.Status, ev.ExecutionID))
		}
		if msg := truncateRunes(ev.Error, maxNotificationErrRunes); msg != "" {
			lines = append(lines, fmt.Sprintf("- **摘要**: %s", msg))
		}
		return title, strings.Join(lines, "\n")
	}

	title := fmt.Sprintf("FleetKite: %s (%s)", ev.TaskName, ev.Status)
	modeLabel := "正式执行"
	if ev.CheckMode {
		modeLabel = "差异预检"
	}
	var lines []string
	lines = append(lines,
		fmt.Sprintf("### FleetKite 定时任务通知 · %s", ev.TaskName),
		fmt.Sprintf("- **状态**: %s (`#%d` · %s)", ev.Status, ev.ExecutionID, modeLabel),
	)
	if ev.TargetName != "" {
		lines = append(lines, fmt.Sprintf("- **剧本**: %s", ev.TargetName))
	}
	lines = append(lines,
		fmt.Sprintf("- **统计**: ok=%d, changed=%d, failed=%d, unreachable=%d", ev.OK, ev.Changed, ev.Failed, ev.Unreachable),
	)
	if msg := truncateRunes(ev.Error, maxNotificationErrRunes); msg != "" {
		lines = append(lines, fmt.Sprintf("- **摘要**: %s", msg))
	}
	return title, strings.Join(lines, "\n")
}

func buildChannelRequestPayload(ch store.NotificationChannel, ev NotificationEvent, now time.Time) (targetURL string, headers map[string]string, body []byte, err error) {
	ev.Error = truncateRunes(ev.Error, maxNotificationErrRunes)
	headers = map[string]string{"Content-Type": "application/json"}

	switch ch.Kind {
	case "feishu":
		if err := store.ValidateWebhookURL(ch.Config.URL); err != nil {
			return "", nil, nil, err
		}
		targetURL = ch.Config.URL
		payload := map[string]any{
			"msg_type": "text",
			"content": map[string]string{
				"text": formatNotificationText(ev),
			},
		}
		if secret := strings.TrimSpace(ch.Config.Secret); secret != "" {
			ts := strconv.FormatInt(now.Unix(), 10)
			payload["timestamp"] = ts
			payload["sign"] = computeFeishuSign(ts, secret)
		}
		body, err = json.Marshal(payload)
		return targetURL, headers, body, err

	case "dingtalk":
		if err := store.ValidateWebhookURL(ch.Config.URL); err != nil {
			return "", nil, nil, err
		}
		targetURL = ch.Config.URL
		if secret := strings.TrimSpace(ch.Config.Secret); secret != "" {
			ts := strconv.FormatInt(now.UnixMilli(), 10)
			sig := computeDingTalkSign(ts, secret)
			sep := "?"
			if strings.Contains(targetURL, "?") {
				sep = "&"
			}
			targetURL = targetURL + sep + "timestamp=" + url.QueryEscape(ts) + "&sign=" + url.QueryEscape(sig)
		}
		title, md := formatNotificationMarkdown(ev)
		body, err = json.Marshal(map[string]any{
			"msgtype": "markdown",
			"markdown": map[string]string{
				"title": title,
				"text":  md,
			},
		})
		return targetURL, headers, body, err

	case "wecom":
		if err := store.ValidateWebhookURL(ch.Config.URL); err != nil {
			return "", nil, nil, err
		}
		targetURL = ch.Config.URL
		_, md := formatNotificationMarkdown(ev)
		body, err = json.Marshal(map[string]any{
			"msgtype": "markdown",
			"markdown": map[string]string{
				"content": md,
			},
		})
		return targetURL, headers, body, err

	case "telegram":
		base := strings.TrimRight(strings.TrimSpace(ch.Config.BaseURL), "/")
		if base == "" {
			base = defaultTelegramBaseURL
		}
		if err := store.ValidateWebhookURL(base); err != nil {
			return "", nil, nil, err
		}
		if strings.TrimSpace(ch.Config.BotToken) == "" || strings.TrimSpace(ch.Config.ChatID) == "" {
			return "", nil, nil, errors.New("telegram bot_token and chat_id are required")
		}
		targetURL = fmt.Sprintf("%s/bot%s/sendMessage", base, url.PathEscape(ch.Config.BotToken))
		body, err = json.Marshal(map[string]any{
			"chat_id": ch.Config.ChatID,
			"text":    formatNotificationText(ev),
		})
		return targetURL, headers, body, err

	case "slack":
		if err := store.ValidateWebhookURL(ch.Config.URL); err != nil {
			return "", nil, nil, err
		}
		targetURL = ch.Config.URL
		body, err = json.Marshal(map[string]any{
			"text": formatNotificationText(ev),
		})
		return targetURL, headers, body, err

	case "discord":
		if err := store.ValidateWebhookURL(ch.Config.URL); err != nil {
			return "", nil, nil, err
		}
		targetURL = ch.Config.URL
		body, err = json.Marshal(map[string]any{
			"content": formatNotificationText(ev),
		})
		return targetURL, headers, body, err

	case "custom":
		if err := store.ValidateWebhookURL(ch.Config.URL); err != nil {
			return "", nil, nil, err
		}
		targetURL = ch.Config.URL
		for k, v := range ch.Config.Headers {
			headers[k] = v
		}
		eventName := ev.Event
		if eventName == "" {
			eventName = "scheduled_task_completed"
		}
		body, err = json.Marshal(notificationCustomPayload{
			Event:       eventName,
			TaskID:      ev.TaskID,
			TaskName:    ev.TaskName,
			TargetType:  ev.TargetType,
			TargetName:  ev.TargetName,
			ExecutionID: ev.ExecutionID,
			Status:      ev.Status,
			CheckMode:   ev.CheckMode,
			StartedAt:   ev.StartedAt,
			EndedAt:     ev.EndedAt,
			Summary: NotificationCustomSummary{
				OK:          ev.OK,
				Changed:     ev.Changed,
				Failed:      ev.Failed,
				Unreachable: ev.Unreachable,
			},
			SecuritySummary: ev.SecuritySummary,
			Error:           ev.Error,
		})
		return targetURL, headers, body, err

	default:
		return "", nil, nil, fmt.Errorf("unsupported notification channel kind %q", ch.Kind)
	}
}

func computeFeishuSign(timestamp, secret string) string {
	stringToSign := timestamp + "\n" + secret
	mac := hmac.New(sha256.New, []byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func computeDingTalkSign(timestamp, secret string) string {
	stringToSign := timestamp + "\n" + secret
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func sendChannelNotification(ctx context.Context, client *http.Client, ch store.NotificationChannel, ev NotificationEvent, now time.Time) error {
	if client == nil {
		client = newNotificationHTTPClient()
	}
	targetURL, headers, body, err := buildChannelRequestPayload(ch, ev, now)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return sanitizeNotificationError(err, targetURL, ch.Config.BotToken)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return sanitizeNotificationError(err, targetURL, ch.Config.BotToken)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return fmt.Errorf("webhook returned redirect HTTP %d (redirects are blocked)", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook HTTP %d: %s", resp.StatusCode, truncateRunes(string(respBody), 200))
	}
	if err := checkProviderResponseBody(ch.Kind, respBody); err != nil {
		return err
	}
	return nil
}

func checkProviderResponseBody(kind string, body []byte) error {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return nil
	}
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil {
		return nil
	}
	switch kind {
	case "feishu":
		if code, ok := numberField(obj["code"]); ok && code != 0 {
			return fmt.Errorf("feishu error %d: %s", code, truncateRunes(fmt.Sprint(obj["msg"]), 200))
		}
	case "dingtalk", "wecom":
		if code, ok := numberField(obj["errcode"]); ok && code != 0 {
			return fmt.Errorf("%s error %d: %s", kind, code, truncateRunes(fmt.Sprint(obj["errmsg"]), 200))
		}
	case "telegram":
		if okVal, hasOK := obj["ok"].(bool); hasOK && !okVal {
			return fmt.Errorf("telegram error: %s", truncateRunes(fmt.Sprint(obj["description"]), 200))
		}
	}
	return nil
}

func numberField(v any) (int, bool) {
	f, ok := v.(float64)
	if !ok {
		return 0, false
	}
	return int(f), true
}

func sanitizeNotificationError(err error, targetURL, botToken string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	var uErr *url.Error
	if errors.As(err, &uErr) && uErr.Err != nil {
		msg = fmt.Sprintf("%s %s: %v", uErr.Op, store.MaskWebhookURL(targetURL), uErr.Err)
	}
	if targetURL != "" {
		msg = strings.ReplaceAll(msg, targetURL, store.MaskWebhookURL(targetURL))
	}
	if botToken != "" {
		msg = strings.ReplaceAll(msg, botToken, "***")
	}
	return errors.New(truncateRunes(msg, maxNotificationErrRunes))
}
