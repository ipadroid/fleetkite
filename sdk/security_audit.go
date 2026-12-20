package sdk

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/ipadroid/fleetkite/sdk/securityaudit"
	"github.com/ipadroid/fleetkite/sdk/store"
)

const (
	maxSecurityAuditOutputBytes = 2 << 20
	perHostSecurityAuditTimeout = 30 * time.Second
)

// SecurityAuditOptions 控制一次安全体检的触发元信息、并发度、发布版本和基线规则。
type SecurityAuditOptions struct {
	ReleaseID         int64                      `json:"release_id,omitempty"`
	TriggerSource     string                     `json:"trigger_source"`
	ScheduledTaskID   int64                      `json:"scheduled_task_id"`
	ScheduledTaskName string                     `json:"scheduled_task_name"`
	TargetSummary     string                     `json:"target_summary"`
	Concurrency       int                        `json:"concurrency"`
	Policy            *securityaudit.AuditPolicy `json:"policy,omitempty"`
}

// RunSecurityAudit 对指定资产执行安全基线体检（内置只读采集或只读体检方案发布版本）并持久化完整报告。
func (a *FleetKite) RunSecurityAudit(
	ctx context.Context,
	hostIDs []int64,
	opts SecurityAuditOptions,
	onProgress func(securityaudit.Progress),
) (*securityaudit.Report, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	seen := make(map[int64]bool, len(hostIDs))
	uniqueIDs := make([]int64, 0, len(hostIDs))
	for _, id := range hostIDs {
		if id > 0 && !seen[id] {
			seen[id] = true
			uniqueIDs = append(uniqueIDs, id)
		}
	}
	if len(uniqueIDs) == 0 || len(uniqueIDs) > store.MaxSecurityAuditTargets {
		return nil, fmt.Errorf("select between 1 and %d assets for security audit", store.MaxSecurityAuditTargets)
	}

	var release *preparedRelease
	if opts.ReleaseID != 0 {
		if opts.ReleaseID < 0 || opts.Policy != nil {
			return nil, errReleaseUnavailable
		}
		var err error
		release, err = a.prepareRelease(opts.ReleaseID)
		if err != nil {
			return nil, err
		}
	}
	hosts := make([]*store.Host, 0, len(uniqueIDs))
	for _, id := range uniqueIDs {
		h, err := a.store.GetHost(id)
		if err != nil {
			return nil, fmt.Errorf("asset %d: %w", id, err)
		}
		hosts = append(hosts, h)
	}

	var policy securityaudit.AuditPolicy
	if release == nil && opts.Policy != nil {
		norm, err := securityaudit.NormalizeAuditPolicy(*opts.Policy)
		if err != nil {
			return nil, err
		}
		policy = norm
	} else if release == nil {
		storedPolicy, err := a.store.GetSecurityAuditPolicy()
		if err != nil {
			return nil, err
		}
		policy = storedPolicy
	}

	concurrency := opts.Concurrency
	if concurrency <= 0 {
		if cfg, err := a.store.GetGlobalConfig(); err == nil && cfg.Concurrency > 0 {
			concurrency = cfg.Concurrency
		} else {
			concurrency = 5
		}
	}
	workerLimit := min(concurrency, 8)
	if workerLimit > len(hosts) {
		workerLimit = len(hosts)
	}
	if workerLimit <= 0 {
		workerLimit = 1
	}

	triggerSource := strings.TrimSpace(opts.TriggerSource)
	if triggerSource == "" {
		triggerSource = "manual"
	}
	targetSummary := strings.TrimSpace(opts.TargetSummary)
	if targetSummary == "" {
		targetSummary = fmt.Sprintf("指定 %d 台主机", len(hosts))
	}

	startedAt := time.Now()
	sourceType := securityaudit.SourceTypeBuiltin
	var playbookID int64
	var playbookName string
	var script string
	if release != nil {
		sourceType = securityaudit.SourceTypeAuditPlan
		playbookID, playbookName = release.PlanID, release.Name
	} else if len(policy.DisabledChecks) == len(securityaudit.BuiltinCheckIDs()) {
		return nil, errors.New("至少启用一项安全检查后再运行体检")
	} else {
		script = securityaudit.BuildCollectScriptWithPolicy(policy)
	}
	hostReports := make([]securityaudit.HostReport, len(hosts))
	sem := make(chan struct{}, workerLimit)
	var scannedCounter atomic.Int32
	var wg sync.WaitGroup

	for i, host := range hosts {
		i, host := i, host
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				hostReports[i] = unreachableHostReport(host, ctx.Err())
				emitAuditProgress(onProgress, len(hosts), int(scannedCounter.Add(1)), hostReports[i])
				return
			}

			var hr securityaudit.HostReport
			if release != nil {
				target, open, err := a.auditTarget(host)
				if err != nil {
					hr = unreachableHostReport(host, err)
				} else {
					hr = runPlanTarget(ctx, release.plan, target, open)
				}
			} else {
				hr = a.auditSingleHost(ctx, host, script, policy)
			}
			hostReports[i] = hr
			emitAuditProgress(onProgress, len(hosts), int(scannedCounter.Add(1)), hr)
		}()
	}
	wg.Wait()

	endedAt := time.Now()
	report := &securityaudit.Report{
		TriggerSource:     triggerSource,
		SourceType:        sourceType,
		PlaybookID:        playbookID,
		PlaybookName:      playbookName,
		ScheduledTaskID:   opts.ScheduledTaskID,
		ScheduledTaskName: opts.ScheduledTaskName,
		TargetSummary:     targetSummary,
		StartedAt:         startedAt,
		EndedAt:           endedAt,
		DurationMS:        endedAt.Sub(startedAt).Milliseconds(),
		TotalHosts:        len(hostReports),
		Hosts:             hostReports,
	}

	if release != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		report.ReleaseID = opts.ReleaseID
		release.annotate(a.store, report)
	}
	summarizeAudit(report)

	id, err := a.store.CreateSecurityAuditReport(report)
	if err != nil {
		return nil, err
	}
	report.ID = id
	return report, nil
}

