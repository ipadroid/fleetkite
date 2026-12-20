package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/sdk"
	"github.com/ipadroid/fleetkite/sdk/securityaudit"
	"github.com/ipadroid/fleetkite/sdk/store"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func startMockAuditSSH(t *testing.T, stdout string) (string, int, ssh.PublicKey) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	serverCfg := &ssh.ServerConfig{
		PasswordCallback: func(conn ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if conn.User() != "ops" || string(password) != "audit-secret-pw" {
				return nil, ssh.ErrNoAuth
			}
			return nil, nil
		},
	}
	serverCfg.AddHostKey(signer)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
				sc, chans, reqs, err := ssh.NewServerConn(conn, serverCfg)
				if err != nil {
					return
				}
				defer sc.Close()
				go ssh.DiscardRequests(reqs)
				for newChan := range chans {
					if newChan.ChannelType() != "session" {
						_ = newChan.Reject(ssh.UnknownChannelType, "expected session")
						continue
					}
					ch, requests, err := newChan.Accept()
					if err != nil {
						return
					}
					go func() {
						defer ch.Close()
						for req := range requests {
							if req.Type != "exec" {
								_ = req.Reply(false, nil)
								continue
							}
							_ = req.Reply(true, nil)
							_, _ = io.WriteString(ch, stdout)
							_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{Status: 0}))
							return
						}
					}()
				}
			}()
		}
	}()
	return host, port, signer.PublicKey()
}

