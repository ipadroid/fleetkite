package store

import (
	"testing"

	"github.com/ipadroid/fleetkite/pkg/util"
)

func TestHostForwardRulesSurviveNewManager(t *testing.T) {
	db, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	first, err := db.CreateHost(&Host{Name: "forward fixture", IP: "192.0.2.5", Port: 22})
	if err != nil {
		t.Fatal(err)
	}
	other, err := db.CreateHost(&Host{Name: "another fixture", IP: "192.0.2.6", Port: 22})
	if err != nil {
		t.Fatal(err)
	}
	current, err := db.HostSSHForwards(first)
	if err != nil {
		t.Fatal(err)
	}
	want := util.SSHForwardRule{Name: "database", Mode: "local", BindPort: 25432, TargetHost: "127.0.0.1", TargetPort: 5432, CloseWithSession: true}
	if err := current.Save(want); err != nil {
		t.Fatal(err)
	}
	current.Close()
	loaded, err := db.HostSSHForwards(first)
	if err != nil {
		t.Fatal(err)
	}
	defer loaded.Close()
	actual := loaded.Snapshot()
	if len(actual) != 1 || actual[0].Name != want.Name || actual[0].BindHost != "127.0.0.1" || actual[0].Status != "stopped" {
		t.Fatalf("saved rules: %+v", actual)
	}
	isolated, err := db.HostSSHForwards(other)
	if err != nil || len(isolated.Snapshot()) != 0 {
		t.Fatalf("rules escaped host scope: %v", err)
	}
	isolated.Close()
	if err := loaded.Action(actual[0].ID, "delete"); err != nil {
		t.Fatal(err)
	}
	again, err := db.HostSSHForwards(first)
	if err != nil || len(again.Snapshot()) != 0 {
		t.Fatalf("rule was not deleted: %v", err)
	}
	again.Close()
}
