package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/ipadroid/fleetkite/sdk"
	"github.com/ipadroid/fleetkite/sdk/securityaudit"
	"github.com/ipadroid/fleetkite/sdk/store"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

func (a *App) runtimeContext() context.Context {
	if a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}

// RunSecurityAudit 对指定主机列表执行只读安全基线体检。
func (a *App) RunSecurityAudit(hostIDs []int64) (*securityaudit.Report, error) {
	if a.sdk == nil {
		return nil, errors.New("SDK not initialized")
	}
	report, err := a.sdk.RunSecurityAudit(
		a.runtimeContext(),
		hostIDs,
		sdk.SecurityAuditOptions{TriggerSource: "manual"},
		func(p securityaudit.Progress) {
			a.emitEvent("security:progress", p)
		},
	)
	if err == nil && report != nil {
		a.emitEvent("security:updated", map[string]any{"report_id": report.ID})
	}
	return report, err
}

// GetSecurityAuditScript 返回当前已启用的只读采集脚本正文，供用户透明查阅与复制。
func (a *App) GetSecurityAuditScript() string {
	policy, err := a.GetSecurityAuditPolicy()
	if err != nil {
		return ""
	}
	return securityaudit.BuildCollectScriptWithPolicy(policy)
}

// GetSecurityAuditPolicy 读取当前生效的安全体检基线规则配置。
func (a *App) GetSecurityAuditPolicy() (securityaudit.AuditPolicy, error) {
	if a.sdk == nil {
		return securityaudit.AuditPolicy{}, errors.New("SDK not initialized")
	}
	return a.sdk.Store().GetSecurityAuditPolicy()
}

// SaveSecurityAuditPolicy 校验并保存安全体检基线规则配置。
func (a *App) SaveSecurityAuditPolicy(policy securityaudit.AuditPolicy) (securityaudit.AuditPolicy, error) {
	if a.sdk == nil {
		return securityaudit.AuditPolicy{}, errors.New("SDK not initialized")
	}
	if err := a.sdk.Store().SaveSecurityAuditPolicy(policy); err != nil {
		return securityaudit.AuditPolicy{}, err
	}
	saved, err := a.sdk.Store().GetSecurityAuditPolicy()
	if err == nil {
		a.emitEvent("security:policy_updated", saved)
	}
	return saved, err
}

// ResetSecurityAuditPolicy 重置安全体检基线规则配置为默认值。
func (a *App) ResetSecurityAuditPolicy() (securityaudit.AuditPolicy, error) {
	if a.sdk == nil {
		return securityaudit.AuditPolicy{}, errors.New("SDK not initialized")
	}
	reset, err := a.sdk.Store().ResetSecurityAuditPolicy()
	if err == nil {
		a.emitEvent("security:policy_updated", reset)
	}
	return reset, err
}

// CreateAuditPlaybook 基于当前基线规则与目标主机生成可编辑的标准巡检剧本并存入项目库。
func (a *App) CreateAuditPlaybook(hostIDs []int64) (int64, error) {
	if a.sdk == nil {
		return 0, errors.New("SDK not initialized")
	}
	seen := make(map[int64]bool, len(hostIDs))
	remHosts := make([]securityaudit.RemediationHost, 0, len(hostIDs))
	for _, id := range hostIDs {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		h, err := a.sdk.Store().GetHost(id)
		if err != nil {
			return 0, fmt.Errorf("asset %d: %w", id, err)
		}
		port := h.Port
		if port <= 0 {
			port = 22
		}
		remHosts = append(remHosts, securityaudit.RemediationHost{
			HostID: h.ID,
			Name:   h.Name,
			IP:     h.IP,
			Port:   port,
			User:   h.User,
		})
	}

	policy, err := a.sdk.Store().GetSecurityAuditPolicy()
	if err != nil {
		return 0, err
	}
	baseName, yamlContent, err := securityaudit.BuildAuditPlaybook(remHosts, policy)
	if err != nil {
		return 0, err
	}
	projectName := fmt.Sprintf("%s (%s)", baseName, time.Now().Format("2006-01-02"))
	projectID, _, err := a.sdk.Store().CreateImportedProject(projectName, yamlContent, "")
	if err != nil {
		return 0, err
	}
	return projectID, nil
}

// RunSecurityAuditByTarget 按范围（all / groups / hosts）解析目标主机并执行安全体检。
func (a *App) RunSecurityAuditByTarget(scope string, groupIDs []int64, hostIDs []int64) (*securityaudit.Report, error) {
	return a.RunSecurityAuditWithOptions(scope, groupIDs, hostIDs, 0)
}

// RunSecurityAuditWithOptions 按目标范围与可选自定义巡检剧本 ID 执行安全体检并持久化报告。
func (a *App) RunSecurityAuditWithOptions(scope string, groupIDs []int64, hostIDs []int64, playbookID int64) (*securityaudit.Report, error) {
	return a.runSecurityTarget(scope, groupIDs, hostIDs, playbookID, 0)
}

func (a *App) RunSecurityAuditRelease(scope string, groupIDs []int64, hostIDs []int64, releaseID int64) (*securityaudit.Report, error) {
	if releaseID <= 0 {
		return nil, errors.New("a published audit version is required")
	}
	return a.runSecurityTarget(scope, groupIDs, hostIDs, 0, releaseID)
}

