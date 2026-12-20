package store

import (
	"strings"
	"testing"
)

func TestUpdateProjectIfCurrentAcrossStores(t *testing.T) {
	dir := t.TempDir()
	first, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	id, err := first.CreateProject(&Project{Name: "fixture", Config: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	start := make(chan struct{})
	type outcome struct {
		ok  bool
		err error
	}
	results := make(chan outcome, 2)
	for i, s := range []*Store{first, second} {
		go func() {
			<-start
			ok, err := s.UpdateProjectIfCurrent(id, &Project{Name: "fixture", Config: []string{"v2", "v3"}[i]}, "v1")
			results <- outcome{ok, err}
		}()
	}
	close(start)
	left, right := <-results, <-results
	if left.err != nil || right.err != nil || left.ok == right.ok {
		t.Fatalf("expected a single writer: %+v %+v", left, right)
	}
	var raw string
	if err := first.db.QueryRow("SELECT config FROM projects WHERE id=?", id).Scan(&raw); err != nil || !strings.HasPrefix(raw, encryptedPrefix) {
		t.Fatal("configuration was not sealed", err)
	}
}
