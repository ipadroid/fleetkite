package extension

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExactProjectPins(t *testing.T) {
	dir := t.TempDir()
	read := func() ProjectLock {
		t.Helper()
		got, err := ReadLock(dir)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	old := map[string]Pin{"demo/old": {Version: "1.0.0", Digest: strings.Repeat("a", 64)}}
	next := map[string]Pin{"demo/new": {Version: "1.2.0", Digest: strings.Repeat("b", 64)}}
	empty := read()
	failure := errors.New("save failed")
	fail := func() error { return failure }
	ok := func() error { return nil }
	unexpected := func() error { t.Fatal("unexpected save"); return nil }
	if err := SaveWithExactProjectPins(dir, empty, old, fail); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, LockName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("initial save left a lock file")
	}
	if err := SaveWithExactProjectPins(dir, empty, old, ok); err != nil {
		t.Fatal(err)
	}
	if err := SaveWithExactProjectPins(dir, empty, next, unexpected); err == nil {
		t.Fatal("accepted stale lock")
	}
	base := read()
	if err := SaveWithExactProjectPins(dir, base, map[string]Pin{"demo/old": next["demo/new"]}, unexpected); err == nil {
		t.Fatal("accepted version switch")
	}
	if err := SaveWithExactProjectPins(dir, base, next, fail); !errors.Is(err, failure) || !maps.Equal(read().Plugins, old) {
		t.Fatalf("failed to restore old pins: %v", err)
	}
	if err := SaveWithExactProjectPins(dir, base, next, ok); err != nil || !maps.Equal(read().Plugins, next) {
		t.Fatalf("failed to replace unused pins: %v", err)
	}
	if err := SaveWithExactProjectPins(dir, read(), nil, ok); err != nil || len(read().Plugins) != 0 {
		t.Fatalf("failed to drop last pin: %v", err)
	}
}