// summarizeAudit aggregates each newly collected report once. Missing scores
// do not dilute the average or hide confirmed risks on a partially checked host.
func summarizeAudit(report *securityaudit.Report) {
	scoreSum := 0
	var incomplete, hasEvidence bool
	for i := range report.Hosts {
		hr := &report.Hosts[i]
		if hr.Status == securityaudit.HostStatusScanned {
			report.ScannedHosts++
			if !hr.ScoreUnavailable {
				scoreSum += hr.Score
				report.ScoredHosts++
			} else if hr.CompletedChecks < hr.ApplicableChecks {
				incomplete = true
			}
			hasEvidence = hasEvidence || hr.CompletedChecks > 0 || hr.HighCount+hr.MediumCount+hr.LowCount > 0
			report.HighCount += hr.HighCount
			report.MediumCount += hr.MediumCount
			report.LowCount += hr.LowCount
			report.InfoCount += hr.InfoCount
			report.PassCount += hr.PassCount
		} else {
			hr.ScoreUnavailable = true
			report.UnreachableHosts++
		}
	}

	report.ScoreUnavailable = report.ScoredHosts == 0
	if !report.ScoreUnavailable {
		report.AverageScore = scoreSum / report.ScoredHosts
	}
	switch {
	case report.ScannedHosts == report.TotalHosts && !incomplete:
		report.Status = securityaudit.ReportStatusCompleted
	case hasEvidence || report.ScoredHosts > 0:
		report.Status = securityaudit.ReportStatusPartial
	default:
		report.Status = securityaudit.ReportStatusFailed
	}

	report.TopRisks = securityaudit.BuildTopRisks(report.Hosts, 5)
	if report.TopRisks == nil {
		report.TopRisks = []string{}
	}
}

// RunSecurityAudit 执行安全体检（ExecutionRunner 便捷代理入口）。
func (r *ExecutionRunner) RunSecurityAudit(
	ctx context.Context,
	hostIDs []int64,
	opts SecurityAuditOptions,
	onProgress func(securityaudit.Progress),
) (*securityaudit.Report, error) {
	return r.sdk.RunSecurityAudit(ctx, hostIDs, opts, onProgress)
}

