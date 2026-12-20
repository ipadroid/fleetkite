package main

import "github.com/ipadroid/fleetkite/sdk"

func (a *App) FreezeAuditPreset(english bool, kind string) (sdk.AuditPlanRelease, error) {
	if a.sdk == nil {
		return sdk.AuditPlanRelease{}, errAuditSDK
	}
	return a.sdk.FreezeAuditPreset(english, kind)
}
