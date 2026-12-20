package store

import (
	"errors"
	"testing"
)

func TestProjectActivity(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	id, err := s.CreateProject(&Project{Name: "Project", Config: "initial"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateProject(&Project{Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	audit, err := s.CreateAuditPlan(&Project{Name: "Audit"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetProjectPinned(audit, true); !errors.Is(err, ErrProjectNotFound) {
		t.Fatal(err)
	}
	if err := s.SetProjectPinned(id, true); err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Exec(`INSERT INTO executions(project_id,status,created_at) VALUES
 (?, 'success','2026-01-01'), (?, 'failed','2026-01-01'), (?, 'running','2025-12-01')`, id, id, id)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Exec(`INSERT INTO scheduled_tasks(name,cron_expr,target_type,target_ref,enabled) VALUES
 ('A','* * * * *','playbook',?,1),('B','* * * * *','playbook',?,0),
 ('C','* * * * *','security_audit',?,1)`, id, id, id)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = New(dir)
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.ListProjectActivity()
	if err != nil || len(list) != 2 {
		t.Fatalf("%v %v", list, err)
	}
	expected := map[int64]ProjectActivity{id: {ProjectID: id, Pinned: true, LastStatus: "failed", ScheduleCount: 2}, other: {ProjectID: other}}
	for _, a := range list {
		if a != expected[a.ProjectID] {
			t.Errorf("activity: %+v", a)
		}
	}
	if err := s.SetProjectPinned(id, false); err != nil {
		t.Fatal(err)
	}
	list, err = s.ListProjectActivity()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list {
		if a.Pinned {
			t.Errorf("pin persisted: %+v", a)
		}
	}
}

func TestRenameProjectOnlyChangesName(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	id, err := s.CreateProject(&Project{Name: "Original", Config: "draft: [", InventoryID: 42})
	if err != nil {
		t.Fatal(err)
	}
	audit, err := s.CreateAuditPlan(&Project{Name: "Audit"})
	if err != nil {
		t.Fatal(err)
	}
	var before, after string
	if err := s.db.QueryRow("SELECT config FROM projects WHERE id=?", id).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err := s.RenameProject(id, "Original", "  New "); err != nil {
		t.Fatal(err)
	}
	if s.RenameProject(id, "Original", "Stale") == nil || s.RenameProject(id, "New", "  ") == nil || s.RenameProject(audit, "Audit", "Change") == nil || s.RenameProject(id, "New", "Audit") == nil {
		t.Fatal("invalid rename succeeded")
	}
	if err := s.db.QueryRow("SELECT config FROM projects WHERE id=? AND name='New' AND inventory_id=42", id).Scan(&after); err != nil || before != after {
		t.Fatal("project data changed", err)
	}
}
