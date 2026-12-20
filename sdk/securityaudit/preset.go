package securityaudit

// Presets have stable comparison identities outside the positive project ID
// space. Only release IDs (always positive) can be used as execution targets.
func PresetPlanID(kind string) int64 {
	switch kind {
	case "quick":
		return -1
	case "standard":
		return -2
	case "production":
		return -3
	}
	return 0
}

func IsPresetPlan(id int64) bool {
	return id == PresetPlanID("quick") || id == PresetPlanID("standard") || id == PresetPlanID("production")
}
