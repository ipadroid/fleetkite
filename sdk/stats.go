package sdk

import (
	"context"

	"github.com/ipadroid/fleetkite/sdk/store"
)

// StatsManager manages dashboard statistics
type StatsManager struct {
	store *store.Store
}

// NewStatsManager creates a new StatsManager
func NewStatsManager(s *store.Store) *StatsManager {
	return &StatsManager{store: s}
}

// GetDashboardStats retrieves dashboard statistics
func (m *StatsManager) GetDashboardStats(ctx context.Context) (*DashboardStats, error) {
	hosts, err := m.store.ListHosts()
	if err != nil {
		return nil, err
	}

	stats := &DashboardStats{
		TotalHosts: len(hosts),
		// OnlineHosts and FailedHosts would be determined by last execution status
		OnlineHosts: 0,
		FailedHosts: 0,
	}

	// Get execution stats
	execs, err := m.store.ListAllExecutions(100)
	if err != nil {
		return stats, nil
	}

	total := len(execs)
	successCount := 0
	for _, e := range execs {
		if e.Status == "success" {
			successCount++
		}
	}

	stats.TotalExecutions = total
	if total > 0 {
		stats.SuccessRate = float64(successCount) / float64(total) * 100
	}

	return stats, nil
}