func (a *FleetKite) auditSingleHost(ctx context.Context, host *store.Host, script string, policy securityaudit.AuditPolicy) securityaudit.HostReport {
	hostCtx, cancel := context.WithTimeout(ctx, perHostSecurityAuditTimeout)
	defer cancel()

	sshCfg, err := a.inventory.sshConfigForHost(host)
	if err != nil {
		return unreachableHostReport(host, err)
	}
	meta := securityaudit.HostMeta{
		HostID: host.ID,
		Name:   host.Name,
		IP:     sshCfg.Host,
		Port:   sshCfg.Port,
		User:   sshCfg.User,
	}

	client, err := util.NewSSHClientWithContext(hostCtx, sshCfg)
	if err != nil {
		var unknown *util.UnknownHostKeyError
		if errors.As(err, &unknown) {
			err = fmt.Errorf("未验证的 SSH 主机密钥 (%s %s)，请先核对并信任指纹: %w", unknown.KeyType, unknown.Fingerprint, err)
		}
		return securityaudit.HostReport{
			HostID: meta.HostID, Name: meta.Name, IP: meta.IP, Port: meta.Port, User: meta.User,
			Status: securityaudit.HostStatusUnreachable,
			Error:  err.Error(),
			Grade:  securityaudit.GradeUnreachable,
		}
	}
	defer client.Close()
	stop := context.AfterFunc(hostCtx, func() { _ = client.Close() })
	defer stop()

	session, err := client.NewSession()
	if err != nil {
		return securityaudit.HostReport{
			HostID: meta.HostID, Name: meta.Name, IP: meta.IP, Port: meta.Port, User: meta.User,
			Status: securityaudit.HostStatusError,
			Error:  fmt.Sprintf("创建 SSH 会话失败: %v", err),
			Grade:  securityaudit.GradeUnreachable,
		}
	}
	defer session.Close()

	var stdout auditLimitedBuffer
	var stderr auditLimitedBuffer
	session.Stdout = &stdout
	session.Stderr = &stderr
	runErr := session.Run(script)
	rawOut := stdout.String()
	if runErr != nil && !strings.Contains(rawOut, "===FK_AUDIT:meta===") {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = runErr.Error()
		} else {
			msg = fmt.Sprintf("%v: %s", runErr, msg)
		}
		return securityaudit.HostReport{
			HostID: meta.HostID, Name: meta.Name, IP: meta.IP, Port: meta.Port, User: meta.User,
			Status: securityaudit.HostStatusError,
			Error:  msg,
			Grade:  securityaudit.GradeUnreachable,
		}
	}
	if !strings.Contains(rawOut, "===FK_AUDIT:meta===") {
		return securityaudit.HostReport{
			HostID: meta.HostID, Name: meta.Name, IP: meta.IP, Port: meta.Port, User: meta.User,
			Status: securityaudit.HostStatusError,
			Error:  "远端未返回有效的安全体检标记输出",
			Grade:  securityaudit.GradeUnreachable,
		}
	}
	return securityaudit.ParseBuiltinHostOutput(meta, rawOut, policy, runErr != nil || stdout.truncated)
}

func unreachableHostReport(host *store.Host, err error) securityaudit.HostReport {
	port := host.Port
	if port <= 0 {
		port = 22
	}
	errMsg := "unreachable"
	if err != nil {
		errMsg = err.Error()
	}
	return securityaudit.HostReport{
		HostID:   host.ID,
		Name:     host.Name,
		IP:       host.IP,
		Port:     port,
		User:     host.User,
		Status:   securityaudit.HostStatusUnreachable,
		Error:    errMsg,
		Score:    0,
		Grade:    securityaudit.GradeUnreachable,
		Findings: []securityaudit.Finding{},
	}
}

func emitAuditProgress(cb func(securityaudit.Progress), total, scanned int, hr securityaudit.HostReport) {
	if cb == nil {
		return
	}
	label := hr.Name
	if label == "" {
		label = hr.IP
	}
	cb(securityaudit.Progress{
		TotalHosts:   total,
		ScannedHosts: scanned,
		CurrentHost:  label,
		HostID:       hr.HostID,
		Status:       hr.Status,
	})
}

type auditLimitedBuffer struct {
	buf       bytes.Buffer
	truncated bool
}

func (b *auditLimitedBuffer) Write(p []byte) (int, error) {
	remain := maxSecurityAuditOutputBytes - b.buf.Len()
	if len(p) > remain {
		b.truncated = true
	}
	if remain > 0 {
		if len(p) > remain {
			_, _ = b.buf.Write(p[:remain])
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *auditLimitedBuffer) String() string {
	return b.buf.String()
}
