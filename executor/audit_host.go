package executor

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/ipadroid/fleetkite/internal/auditplan"
	"github.com/ipadroid/fleetkite/internal/auditruntime"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

const (
	auditHealthOutputLimit = 2 << 20
	auditHealthNprocMarker = "---FK_AUDIT_HEALTH_NPROC---"
	auditHealthEndMarker   = "---FK_AUDIT_HEALTH_END---"
)

// The command is fixed. Plan arguments never flow into shell text, and a
// missing core count fails closed instead of defaulting to one core.
const auditHealthCommand = "export LC_ALL=C\n" +
	auditplan.HealthScript + "\n" +
	"printf '%s\\n' '" + auditHealthNprocMarker + "'\n" +
	"nproc 2>/dev/null || getconf _NPROCESSORS_ONLN 2>/dev/null || exit 1\n" +
	"printf '%s\\n' '" + auditHealthEndMarker + "'\n"

var (
	errAuditHostUnavailable   = errors.New("audit host is unavailable")
	errAuditHealthQueryFailed = errors.New("audit host system health query failed")
	errAuditHealthTooLarge    = errors.New("audit host system health output exceeds 2 MiB")
	errAuditHealthEndMarker   = errors.New("audit host system health output is missing its end marker")
	errAuditHealthCoreCount   = errors.New("audit host system health core count is missing or invalid")
)

// AuditHost is the read-only host passed to audit checks. It never embeds
// extensionHost, so write, command and plugin-log methods stay unreachable.
type AuditHost struct {
	read *extensionHost
}

var _ auditruntime.Host = (*AuditHost)(nil)

func NewAuditHost(conn plugin.ServerConnection) *AuditHost {
	// Elevation, approved roots, grants and command access remain zero-valued.
	return &AuditHost{read: &extensionHost{conn: conn}}
}

func (h *AuditHost) available() bool {
	return h != nil && h.read != nil && h.read.conn != nil
}

func (h *AuditHost) Facts(ctx context.Context) (extension.HostFacts, error) {
	if !h.available() {
		return extension.HostFacts{}, errAuditHostUnavailable
	}
	return h.read.Facts(ctx)
}

func (h *AuditHost) ServiceStatus(ctx context.Context, unit string) (extension.ServiceStatus, error) {
	if !h.available() {
		return extension.ServiceStatus{}, errAuditHostUnavailable
	}
	return h.read.ServiceStatus(ctx, unit)
}

// SystemHealth collects the fixed health sections and an independent strict
// core count. On failure it still returns the measurements that were confirmed
// so the caller can preserve a known risk while marking the check incomplete.
func (h *AuditHost) SystemHealth(ctx context.Context) (auditplan.HealthSample, error) {
	if !h.available() {
		return auditplan.HealthSample{}, errAuditHostUnavailable
	}
	if err := ctx.Err(); err != nil {
		return auditplan.HealthSample{}, err
	}
	session, err := h.read.conn.NewSession()
	if err != nil {
		if canceled := ctx.Err(); canceled != nil {
			return auditplan.HealthSample{}, canceled
		}
		return auditplan.HealthSample{}, errAuditHealthQueryFailed
	}
	defer session.Close()
	stop := context.AfterFunc(ctx, func() { session.Close() })
	defer stop()

	stdout := fileSessionOutput{limit: auditHealthOutputLimit}
	session.Stdout = &stdout
	// Never merge stderr into the metric text, and never echo either stream.
	session.Stderr = io.Discard
	if err := ctx.Err(); err != nil {
		return auditplan.HealthSample{}, err
	}
	runErr := session.Run(auditHealthCommand)
	sample, parseErr := parseAuditHealthOutput(stdout.data.String())
	if canceled := ctx.Err(); canceled != nil {
		return sample, canceled
	}
	if stdout.truncated {
		return sample, errAuditHealthTooLarge
	}
	if runErr != nil {
		return sample, errAuditHealthQueryFailed
	}
	if parseErr != nil {
		return sample, parseErr
	}
	return sample, nil
}

func parseAuditHealthOutput(raw string) (auditplan.HealthSample, error) {
	nprocLines := auditMarkerLines(raw, auditHealthNprocMarker)
	endLines := auditMarkerLines(raw, auditHealthEndMarker)

	cut := len(raw)
	for _, at := range append(append([]int(nil), nprocLines...), endLines...) {
		if at < cut {
			cut = at
		}
	}
	section := raw[:cut]
	partial := func(processors int) auditplan.HealthSample {
		return auditplan.MeasureHealth(section, processors)
	}

	if len(endLines) != 1 || !endsAtMarkerLine(raw, endLines[0], auditHealthEndMarker) {
		return partial(0), errAuditHealthEndMarker
	}
	if len(nprocLines) != 1 || nprocLines[0] >= endLines[0] {
		return partial(0), errAuditHealthCoreCount
	}
	afterMarker := nprocLines[0] + len(auditHealthNprocMarker)
	if afterMarker >= len(raw) || raw[afterMarker] != '\n' {
		return partial(0), errAuditHealthCoreCount
	}
	processors, ok := parseAuditCoreCount(raw[afterMarker+1 : endLines[0]])
	if !ok {
		return partial(0), errAuditHealthCoreCount
	}
	return partial(processors), nil
}

func auditMarkerLines(raw, marker string) []int {
	var offsets []int
	for pos := 0; pos <= len(raw); {
		end := strings.IndexByte(raw[pos:], '\n')
		lineEnd := len(raw)
		if end >= 0 {
			lineEnd = pos + end
		}
		if raw[pos:lineEnd] == marker {
			offsets = append(offsets, pos)
		}
		if end < 0 {
			break
		}
		pos = lineEnd + 1
	}
	return offsets
}

func endsAtMarkerLine(raw string, start int, marker string) bool {
	end := start + len(marker)
	if end > len(raw) || raw[start:end] != marker {
		return false
	}
	return end == len(raw) || (end+1 == len(raw) && raw[end] == '\n')
}

func parseAuditCoreCount(text string) (int, bool) {
	if !strings.HasSuffix(text, "\n") {
		return 0, false
	}
	digits := strings.TrimSuffix(text, "\n")
	if digits == "" || len(digits) > 10 || (len(digits) > 1 && digits[0] == '0') {
		return 0, false
	}
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return 0, false
		}
	}
	value, err := strconv.ParseUint(digits, 10, 31)
	if err != nil || value == 0 {
		return 0, false
	}
	return int(value), true
}
