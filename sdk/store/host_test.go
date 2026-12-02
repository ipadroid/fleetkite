package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
)

func TestValidHostAddress(t *testing.T) {
	for _, address := range []string{"192.0.2.16", "::1", "fe80::1%en0", "localhost", "rocky.orb.local", "NODE-1.example.test."} {
		if !validHostAddress(address) {
			t.Errorf("rejected address %q", address)
		}
	}
	for _, address := range []string{"", "192.168.1.300", "127.0.0.1:22", "ssh://rocky.orb.local", "ops@rocky.orb.local", "*.orb.local", "host..test", "-host.test", "fe80::1%en0\nline"} {
		if validHostAddress(address) {
			t.Errorf("accepted invalid address %q", address)
		}
	}
}

func TestHostMetadataMigrationPreservesExistingAssets(t *testing.T) {
	dir := t.TempDir()
	old, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = old.Close() })
	groupID, err := old.CreateGroup(&Group{Name: "office"})
	if err != nil {
		t.Fatal(err)
	}
	id, err := old.CreateHost(&Host{IP: "192.0.2.10", Port: 2222, User: "deploy",
		Password: "fixture-password", GroupIDs: []int64{groupID}})
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{"ALTER TABLE hosts DROP COLUMN name", "ALTER TABLE hosts DROP COLUMN notes"} {
		if _, err := old.DB().Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	upgraded, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	host, err := upgraded.GetHost(id)
	if err != nil {
		t.Fatal(err)
	}
	if host.ID != id || host.Name != "" || host.Notes != "" || host.IP != "192.0.2.10" || host.Port != 2222 ||
		host.User != "deploy" || host.Password != "fixture-password" || !slices.Equal(host.Groups(), []int64{groupID}) {
		t.Fatal("migration changed the existing host record")
	}
}

func TestRemoveHostFromGroupPreservesOtherMembershipsAndHostSettings(t *testing.T) {
	for _, test := range []struct {
		name   string
		legacy bool
		stale  bool
	}{
		{name: "association rows"},
		{name: "double-encoded legacy variables", legacy: true},
		{name: "stale legacy group suppressed by current membership", stale: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, err := New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()

			removeID, err := s.CreateGroup(&Group{Name: "remove"})
			if err != nil {
				t.Fatal(err)
			}
			keepID, err := s.CreateGroup(&Group{Name: "keep"})
			if err != nil {
				t.Fatal(err)
			}

			values := map[string]any{"groups": []int64{removeID, keepID}, "port_override": json.Number("9007199254740993")}
			raw, err := json.Marshal(values)
			if err != nil {
				t.Fatal(err)
			}
			if test.legacy {
				raw, err = json.Marshal(string(raw))
				if err != nil {
					t.Fatal(err)
				}
			}
			memberships := []int64{removeID, keepID}
			if test.stale {
				memberships = []int64{removeID}
			}
			host := &Host{IP: "192.0.2.7", Port: 2222, User: "operator", Password: "fixture-password",
				KeyPath: "test-key", Vars: string(raw), GroupIDs: memberships}
			id, err := s.CreateHost(host)
			if err != nil {
				t.Fatal(err)
			}
			if test.legacy {
				if _, err := s.DB().Exec("DELETE FROM host_groups WHERE host_id=?", id); err != nil {
					t.Fatal(err)
				}
			}

			for range 2 {
				if err := s.RemoveHostFromGroup(id, removeID); err != nil {
					t.Fatal(err)
				}
			}
			saved, err := s.GetHost(id)
			if err != nil {
				t.Fatal(err)
			}
			want := []int64{keepID}
			if test.stale {
				want = nil
			}
			if !slices.Equal(saved.Groups(), want) {
				t.Fatalf("remaining groups %v, want %v", saved.Groups(), want)
			}
			if saved.IP != host.IP || saved.Port != host.Port || saved.User != host.User ||
				saved.Password != host.Password || saved.KeyPath != host.KeyPath {
				t.Fatal("removing a membership modified host settings")
			}
			if value := string(hostVariableMap(saved.Vars)["port_override"]); value != "9007199254740993" {
				t.Fatalf("unrelated variable was modified: %s", value)
			}
			if err := s.RemoveHostFromGroup(id, keepID); err != nil {
				t.Fatal(err)
			}
			saved, err = s.GetHost(id)
			if err != nil || len(saved.Groups()) != 0 {
				t.Fatalf("last membership came back: %v, %v", saved, err)
			}
			if err := s.RemoveHostFromGroup(id+1, removeID); !errors.Is(err, ErrHostNotFound) {
				t.Fatalf("missing host: %v", err)
			}
		})
	}
}

func TestHostProfileFollowsAssetEndpoint(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	id, err := s.CreateHost(&Host{IP: "192.0.2.7", Port: 22, User: "tester"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateHost(&Host{IP: "192.0.2.7", Port: 22, User: "tester"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveHostProfile(ctx, id, 0, 20, "Linux fixture", "fixture-mac"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveHostProfile(ctx, id, 0, 10, "Late write", "old"); err == nil {
		t.Fatal("older collection overwrote the current profile")
	}
	h, err := s.GetHost(id)
	if err != nil {
		t.Fatal(err)
	}
	h.Notes = "edited during life of the snapshot"
	if err := s.UpdateHost(id, h); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ReadHostProfile(ctx, id); err != nil || got != "fixture-mac" {
		t.Fatalf("editing notes removed the saved profile: %q %v", got, err)
	}
	if got, err := s.ReadHostProfile(ctx, other); err != nil || got != "" {
		t.Fatalf("duplicate IP shared another asset's profile: %q %v", got, err)
	}
	h.Port = 2222
	if err := s.UpdateHost(id, h); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ReadHostProfile(ctx, id); err != nil || got != "" {
		t.Fatalf("profile for the previous endpoint was retained: %q %v", got, err)
	}
	if err := s.SaveHostProfile(ctx, id, h.ProfileRevision, 30, "Old endpoint", "old"); err == nil {
		t.Fatal("in-flight collection saved a profile after the endpoint changed")
	}
}