func (a *App) runSecurityTarget(scope string, groupIDs []int64, hostIDs []int64, playbookID, releaseID int64) (*securityaudit.Report, error) {
	if a.sdk == nil {
		return nil, errors.New("SDK not initialized")
	}
	ref := store.SecurityAuditTargetRef{
		Scope:      scope,
		GroupIDs:   groupIDs,
		HostIDs:    hostIDs,
		PlaybookID: playbookID,
		ReleaseID:  releaseID,
	}
	resolvedIDs, summary, err := a.sdk.Store().ResolveSecurityAuditHostIDs(ref)
	if err != nil {
		return nil, err
	}
	if len(resolvedIDs) == 0 {
		return nil, errors.New("所选目标范围内暂无主机资产")
	}
	if playbookID > 0 {
		if _, err := a.sdk.Store().GetProject(playbookID); err != nil {
			return nil, err
		}
	}
	report, err := a.sdk.RunSecurityAudit(
		a.runtimeContext(),
		resolvedIDs,
		sdk.SecurityAuditOptions{
			TriggerSource: "manual",
			TargetSummary: summary,
			PlaybookID:    playbookID, ReleaseID: releaseID,
		},
		func(p securityaudit.Progress) {
			a.emitEvent("security:progress", p)
		},
	)
	if err == nil && report != nil {
		a.emitEvent("security:updated", map[string]any{"report_id": report.ID})
	}
	return report, err
}

// ListSecurityAuditReports 返回历史安全体检报告摘要列表。
func (a *App) ListSecurityAuditReports(limit int) ([]store.SecurityAuditReportSummary, error) {
	if a.sdk == nil {
		return nil, errors.New("SDK not initialized")
	}
	return a.sdk.Store().ListSecurityAuditReports(limit, 0)
}

// GetSecurityAuditReport 获取单份完整安全体检报告详情。
func (a *App) GetSecurityAuditReport(id int64) (*securityaudit.Report, error) {
	if a.sdk == nil {
		return nil, errors.New("SDK not initialized")
	}
	return a.sdk.Store().GetSecurityAuditReport(id)
}

// DeleteSecurityAuditReport 删除历史安全体检报告。
func (a *App) DeleteSecurityAuditReport(id int64) error {
	if a.sdk == nil {
		return errors.New("SDK not initialized")
	}
	err := a.sdk.Store().DeleteSecurityAuditReport(id)
	if err == nil {
		a.emitEvent("security:updated", map[string]any{"deleted_id": id})
	}
	return err
}

// ExportSecurityAuditHTML 弹出保存对话框并导出自包含离线 HTML 安全体检报告。
func (a *App) ExportSecurityAuditHTML(id int64) (string, error) {
	if a.sdk == nil {
		return "", errors.New("SDK not initialized")
	}
	report, err := a.sdk.Store().GetSecurityAuditReport(id)
	if err != nil {
		return "", err
	}
	htmlBytes, err := securityaudit.RenderHTMLReport(*report)
	if err != nil {
		return "", err
	}
	path, err := wailsRuntime.SaveFileDialog(a.runtimeContext(), wailsRuntime.SaveDialogOptions{
		Title:           fmt.Sprintf("FleetKite 安全体检报告 #%d", id),
		DefaultFilename: fmt.Sprintf("fleetkite-security-audit-%d.html", id),
		Filters:         []wailsRuntime.FileFilter{{DisplayName: "HTML", Pattern: "*.html"}},
	})
	if err != nil || path == "" {
		return "", err
	}
	if err := os.WriteFile(path, htmlBytes, 0600); err != nil {
		return "", err
	}
	return path, nil
}

// CreateRemediationPlaybook 根据安全体检模板与目标主机生成防锁死加固剧本并存入项目库（绝不自动执行）。
func (a *App) CreateRemediationPlaybook(templateID string, hostIDs []int64) (int64, error) {
	if a.sdk == nil {
		return 0, errors.New("SDK not initialized")
	}
	seen := make(map[int64]bool, len(hostIDs))
	remHosts := make([]securityaudit.RemediationHost, 0, len(hostIDs))
	for _, id := range hostIDs {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		h, err := a.sdk.Store().GetHost(id)
		if err != nil {
			return 0, fmt.Errorf("asset %d: %w", id, err)
		}
		port := h.Port
		if port <= 0 {
			port = 22
		}
		remHosts = append(remHosts, securityaudit.RemediationHost{
			HostID: h.ID,
			Name:   h.Name,
			IP:     h.IP,
			Port:   port,
			User:   h.User,
		})
	}
	if len(remHosts) == 0 {
		return 0, errors.New("请至少选择一台有效主机以生成加固剧本")
	}

	baseName, yamlContent, err := securityaudit.BuildRemediationPlaybook(templateID, remHosts)
	if err != nil {
		return 0, err
	}
	projectName := fmt.Sprintf("%s (%s)", baseName, time.Now().Format("2006-01-02"))
	projectID, _, err := a.sdk.Store().CreateImportedProject(projectName, yamlContent, "")
	if err != nil {
		return 0, err
	}
	return projectID, nil
}
