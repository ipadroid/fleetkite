package sdk

import (
	"context"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/sdk/store"
)

func TestExecutionHistoryPagesAcrossProjectAndStatusFilters(t *testing.T) {
	db, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	add := func(projectID int64, status string, heartbeat int64) int64 {
		t.Helper()
		id, err := db.CreateExecution(&store.Execution{
			ProjectID: projectID, Status: status, StartedAt: now, HeartbeatNS: heartbeat,
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	var ids []int64
	for i := 0; i < 51; i++ {
		ids = append(ids, add(1, "failed", 0))
	}
	add(1, "success", 0)
	interrupted := add(1, "queued", now.Add(-time.Minute).UnixNano())
	add(2, "success", 0)
	add(0, "success", 0)

	manager := NewExecutionManager(db)
	page := func(projectID int64, status string, requested int) ExecutionHistoryPage {
		t.Helper()
		result, err := manager.PageExecutions(context.Background(), projectID, status, requested)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	first := page(1, "failed", 0)
	if len(first.Records) != 50 || first.Records[0].ID != ids[50] || first.Records[49].ID != ids[1] ||
		first.StatusCounts["failed"] != 51 || first.StatusCounts["success"] != 1 || first.PageSize != 50 {
		t.Fatalf("unexpected first page or totals: length=%d, counts=%v", len(first.Records), first.StatusCounts)
	}
	second := page(1, "failed", 99)
	if second.Page != 1 || len(second.Records) != 1 || second.Records[0].ID != ids[0] {
		t.Fatalf("page should clamp to the last matching record: %+v", second)
	}
	stale := page(1, "interrupted", 0)
	if stale.StatusCounts["queued"] != 0 || stale.StatusCounts["interrupted"] != 1 ||
		len(stale.Records) != 1 || stale.Records[0].ID != interrupted || stale.Records[0].Status != "interrupted" {
		t.Fatalf("expired queued execution should count as interrupted: %+v", stale)
	}
	if result := page(-1, "success", 0); len(result.Records) != 3 || result.StatusCounts["success"] != 3 {
		t.Fatalf("all projects should include ad hoc executions: %+v", result)
	}
	if result := page(0, "", 0); len(result.Records) != 1 || result.Records[0].ProjectID != 0 {
		t.Fatalf("ad hoc filter should only include ad hoc executions: %+v", result)
	}
	if result := page(2, "failed", 5); len(result.Records) != 0 || result.Page != 0 || result.StatusCounts["success"] != 1 {
		t.Fatalf("empty filtered pages should retain project counts: %+v", result)
	}
}
