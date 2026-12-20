package sdk

import (
	"context"
	"io"
	"strings"

	"github.com/ipadroid/fleetkite/executor"
	"github.com/ipadroid/fleetkite/internal/auditplan"
	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/ipadroid/fleetkite/sdk/securityaudit"
)

type planHost struct {
	*executor.AuditHost
	client *util.SSHClient
}

func (h *planHost) Baseline(ctx context.Context, opts auditplan.BuiltinOptions) (auditplan.Verdict, string, bool) {
	script := securityaudit.PlanScript(opts.Check)
	if script == "" || ctx.Err() != nil {
		return auditplan.Verdict{}, "", false
	}
	session, err := h.client.NewSession()
	if err != nil {
		return auditplan.Verdict{}, "", false
	}
	defer session.Close()
	stop := context.AfterFunc(ctx, func() { session.Close() })
	defer stop()
	var output auditLimitedBuffer
	session.Stdout, session.Stderr = &output, io.Discard
	if ctx.Err() != nil {
		return auditplan.Verdict{}, "", false
	}
	const marker = "===FK_PLAN_END==="
	err = session.Run("sh -c " + util.ShellEscape("export LC_ALL=C\n"+script+"\nrc=$?\nprintf '\\n"+marker+"\\n'\nexit \"$rc\""))
	raw, ended := strings.CutSuffix(output.String(), "\n"+marker+"\n")
	f := securityaudit.PlanFinding(opts, raw)
	ok := err == nil && !output.truncated && ended && !strings.Contains(raw, marker) && ctx.Err() == nil && f.Status == securityaudit.CheckChecked
	return securityaudit.PlanVerdict(f), f.RemediationTemplate, ok
}
