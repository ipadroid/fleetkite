package sdk

import (
	"fmt"

	"github.com/ipadroid/fleetkite/sdk/securityaudit"
	"gopkg.in/yaml.v3"
)

const auditPlanHealthTaskID = "host_health"

type auditPlanTemplateDocument struct {
	Plays []auditPlanTemplatePlay `yaml:"plays"`
}

type auditPlanTemplatePlay struct {
	Name        string                  `yaml:"name"`
	Hosts       string                  `yaml:"hosts"`
	GatherFacts bool                    `yaml:"gather_facts"`
	Tasks       []auditPlanTemplateTask `yaml:"tasks"`
}

type auditPlanTemplateTask struct {
	Name  string                      `yaml:"name"`
	Type  string                      `yaml:"type"`
	Args  auditPlanTemplateHealthArgs `yaml:"args"`
	Audit auditPlanTemplateMetadata   `yaml:"audit"`
}

type auditPlanTemplateHealthArgs struct {
	Check             string `yaml:"check"`
	DiskMediumPercent int    `yaml:"disk_medium_percent"`
	DiskHighPercent   int    `yaml:"disk_high_percent"`
	MemMediumPercent  int    `yaml:"mem_medium_percent"`
	MemHighPercent    int    `yaml:"mem_high_percent"`
}

type auditPlanTemplateMetadata struct {
	ID      string `yaml:"id"`
	Enabled bool   `yaml:"enabled"`
}

// auditPlanTemplate builds a standalone, read-only audit plan snapshot from
// the workspace policy. Only the system_health thresholds and enabled state
// are copied; hosts and credentials are resolved at run time and other checks
// or commands are never generated into the template.
func auditPlanTemplate(policy securityaudit.AuditPolicy, english bool) (string, error) {
	norm, err := securityaudit.NormalizeAuditPolicy(policy)
	if err != nil {
		return "", fmt.Errorf("normalize audit policy: %w", err)
	}

	enabled := true
	for _, id := range norm.DisabledChecks {
		if id == securityaudit.FindingSystemHealth {
			enabled = false
			break
		}
	}

	title, taskName := "系统健康体检", "系统资源"
	if english {
		title, taskName = "System health audit", "System resources"
	}

	doc := auditPlanTemplateDocument{
		Plays: []auditPlanTemplatePlay{{
			Name:        title,
			Hosts:       "all",
			GatherFacts: false,
			Tasks: []auditPlanTemplateTask{{
				Name: taskName,
				Type: "audit_check",
				Args: auditPlanTemplateHealthArgs{
					Check:             "system_health",
					DiskMediumPercent: norm.DiskMediumPercent,
					DiskHighPercent:   norm.DiskHighPercent,
					MemMediumPercent:  norm.MemMediumPercent,
					MemHighPercent:    norm.MemHighPercent,
				},
				Audit: auditPlanTemplateMetadata{
					ID:      auditPlanHealthTaskID,
					Enabled: enabled,
				},
			}},
		}},
	}

	out, err := yaml.Marshal(doc)
	if err != nil {
		return "", fmt.Errorf("marshal audit plan template: %w", err)
	}
	return string(out), nil
}
