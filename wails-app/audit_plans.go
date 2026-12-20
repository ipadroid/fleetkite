package main

import (
	"errors"
	"github.com/ipadroid/fleetkite/sdk"
	"github.com/ipadroid/fleetkite/sdk/securityaudit"
)

var errAuditSDK = errors.New("SDK not initialized")

func (a *App) ListAuditPlans() ([]sdk.AuditPlanSummary, error) {
	if a.sdk == nil {
		return nil, errAuditSDK
	}
	return a.sdk.ListAuditPlans()
}
func (a *App) NewAuditPlanTemplate(english bool) (string, error) {
	if a.sdk == nil {
		return "", errAuditSDK
	}
	return a.sdk.NewAuditPlanTemplate(english)
}
func (a *App) GetAuditPlan(id int64) (*sdk.AuditPlanDocument, error) {
	if a.sdk == nil {
		return nil, errAuditSDK
	}
	return a.sdk.GetAuditPlan(id)
}
func (a *App) SaveAuditPlan(base sdk.AuditPlanDocument, source string, choices map[string]string) (*sdk.AuditPlanDocument, error) {
	if a.sdk == nil {
		return nil, errAuditSDK
	}
	return a.sdk.SaveAuditPlan(base, source, choices)
}
func (a *App) DeleteAuditPlan(base sdk.AuditPlanDocument) error {
	if a.sdk == nil {
		return errAuditSDK
	}
	return a.sdk.DeleteAuditPlan(base)
}
func (a *App) RunAuditPlanTrial(base sdk.AuditPlanDocument, hostID int64) (*securityaudit.Report, error) {
	if a.sdk == nil {
		return nil, errAuditSDK
	}
	report, err := a.sdk.RunAuditPlanTrial(a.runtimeContext(), base, hostID)
	if err == nil {
		a.emitEvent("security:updated", map[string]any{"report_id": report.ID})
	}
	return report, err
}

func (a *App) NewAuditBaseline(english bool, kind string) (string, error) {
	if a.sdk == nil {
		return "", errAuditSDK
	}
	return a.sdk.NewAuditBaseline(english, kind)
}

func (a *App) PublishAuditPlan(base sdk.AuditPlanDocument) (sdk.AuditPlanRelease, error) {
	if a.sdk == nil {
		return sdk.AuditPlanRelease{}, errAuditSDK
	}
	return a.sdk.PublishAuditPlan(base)
}
func (a *App) ListAuditPlanReleases() ([]sdk.AuditPlanRelease, error) {
	if a.sdk == nil {
		return nil, errAuditSDK
	}
	return a.sdk.ListAuditPlanReleases()
}
func (a *App) GetAuditPlanRelease(id int64) (sdk.AuditPlanDocument, error) {
	if a.sdk == nil {
		return sdk.AuditPlanDocument{}, errAuditSDK
	}
	return a.sdk.GetAuditPlanRelease(id)
}
func (a *App) PreviewAuditMigration(projectID int64, english bool) (sdk.AuditMigrationPreview, error) {
	if a.sdk == nil {
		return sdk.AuditMigrationPreview{}, errAuditSDK
	}
	return a.sdk.PreviewAuditMigration(projectID, english)
}
