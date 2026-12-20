// Package auditruntime runs restricted checks without exposing general task
// execution, mutable host methods or raw plugin output to the report.
package auditruntime

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/plugin"

	"github.com/ipadroid/fleetkite/internal/auditplan"
	"github.com/ipadroid/fleetkite/pkg/extension"
)

type ReadHost interface {
	Facts(context.Context) (extension.HostFacts, error)
	ServiceStatus(context.Context, string) (extension.ServiceStatus, error)
}

var errRead = errors.New("audit host query failed")

// Do not embed the underlying host. In particular it may also implement
// extension.ResourceHost, command execution, or a plugin log sink.
type auditHost struct {
	source ReadHost
	failed atomic.Bool
}

func (h *auditHost) Facts(ctx context.Context) (extension.HostFacts, error) {
	facts, err := h.source.Facts(ctx)
	if err != nil {
		h.failed.Store(true)
		return extension.HostFacts{}, errRead
	}
	return facts, nil
}

func (h *auditHost) ServiceStatus(ctx context.Context, unit string) (extension.ServiceStatus, error) {
	status, err := h.source.ServiceStatus(ctx, unit)
	if err != nil || status.LoadState == "" || (status.Exists && status.ActiveState == "") || (!status.Exists && status.LoadState != "not-found") {
		h.failed.Store(true)
		return extension.ServiceStatus{}, errRead
	}
	return status, nil
}

func (h *auditHost) EnsureText(context.Context, extension.TextRequest) (extension.TextOutcome, error) {
	h.failed.Store(true)
	return extension.TextOutcome{}, errors.New("writes are forbidden in audit plans")
}

type externalCheck struct {
	call                     extension.PreparedInvocation
	condition                *auditplan.Condition
	severity, recommendation string
}

func prepareExternal(resolver *extension.PluginResolver, task auditplan.Task, secrets *logger.Logger) (*externalCheck, error) {
	if task.PassIf == nil {
		return nil, errors.New("missing pass_when condition")
	}
	selected, err := resolver.Resolve(task.Type)
	if err != nil {
		return nil, errors.New("audit plugin must be installed, pinned and approved")
	}
	if err := auditplan.ValidatePermissions(selected.Bundle.Manifest.Permissions); err != nil {
		return nil, errors.New("plugin permissions exceed the audit allowlist")
	}
	call, err := selected.Prepare(extension.Invocation{Args: task.Args})
	if err != nil {
		return nil, errors.New("invalid audit plugin arguments")
	}
	secrets.AddSecrets(selected.Bundle.SensitiveArgs(task.Args)...)
	secrets.AddSecrets(plugin.SensitiveValues(task.Args)...)
	return &externalCheck{call: call, condition: task.PassIf, severity: task.Audit.Severity, recommendation: task.Audit.Recommendation}, nil
}

func (check *externalCheck) run(ctx context.Context, source ReadHost, redact func(string) string) (auditplan.Verdict, error) {
	if source == nil || redact == nil {
		return auditplan.Verdict{}, errors.New("audit check requires a host and redaction")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	host := &auditHost{source: source}
	out, err := check.call.Execute(ctx, host)
	if ctx.Err() != nil {
		return auditplan.Verdict{}, ctx.Err()
	}
	// A plugin can catch an exception and return synthetic data. Never let a
	// failed query count as proof that a service is absent (or running).
	if host.failed.Load() {
		return auditplan.Verdict{}, errRead
	}
	if err != nil {
		return auditplan.Verdict{}, errors.New("audit plugin execution failed")
	}
	if _, both := out.Data["audit"]; both {
		return auditplan.Verdict{}, errors.New("conflicting audit verdict sources")
	}
	pass, err := check.condition.Evaluate(ctx, out.Data)
	if err != nil {
		return auditplan.Verdict{}, err
	}
	fields := map[string]any{"version": 1, "severity": "pass", "summary": "检查条件满足"}
	if !pass {
		fields["severity"] = check.severity
		fields["summary"] = "检查条件未满足"
		fields["recommendation"] = check.recommendation
	}
	return auditplan.ParseVerdict(fields, redact)
}
