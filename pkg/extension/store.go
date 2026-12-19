package extension

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/semver"
)

type Store string

func DefaultStore() Store {
	if dir := os.Getenv("FLEETKITE_DATA_DIR"); dir != "" {
		return Store(dir)
	}
	if home, err := os.UserHomeDir(); err == nil {
		return Store(filepath.Join(home, ".fleetkite"))
	}
	return ""
}

func (s Store) directory() string { return filepath.Join(string(s), "plugins") }

func (s Store) cacheDirectory(digest string) string {
	return filepath.Join(s.directory(), "cache", digest)
}

func (s Store) Install(source Source) (VerifiedBundle, error) {
	bundle, err := Read(source)
	if err != nil {
		return bundle, err
	}
	if s == "" {
		return bundle, fmt.Errorf("FleetKite data directory is unavailable")
	}
	dest := s.cacheDirectory(bundle.Digest)
	parent := filepath.Dir(dest)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return bundle, err
	}
	err = withFileLock(filepath.Join(s.directory(), "packages"), func() error {
		if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
			_, err := s.bundle(bundle.Digest)
			return err
		}
		stage, err := os.MkdirTemp(parent, ".install-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(stage)
		for name, data := range bundle.files {
			member := filepath.Join(stage, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(member), 0700); err != nil {
				return err
			}
			if err := os.WriteFile(member, data, 0600); err != nil {
				return err
			}
		}
		return os.Rename(stage, dest)
	})
	return bundle, err
}

func (s Store) bundle(digest string) (VerifiedBundle, error) {
	if s == "" || !digestPattern.MatchString(digest) {
		return VerifiedBundle{}, fmt.Errorf("invalid cache digest or unavailable data directory")
	}
	dir := s.cacheDirectory(digest)
	info, err := os.Lstat(dir)
	if err != nil {
		return VerifiedBundle{}, err
	}
	if !info.IsDir() {
		return VerifiedBundle{}, fmt.Errorf("invalid plugin cache directory")
	}
	bundle, err := Read(Directory(dir))
	if err != nil {
		return bundle, err
	}
	if bundle.Digest != digest {
		return bundle, fmt.Errorf("installed plugin content does not match SHA-256 %s", digest)
	}
	return bundle, nil
}

// Installed returns verified manifests and packages without executing their entrypoints.
func (s Store) Installed() ([]VerifiedBundle, error) {
	if s == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(filepath.Join(s.directory(), "cache"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var bundles []VerifiedBundle
	for _, entry := range entries {
		if !digestPattern.MatchString(entry.Name()) {
			continue
		}
		bundle, err := s.bundle(entry.Name())
		if err != nil {
			return nil, fmt.Errorf("plugin cache %s: %w", entry.Name(), err)
		}
		bundles = append(bundles, bundle)
	}
	slices.SortFunc(bundles, func(a, b VerifiedBundle) int {
		if order := strings.Compare(a.Manifest.ID, b.Manifest.ID); order != 0 {
			return order
		}
		if order := CompareVersions(b.Manifest.Version, a.Manifest.Version); order != 0 {
			return order
		}
		return strings.Compare(a.Digest, b.Digest)
	})
	return bundles, nil
}

// CompareVersions compares the exact SemVer strings stored in manifests and pins.
func CompareVersions(a, b string) int {
	return semver.Compare("v"+a, "v"+b)
}

func (s Store) Select(id, version, digest string) (VerifiedBundle, error) {
	if !ValidID(id) {
		return VerifiedBundle{}, fmt.Errorf("invalid plugin ID %q", id)
	}
	var bundles []VerifiedBundle
	if digest != "" {
		bundle, err := s.bundle(digest)
		if err != nil {
			return bundle, err
		}
		bundles = []VerifiedBundle{bundle}
	} else {
		var err error
		bundles, err = s.Installed()
		if err != nil {
			return VerifiedBundle{}, err
		}
	}
	var matches []VerifiedBundle
	for _, b := range bundles {
		if b.Manifest.ID == id && (version == "" || version == b.Manifest.Version) {
			matches = append(matches, b)
		}
	}
	switch len(matches) {
	case 0:
		return VerifiedBundle{}, fmt.Errorf("plugin %s is not installed for the selected version or digest", id)
	case 1:
		return matches[0], nil
	default:
		var candidates []string
		for _, b := range matches {
			candidates = append(candidates, b.Manifest.Version+" ("+b.Digest+")")
		}
		return VerifiedBundle{}, fmt.Errorf("multiple packages for %s: %s; specify --version or --sha256", id, strings.Join(candidates, ", "))
	}
}

// Uninstall removes exactly one installed package and its local approval.
func (s Store) Uninstall(id, digest string) error {
	if s == "" || !ValidID(id) || !digestPattern.MatchString(digest) {
		return fmt.Errorf("invalid plugin identity")
	}
	return withFileLock(filepath.Join(s.directory(), "packages"), func() error {
		bundle, err := s.Select(id, "", digest)
		if err != nil {
			return err
		}
		dir := s.cacheDirectory(digest)
		stage, err := os.MkdirTemp(filepath.Dir(dir), ".uninstall-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(stage)
		if err := s.Revoke(bundle); err != nil {
			return err
		}
		return os.Rename(dir, filepath.Join(stage, "package"))
	})
}
