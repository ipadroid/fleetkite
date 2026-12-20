package auditruntime

import (
	"context"
	"fmt"
	"time"

	"github.com/ipadroid/fleetkite/internal/auditplan"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/extension"
)

// Host exposes only fixed reads. The guest adapter is narrower still.
type Host interface {
	ReadHost
	SystemHealth(context.Context) (auditplan.HealthSample, error)
}

// BaselineHost is supplied by the SDK. It is never exposed to guests.
type BaselineHost interface {
	Baseline(context.Context, auditplan.BuiltinOptions) (auditplan.Verdict, string, bool)
}

type Target struct {
	ID             int64
	Name, IP, User string
	Port           int
}

// Result belongs to one plan slot. No guest-supplied identity or status
// is accepted, and no raw output leaves this package.
type Result struct {
	ID, Title, Status    string
	Builtin, Remediation string
	Verdict              auditplan.Verdict
}

type check struct {
	id, title string
	enabled   bool
	when      *auditplan.Condition
	builtin   auditplan.BuiltinOptions
	external  *externalCheck
}

// Prepared is an immutable snapshot for one run across multiple targets.
type Prepared struct {
	name   string
	checks []check
	redact func(string) string
}

// Name returns the display name after applying all checks’ redaction rules.
func (p *Prepared) Name() string { return p.name }

// Prepare validates the entire plan and snapshots grants and dependencies
// before the caller has to open any connections. Do not reuse across runs.
func Prepare(source string, store extension.Store, lock extension.ProjectLock) (*Prepared, error) {
	plan, err := auditplan.Parse(source)
	if err != nil {
		return nil, err
	}
	resolver := store.NewResolver(lock, true)
	secrets := logger.NewDiscardLogger()
	prepared := &Prepared{redact: secrets.Redact}
	for i, t := range plan.Tasks {
		c := check{id: t.Audit.ID, title: t.Name, enabled: t.Audit.Enabled, when: t.RunIf}
		if t.Type == "audit_check" {
			c.builtin = t.Builtin
		} else {
			c.external, err = prepareExternal(resolver, t, secrets)
		}
		if err != nil {
			return nil, fmt.Errorf("plays[0].tasks[%d]: %w", i, err)
		}
		prepared.checks = append(prepared.checks, c)
	}
	prepared.name = secrets.Redact(plan.Name)
	for i := range prepared.checks {
		c := &prepared.checks[i]
		c.title = secrets.Redact(c.title)
		if secrets.Redact(c.id) != c.id {
			return nil, fmt.Errorf("plays[0].tasks[%d]: audit id contains sensitive data", i)
		}
	}
	return prepared, nil
}

// Run opens the host lazily, only for an applicable check. The caller owns
// the connection and must close it after Run returns. An open error marks
// the host unreachable, while a check failure leaves subsequent checks runnable.
func (p *Prepared) Run(ctx context.Context, target Target, open func(context.Context) (Host, error)) ([]Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var host Host
	data := map[string]any{"id": target.ID, "name": target.Name, "ip": target.IP, "port": target.Port, "user": target.User}
	results := make([]Result, len(p.checks))
	for i, c := range p.checks {
		r := &results[i]
		r.ID, r.Title, r.Builtin = c.id, c.title, c.builtin.Check
		r.Status = "incomplete"
		r.Verdict = auditplan.Verdict{Version: 1, Severity: "info", Summary: "检查未完成"}
		if !c.enabled {
			r.Status, r.Verdict.Summary = "disabled", "方案已停用此项"
			continue
		}
		if ctx.Err() != nil {
			continue
		}
		if c.when != nil {
			run, err := c.when.Evaluate(ctx, data)
			if err != nil {
				r.Verdict.Summary = "执行条件求值失败"
				continue
			}
			if !run {
				r.Status, r.Verdict.Summary = "disabled", "执行条件不满足"
				continue
			}
		}
		if host == nil {
			var err error
			host, err = open(ctx)
			if err != nil {
				return nil, err
			}
			if host == nil {
				return nil, fmt.Errorf("audit host unavailable")
			}
		}
		if ctx.Err() != nil {
			continue
		}
		v, complete := c.run(ctx, host, p.redact, r)
		if !complete {
			r.Remediation = ""
		}
		if complete {
			r.Status, r.Verdict = "checked", v
		} else if c.builtin.Check != "" && v.Severity == "info" && v.Summary != "" {
			r.Verdict = v
		} else if v.Severity == "high" || v.Severity == "medium" || v.Severity == "low" {
			r.Verdict = v
		} else {
			r.Verdict.Summary = "未能获取完整数据或判定检查结果"
		}
	}
	return results, nil
}

func (c check) run(ctx context.Context, host Host, redact func(string) string, r *Result) (auditplan.Verdict, bool) {
	if c.external != nil {
		v, err := c.external.run(ctx, host, redact)
		return v, err == nil && ctx.Err() == nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if c.builtin.Check != "system_health" {
		h, ok := host.(BaselineHost)
		if !ok {
			return auditplan.Verdict{}, false
		}
		v, template, completed := h.Baseline(ctx, c.builtin)
		v.Summary, v.Evidence, v.Recommendation = redact(v.Summary), redact(v.Evidence), redact(v.Recommendation)
		r.Remediation = template
		return v, completed && ctx.Err() == nil
	}
	sample, err := host.SystemHealth(ctx)
	v, verdictErr := sample.Verdict(c.builtin.Health, redact)
	return v, err == nil && verdictErr == nil && sample.Complete() && ctx.Err() == nil
}
