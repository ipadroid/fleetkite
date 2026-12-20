// Package auditplan defines the restricted checks used by security audit plans.
package auditplan

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// HealthOptions affect evaluation only. They must never be interpolated into
// a command, nor are arbitrary extra plugin arguments allowed in the plan.
type HealthOptions struct {
	DiskMediumPercent int
	DiskHighPercent   int
	MemMediumPercent  int
	MemHighPercent    int
}

func ParseHealthOptions(args map[string]any) (HealthOptions, error) {
	if args["check"] != "system_health" {
		return HealthOptions{}, errors.New("audit_check requires check: system_health")
	}
	for key := range args {
		switch key {
		case "check", "disk_medium_percent", "disk_high_percent", "mem_medium_percent", "mem_high_percent":
		default:
			return HealthOptions{}, errors.New("unsupported system_health argument")
		}
	}
	var opts HealthOptions
	for _, field := range []struct {
		name     string
		dst      *int
		fallback int
	}{
		{"disk_medium_percent", &opts.DiskMediumPercent, 80},
		{"disk_high_percent", &opts.DiskHighPercent, 90},
		{"mem_medium_percent", &opts.MemMediumPercent, 85},
		{"mem_high_percent", &opts.MemHighPercent, 95},
	} {
		raw, exists := args[field.name]
		if !exists {
			*field.dst = field.fallback
			continue
		}
		n := healthPercent(raw)
		if n < 1 || n > 100 {
			return HealthOptions{}, fmt.Errorf("%s must be an integer between 1 and 100", field.name)
		}
		*field.dst = n
	}
	if opts.DiskMediumPercent >= opts.DiskHighPercent {
		return HealthOptions{}, errors.New("disk_medium_percent must be below disk_high_percent")
	}
	if opts.MemMediumPercent >= opts.MemHighPercent {
		return HealthOptions{}, errors.New("mem_medium_percent must be below mem_high_percent")
	}
	return opts, nil
}

// YAML integers and JSON numbers must represent an exact percentage.
// Zero is invalid even though the older workspace policy uses it for defaults.
func healthPercent(value any) int {
	switch n := value.(type) {
	case int:
		return n
	case float64:
		if n >= 1 && n <= 100 && float64(int(n)) == n {
			return int(n)
		}
	case json.Number:
		if v, err := n.Int64(); err == nil && v >= 1 && v <= 100 {
			return int(v)
		}
	}
	return 0
}

// Verdict builds only the fields permitted by the structured protocol.
// Completeness is host metadata, independent of this risk judgement.
func (s HealthSample) Verdict(opts HealthOptions, redact func(string) string) (Verdict, error) {
	parts := make([]string, 0, 3)
	if s.DiskOK {
		parts = append(parts, fmt.Sprintf("最高磁盘使用率 %d%%", s.DiskPercent))
	}
	if s.MemoryOK {
		parts = append(parts, fmt.Sprintf("内存使用率 %.1f%%", s.MemoryPercent))
	}
	if s.LoadOK {
		parts = append(parts, fmt.Sprintf("1 分钟负载 %.2f（%d 核）", s.Load, s.Processors))
	}

	severity := s.Severity(opts)
	var summary, recommendation string
	switch severity {
	case "high":
		summary = "磁盘或内存使用率已达高危阈值"
		recommendation = "检查磁盘增长和内存占用，评估扩容需求。"
	case "medium":
		summary = "系统资源占用或负载偏高"
		recommendation = "检查磁盘、内存与负载变化。"
	case "pass":
		summary = "系统资源指标均在阈值内"
	default:
		summary = "系统资源指标采集不完整"
		recommendation = "请确认主机允许读取磁盘、内存和负载数据。"
	}
	return ParseVerdict(map[string]any{
		"version": verdictProtocolVersion, "severity": severity, "summary": summary,
		"evidence": strings.Join(parts, "；"), "recommendation": recommendation,
	}, redact)
}