func TestAppSecurityAuditEndToEndAndRemediationPlaybook(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	app, cleanup := setupTestApp(t)
	defer cleanup()

	mockStdout := `===FK_AUDIT:meta===
HOSTNAME=app-test-node
PRETTY_NAME="Ubuntu 24.04 LTS"
NPROC=2
===FK_AUDIT:ssh_config===
PermitRootLogin yes
PasswordAuthentication yes
AUTHORIZED_KEYS_USER=1
AUTHORIZED_KEYS_ROOT=0
===FK_AUDIT:ssh_bruteforce===
SOURCE=journalctl
TOTAL_FAILED=0
===FK_AUDIT:exposed_ports===
tcp LISTEN 0 128 0.0.0.0:6379 0.0.0.0:* users:(("redis-server",pid=10,fd=5))
===FK_AUDIT:firewall_fail2ban===
SVC_ufw=inactive
SVC_fail2ban=inactive
FAIL2BAN_PROC=stopped
===FK_AUDIT:privileged_accounts===
UID0=root,
===FK_AUDIT:persistence_check===
---TOP_PROCS---
  PID %CPU COMMAND
  1 1.0 systemd
===FK_AUDIT:system_health===
---DF---
Filesystem Type 1024-blocks Used Available Capacity Mounted on
/dev/sda1 ext4 1000 400 600 40% /
---MEM---
Mem:            2048        500        1000           0         548        1548
---LOAD---
0.20 0.20 0.20
===FK_AUDIT:pending_updates===
SOURCE=apt
TOTAL=0
SECURITY=0
===FK_AUDIT:end===
`
	ip, port, pubKey := startMockAuditSSH(t, mockStdout)
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0700); err != nil {
		t.Fatal(err)
	}
	knownLine := knownhosts.Line([]string{net.JoinHostPort(ip, strconv.Itoa(port))}, pubKey)
	if err := os.WriteFile(filepath.Join(home, ".ssh", "known_hosts"), []byte(knownLine+"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	okID, err := app.CreateHost(&sdk.Host{
		Name: "App Audit Node", IP: ip, Port: port, User: "ops", Password: "audit-secret-pw",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 加入不可达主机验证容错。
	deadLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, deadPortStr, _ := net.SplitHostPort(deadLn.Addr().String())
	deadPort, _ := strconv.Atoi(deadPortStr)
	_ = deadLn.Close()
	deadID, err := app.CreateHost(&sdk.Host{
		Name: "Unreachable Audit Node", IP: "127.0.0.1", Port: deadPort, User: "ops", Password: "audit-secret-pw",
	})
	if err != nil {
		t.Fatal(err)
	}

	report, err := app.RunSecurityAudit([]int64{okID, deadID})
	if err != nil {
		t.Fatalf("RunSecurityAudit failed: %v", err)
	}
	if report.ID <= 0 || report.Status != securityaudit.ReportStatusPartial || report.HighCount == 0 {
		t.Fatalf("unexpected report: %+v", report)
	}

	list, err := app.ListSecurityAuditReports(20)
	if err != nil || len(list) != 1 || list[0].ID != report.ID {
		t.Fatalf("ListSecurityAuditReports mismatch: %+v err=%v", list, err)
	}
	got, err := app.GetSecurityAuditReport(report.ID)
	if err != nil || len(got.Hosts) != 2 {
		t.Fatalf("GetSecurityAuditReport failed: %+v err=%v", got, err)
	}

	// 验证 HTML 渲染包含主机摘要且可直接导出。
	htmlBytes, err := securityaudit.RenderHTMLReport(*got)
	if err != nil || !strings.Contains(string(htmlBytes), "App Audit Node") {
		t.Fatalf("RenderHTMLReport failed: err=%v", err)
	}

	// 验证创建防锁死加固剧本并检查重复创建自动避重命名、不自动产生执行记录。
	projID1, err := app.CreateRemediationPlaybook(securityaudit.TemplateHardenSSH, []int64{okID})
	if err != nil {
		t.Fatalf("CreateRemediationPlaybook #1 failed: %v", err)
	}
	projID2, err := app.CreateRemediationPlaybook(securityaudit.TemplateHardenSSH, []int64{okID})
	if err != nil {
		t.Fatalf("CreateRemediationPlaybook #2 failed: %v", err)
	}
	if projID1 == projID2 {
		t.Fatalf("expected distinct project IDs for repeated remediation creation")
	}
	p1, err := app.sdk.Store().GetProject(projID1)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfigFromYAML(p1.Config)
	if err != nil {
		t.Fatalf("created remediation playbook failed YAML load: %v", err)
	}
	if err := cfg.ValidatePlayTasks(); err != nil {
		t.Fatalf("created remediation playbook failed ValidatePlayTasks: %v", err)
	}
	if execs, err := app.sdk.Store().ListExecutions(projID1, 10); err != nil || len(execs) != 0 {
		t.Fatalf("remediation playbook must never auto-execute, got execs=%+v err=%v", execs, err)
	}

	if err := app.DeleteSecurityAuditReport(report.ID); err != nil {
		t.Fatalf("DeleteSecurityAuditReport failed: %v", err)
	}
}

func TestScheduledSecurityAuditTriggerAndNotifyPolicies(t *testing.T) {
	app, cleanup := setupTestApp(t)
	defer cleanup()
	db := app.sdk.Store()

	var mu sync.Mutex
	var payloads []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(body, &decoded)
		mu.Lock()
		payloads = append(payloads, decoded)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	chID, err := app.CreateNotificationChannel(NotificationChannelInput{
		Name:    "Audit Webhook",
		Kind:    "custom",
		Enabled: true,
		URL:     srv.URL + "/audit-hook",
	})
	if err != nil {
		t.Fatal(err)
	}

	hID, err := db.CreateHost(&store.Host{
		Name: "sched-node", IP: "10.10.0.5", Port: 22, User: "ops", KeyPath: "/tmp/k",
	})
	if err != nil {
		t.Fatal(err)
	}

	taskID, err := app.CreateScheduledTask(ScheduledTaskInput{
		Name:          "Nightly Security Audit",
		Enabled:       true,
		CronExpr:      "0 2 * * *",
		TargetType:    store.TargetTypeSecurityAudit,
		TargetRef:     `{"scope":"all"}`,
		MisfirePolicy: store.MisfirePolicySkip,
		NotifyPolicy:  store.NotifyPolicyOnFailure,
		NotifyDesktop: true,
		ChannelIDs:    []int64{chID},
	})
	if err != nil {
		t.Fatal(err)
	}

	views, err := app.ListScheduledTasks()
	if err != nil || len(views) != 1 || !strings.Contains(views[0].TargetName, "安全体检") {
		t.Fatalf("unexpected scheduled task view: %+v err=%v", views, err)
	}

	// 场景 A：高危风险 -> on_failure 策略应触发 Webhook，且任务状态记为 risk。
	svc := &projectAutomationService{
		app:                  app,
		ctx:                  t.Context(),
		store:                db,
		notifyClient:         srv.Client(),
		activeScheduledTasks: make(map[int64]bool),
		runSecurityAudit: func(_ context.Context, hostIDs []int64, opts sdk.SecurityAuditOptions, _ func(securityaudit.Progress)) (*securityaudit.Report, error) {
			if len(hostIDs) != 1 || hostIDs[0] != hID || opts.TriggerSource != "schedule" {
				t.Fatalf("unexpected audit args: hostIDs=%+v opts=%+v", hostIDs, opts)
			}
			now := time.Now()
			rep := &securityaudit.Report{
				TriggerSource:     opts.TriggerSource,
				ScheduledTaskID:   opts.ScheduledTaskID,
				ScheduledTaskName: opts.ScheduledTaskName,
				TargetSummary:     opts.TargetSummary,
				StartedAt:         now,
				EndedAt:           now.Add(time.Second),
				DurationMS:        1000,
				Status:            securityaudit.ReportStatusCompleted,
				TotalHosts:        1,
				ScannedHosts:      1,
				AverageScore:      70,
				HighCount:         1,
				MediumCount:       1,
				TopRisks:          []string{"[sched-node][高危] SSH 服务安全配置: 允许 root 登录"},
				Hosts:             []securityaudit.HostReport{},
			}
			id, err := db.CreateSecurityAuditReport(rep)
			if err != nil {
				return nil, err
			}
			rep.ID = id
			return rep, nil
		},
	}

	if _, err := svc.runScheduledTaskNow(taskID, time.Now()); err != nil {
		t.Fatalf("runScheduledTaskNow failed: %v", err)
	}
	svc.wg.Wait()

	updatedTask, err := db.GetScheduledTask(taskID)
	if err != nil {
		t.Fatal(err)
	}
	if updatedTask.LastStatus != "risk" || updatedTask.LastExecutionID <= 0 {
		t.Fatalf("expected risk status and report ID in scheduled task, got %+v", updatedTask)
	}

	mu.Lock()
	if len(payloads) != 1 {
		t.Fatalf("expected 1 webhook notification for high risk, got %d", len(payloads))
	}
	secSummary, ok := payloads[0]["security_summary"].(map[string]any)
	if !ok || secSummary["average_score"].(float64) != 70 || secSummary["high_count"].(float64) != 1 {
		t.Fatalf("unexpected security_summary payload: %+v", payloads[0])
	}
	mu.Unlock()

	// 场景 B：仅中危风险 -> on_failure 不通知；切换为 on_change_or_failure 后应通知。
	svc.runSecurityAudit = func(_ context.Context, _ []int64, opts sdk.SecurityAuditOptions, _ func(securityaudit.Progress)) (*securityaudit.Report, error) {
		now := time.Now()
		rep := &securityaudit.Report{
			TriggerSource: opts.TriggerSource,
			TargetSummary: opts.TargetSummary,
			StartedAt:     now,
			EndedAt:       now.Add(time.Second),
			DurationMS:    1000,
			Status:        securityaudit.ReportStatusCompleted,
			TotalHosts:    1,
			ScannedHosts:  1,
			AverageScore:  90,
			MediumCount:   1,
			TopRisks:      []string{"[sched-node][中危] 防火墙"},
			Hosts:         []securityaudit.HostReport{},
		}
		id, err := db.CreateSecurityAuditReport(rep)
		if err != nil {
			return nil, err
		}
		rep.ID = id
		return rep, nil
	}

	if _, err := svc.runScheduledTaskNow(taskID, time.Now()); err != nil {
		t.Fatal(err)
	}
	svc.wg.Wait()
	mu.Lock()
	if len(payloads) != 1 {
		t.Fatalf("expected no extra webhook for medium-only under on_failure, got %d", len(payloads))
	}
	mu.Unlock()

	if err := app.UpdateScheduledTask(taskID, ScheduledTaskInput{
		Name:          "Nightly Security Audit",
		Enabled:       true,
		CronExpr:      "0 2 * * *",
		TargetType:    store.TargetTypeSecurityAudit,
		TargetRef:     `{"scope":"all"}`,
		MisfirePolicy: store.MisfirePolicySkip,
		NotifyPolicy:  store.NotifyPolicyOnChangeOrFailure,
		NotifyDesktop: false,
		ChannelIDs:    []int64{chID},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.runScheduledTaskNow(taskID, time.Now()); err != nil {
		t.Fatal(err)
	}
	svc.wg.Wait()
	mu.Lock()
	if len(payloads) != 2 {
		t.Fatalf("expected webhook for medium-only under on_change_or_failure, got %d", len(payloads))
	}
	mu.Unlock()
}

func TestAppSecurityAuditPolicyCreatePlaybookAndScheduleIntegration(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	app, cleanup := setupTestApp(t)
	defer cleanup()
	db := app.sdk.Store()

	// 1. 规则配置读取、保存、校验与重置
	script := app.GetSecurityAuditScript()
	if !strings.Contains(script, "===FK_AUDIT:ssh_config===") {
		t.Fatalf("expected collect script content, got %q", script)
	}
	defPolicy, err := app.GetSecurityAuditPolicy()
	if err != nil || defPolicy.SSHBruteforceHigh != 200 {
		t.Fatalf("unexpected default policy: %+v err=%v", defPolicy, err)
	}
	savedPolicy, err := app.SaveSecurityAuditPolicy(securityaudit.AuditPolicy{
		DisabledChecks:          []string{securityaudit.FindingPendingUpdates},
		AllowedPorts:            []int{6379},
		SSHBruteforceHigh:       120,
		SSHBruteforceMedium:     15,
		DiskHighPercent:         88,
		DiskMediumPercent:       78,
		MemHighPercent:          92,
		MemMediumPercent:        82,
		HighCPUPercent:          80,
		ExposedPortsMediumCount: 6,
	})
	if err != nil || savedPolicy.SSHBruteforceHigh != 120 || len(savedPolicy.AllowedPorts) != 1 {
		t.Fatalf("SaveSecurityAuditPolicy failed: %+v err=%v", savedPolicy, err)
	}

	if updated := app.GetSecurityAuditScript(); strings.Contains(updated, "===FK_AUDIT:pending_updates===") || !strings.Contains(updated, "===FK_AUDIT:ssh_config===") {
		t.Fatal("script preview did not reflect the current policy")
	}

	// 2. 启动模拟 SSH，保存主机并验证另存为巡检剧本与自定义剧本生成安全报告
	mockOut := `===FK_AUDIT:meta===
HOSTNAME=app-custom-node
NPROC=2
===FK_AUDIT:ssh_config===
PasswordAuthentication no
AUTHORIZED_KEYS_USER=1
===FK_AUDIT:exposed_ports===
tcp LISTEN 0 128 0.0.0.0:6379 0.0.0.0:* users:(("redis-server",pid=1,fd=5))
===FK_AUDIT_CUSTOM:tls_cert|medium|SSL 证书有效期===
SUMMARY: 证书将于 12 天后到期
RECOMMENDATION: 安排续期
`
	ip, port, pubKey := startMockAuditSSH(t, mockOut)
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0700); err != nil {
		t.Fatal(err)
	}
	knownLine := knownhosts.Line([]string{net.JoinHostPort(ip, strconv.Itoa(port))}, pubKey)
	if err := os.WriteFile(filepath.Join(home, ".ssh", "known_hosts"), []byte(knownLine+"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	hostID, err := app.CreateHost(&sdk.Host{
		Name: "Custom Playbook Host", IP: ip, Port: port, User: "ops", Password: "audit-secret-pw",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 另存为标准巡检剧本并验证忽略了被禁用的 pending_updates
	genProjID, err := app.CreateAuditPlaybook([]int64{hostID})
	if err != nil {
		t.Fatalf("CreateAuditPlaybook failed: %v", err)
	}
	genProj, err := db.GetProject(genProjID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(genProj.Config, "===FK_AUDIT:pending_updates===") {
		t.Fatalf("expected disabled pending_updates to be skipped in CreateAuditPlaybook")
	}
	if _, err := config.LoadConfigFromYAML(genProj.Config); err != nil {
		t.Fatalf("generated audit playbook YAML load failed: %v", err)
	}

	// 创建自定义巡检剧本并执行产出报告（验证应用保存的白名单 6379 与自定义分段）
	customYAML := `gather_facts: false
plays:
  - name: 自定义巡检
    hosts: all
    gather_facts: false
    tasks:
      - name: 运行自定义检查
        type: shell
        changed_when: "false"
        args:
          command: "echo run_custom"
`
	customProjID, err := db.CreateProject(&store.Project{Name: "my-custom-audit", Config: customYAML})
	if err != nil {
		t.Fatal(err)
	}
	rep, err := app.RunSecurityAuditWithOptions(store.SecurityAuditScopeHosts, nil, []int64{hostID}, customProjID)
	if err != nil {
		t.Fatalf("RunSecurityAuditWithOptions failed: %v", err)
	}
	if rep.SourceType != securityaudit.SourceTypePlaybook || rep.PlaybookID != customProjID || rep.PlaybookName != "my-custom-audit" {
		t.Fatalf("unexpected playbook report metadata: %+v", rep)
	}
	// 6379 被白名单放行(pass)，ssh_config(pass)，自定义检查(medium -10) -> 90分
	if rep.MediumCount != 1 || rep.HighCount != 0 || rep.AverageScore != 90 {
		t.Fatalf("expected policy whitelist + custom medium finding (score 90), got %+v", rep)
	}

	// 3. 定时任务绑定自定义巡检剧本并触发 IM Webhook 告警
	var mu sync.Mutex
	var hookPayloads []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(body, &decoded)
		mu.Lock()
		hookPayloads = append(hookPayloads, decoded)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	chID, err := app.CreateNotificationChannel(NotificationChannelInput{
		Name: "Custom Audit Hook", Kind: "custom", Enabled: true, URL: srv.URL + "/hook",
	})
	if err != nil {
		t.Fatal(err)
	}
	targetRef, err := store.FormatSecurityAuditTargetRef(store.SecurityAuditTargetRef{
		Scope:      store.SecurityAuditScopeHosts,
		HostIDs:    []int64{hostID},
		PlaybookID: customProjID,
	})
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := app.CreateScheduledTask(ScheduledTaskInput{
		Name:          "Custom Playbook Audit Schedule",
		Enabled:       true,
		CronExpr:      "0 3 * * *",
		TargetType:    store.TargetTypeSecurityAudit,
		TargetRef:     targetRef,
		MisfirePolicy: store.MisfirePolicySkip,
		NotifyPolicy:  store.NotifyPolicyOnChangeOrFailure,
		NotifyDesktop: false,
		ChannelIDs:    []int64{chID},
	})
	if err != nil {
		t.Fatal(err)
	}

	views, err := app.ListScheduledTasks()
	if err != nil || len(views) != 1 || !strings.Contains(views[0].TargetName, "my-custom-audit") {
		t.Fatalf("expected TargetName to contain custom playbook name, got %+v err=%v", views, err)
	}

	svc := &projectAutomationService{
		app:                  app,
		ctx:                  t.Context(),
		store:                db,
		notifyClient:         srv.Client(),
		activeScheduledTasks: make(map[int64]bool),
		runSecurityAudit: func(runCtx context.Context, ids []int64, opts sdk.SecurityAuditOptions, onProgress func(securityaudit.Progress)) (*securityaudit.Report, error) {
			if opts.PlaybookID != customProjID {
				t.Fatalf("expected PlaybookID=%d in scheduled audit opts, got %+v", customProjID, opts)
			}
			return app.sdk.RunSecurityAudit(runCtx, ids, opts, onProgress)
		},
	}
	if _, err := svc.runScheduledTaskNow(taskID, time.Now()); err != nil {
		t.Fatalf("runScheduledTaskNow failed: %v", err)
	}
	svc.wg.Wait()

	mu.Lock()
	if len(hookPayloads) != 1 {
		t.Fatalf("expected 1 webhook notification for scheduled custom audit, got %d", len(hookPayloads))
	}
	mu.Unlock()

	// 4. 重置规则恢复默认
	reset, err := app.ResetSecurityAuditPolicy()
	if err != nil || reset.SSHBruteforceHigh != 200 || len(reset.AllowedPorts) != 0 {
		t.Fatalf("ResetSecurityAuditPolicy failed: %+v err=%v", reset, err)
	}
}
