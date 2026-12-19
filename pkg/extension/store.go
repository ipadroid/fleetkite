package extension

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/flock"
	"golang.org/x/mod/semver"
)

const LockName = "plugins.lock.json"
const maxMetadata = 1 << 20

type Pin struct {
	Version string `json:"version"`
	Digest  string `json:"sha256"`
}

type ProjectLock struct {
	Version int            `json:"version"`
	Plugins map[string]Pin `json:"plugins"`
}

type Target struct {
	Address string `json:"address"`
	Port    int    `json:"port"`
	User    string `json:"user"`
}

type TextRoots struct {
	Target Target            `json:"target"`
	Roots  map[string]string `json:"roots"`
	Become *BecomeIdentity   `json:"become,omitempty"`
}

type Approval struct {
	ResourceScopes
	Grants          []string                `json:"grants"`
	ApprovedAt      time.Time               `json:"approvedAt"`
	TextRoots       []TextRoots             `json:"textRoots,omitempty"`
	HTTPEndpoints   map[string]HTTPEndpoint `json:"httpEndpoints,omitempty"`
	CommandProfiles []string                `json:"commandProfiles,omitempty"`
}

type trustFile struct {
	Version   int                            `json:"version"`
	Approvals map[string]map[string]Approval `json:"approvals"`
}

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

func ReadLock(dir string) (ProjectLock, error) {
	filename := filepath.Join(dir, LockName)
	info, err := os.Lstat(filename)
	if errors.Is(err, os.ErrNotExist) {
		return ProjectLock{Version: 1, Plugins: map[string]Pin{}}, nil
	}
	if err != nil {
		return ProjectLock{}, err
	}
	if !info.Mode().IsRegular() {
		return ProjectLock{}, fmt.Errorf("%s must be a regular file", LockName)
	}
	file, err := os.Open(filename)
	if err != nil {
		return ProjectLock{}, err
	}
	defer file.Close()
	return DecodeLock(file)
}

func DecodeLock(r io.Reader) (ProjectLock, error) {
	var result ProjectLock
	if err := readJSON(r, &result); err != nil {
		return result, fmt.Errorf("%s: %w", LockName, err)
	}
	if result.Version != 1 || result.Plugins == nil {
		return result, fmt.Errorf("%s: require version 1 and a plugins object", LockName)
	}
	return result, validateProjectPins(result.Plugins)
}

func validateProjectPins(pins map[string]Pin) error {
	for id, pin := range pins {
		if !ValidID(id) || !validVersion(pin.Version) || !digestPattern.MatchString(pin.Digest) {
			return fmt.Errorf("%s: invalid pin for %q", LockName, id)
		}
	}
	return nil
}

func PinProject(dir string, bundle VerifiedBundle) error {
	return updateProjectLock(dir, func(pins map[string]Pin) error {
		pins[bundle.Manifest.ID] = Pin{Version: bundle.Manifest.Version, Digest: bundle.Digest}
		return nil
	})
}

// SetProjectPin changes one dependency after comparing the version shown to the user.
func SetProjectPin(dir, id, previous string, next *Pin) error {
	return updateProjectLock(dir, func(pins map[string]Pin) error {
		if pins[id].Digest != previous {
			return fmt.Errorf("project plugin selection changed; refresh the project")
		}
		if next == nil {
			delete(pins, id)
			return nil
		}
		pins[id] = *next
		return nil
	})
}

// SaveWithProjectPins adds first-use dependencies while holding the project lock.
func SaveWithProjectPins(dir string, pins map[string]Pin, save func() error) error {
	if err := validateProjectPins(pins); err != nil {
		return err
	}
	filename := filepath.Join(dir, LockName)
	return withFileLock(filename, func() error {
		lock, err := ReadLock(dir)
		if err != nil {
			return err
		}
		for id, pin := range pins {
			if current, exists := lock.Plugins[id]; exists && current != pin {
				return fmt.Errorf("project plugin %s uses version %s (%s); reload the project before saving", id, current.Version, current.Digest)
			}
		}
		var added []string
		for id, pin := range pins {
			if _, exists := lock.Plugins[id]; !exists {
				lock.Plugins[id] = pin
				added = append(added, id)
			}
		}
		if len(added) == 0 {
			return save()
		}
		if err := atomicJSON(filename, lock); err != nil {
			return err
		}
		if err := save(); err != nil {
			for _, id := range added {
				delete(lock.Plugins, id)
			}
			return errors.Join(err, atomicJSON(filename, lock))
		}
		return nil
	})
}

func updateProjectLock(dir string, update func(map[string]Pin) error) error {
	filename := filepath.Join(dir, LockName)
	return withFileLock(filename, func() error {
		current, err := ReadLock(dir)
		if err != nil {
			return err
		}
		if err := update(current.Plugins); err != nil {
			return err
		}
		if err := validateProjectPins(current.Plugins); err != nil {
			return err
		}
		return atomicJSON(filename, current)
	})
}

// Approvals returns valid approvals for the supplied packages, indexed by digest.
func (s Store) Approvals(bundles []VerifiedBundle) (map[string]Approval, error) {
	trust, err := s.approvals()
	if err != nil {
		return nil, err
	}
	approved := make(map[string]Approval, len(bundles))
	for _, bundle := range bundles {
		if approval, ok := trust.Approvals[bundle.Manifest.ID][bundle.Digest]; ok && validateApproval(bundle, approval) == nil {
			approved[bundle.Digest] = approval
		}
	}
	return approved, nil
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

func (s Store) approvals() (trustFile, error) {
	var trust trustFile
	if s == "" {
		return trust, fmt.Errorf("FleetKite data directory is unavailable")
	}
	filename := filepath.Join(s.directory(), "trust.json")
	info, err := os.Lstat(filename)
	if errors.Is(err, os.ErrNotExist) {
		return trustFile{Version: 1, Approvals: map[string]map[string]Approval{}}, nil
	}
	if err != nil {
		return trust, err
	}
	if !info.Mode().IsRegular() {
		return trust, fmt.Errorf("plugin trust file must be a regular file")
	}
	f, err := os.Open(filename)
	if err != nil {
		return trust, err
	}
	defer f.Close()
	if err := readJSON(f, &trust); err != nil {
		return trust, err
	}
	if trust.Version != 1 || trust.Approvals == nil {
		return trust, fmt.Errorf("invalid plugin trust file")
	}
	return trust, nil
}

func validateApproval(bundle VerifiedBundle, a Approval) error {
	grants := make(map[string]bool)
	for _, permission := range a.Grants {
		if grants[permission] || !slices.Contains(bundle.Manifest.Permissions, permission) {
			return fmt.Errorf("invalid or duplicate grant %q", permission)
		}
		grants[permission] = true
	}
	for _, permission := range bundle.Manifest.Permissions {
		if !grants[permission] {
			return fmt.Errorf("plugin %s lacks approved permission %s", bundle.Manifest.ID, permission)
		}
	}
	files := grants[TextEnsure] || grants[FSRead] || grants[FSManage] || grants[ArchiveExtract]
	if len(a.TextRoots) == 0 && files {
		return fmt.Errorf("file capabilities require at least one remote root")
	}
	if len(a.TextRoots) > 0 && !files {
		return fmt.Errorf("remote roots require a file permission")
	}
	if err := validateCapabilityScopes(grants, ApprovalScopes{ResourceScopes: a.ResourceScopes, TextRoots: a.TextRoots, HTTPEndpoints: a.HTTPEndpoints, CommandProfiles: a.CommandProfiles}); err != nil {
		return err
	}
	type scopedTarget struct {
		target Target
		become BecomeIdentity
	}
	targets := make(map[scopedTarget]bool)
	for _, roots := range a.TextRoots {
		target := roots.Target
		scope := scopedTarget{target: target}
		if roots.Become != nil {
			scope.become = *roots.Become
		}
		if target.Address == "" || target.Port < 1 || target.Port > 65535 || target.User == "" ||
			targets[scope] || len(roots.Roots) == 0 {
			return fmt.Errorf("invalid or duplicate remote root target %+v", target)
		}
		targets[scope] = true
		for name, root := range roots.Roots {
			if name == "" || !path.IsAbs(root) || root == "/" || root != path.Clean(root) || strings.ContainsAny(root, "\x00\n\r") {
				return fmt.Errorf("invalid remote root %q", name)
			}
		}
	}
	return nil
}

func (s Store) SuggestedRoots(bundle VerifiedBundle) ([]TextRoots, error) {
	scopes, err := s.SuggestedScopes(bundle)
	return scopes.TextRoots, err
}

func (s Store) SuggestedScopes(bundle VerifiedBundle) (ApprovalScopes, error) {
	trust, err := s.approvals()
	if err != nil {
		return ApprovalScopes{}, err
	}
	if exact, ok := trust.Approvals[bundle.Manifest.ID][bundle.Digest]; ok {
		return ApprovalScopes{ResourceScopes: exact.ResourceScopes, TextRoots: exact.TextRoots, HTTPEndpoints: exact.HTTPEndpoints, CommandProfiles: exact.CommandProfiles}, nil
	}
	if !slices.Contains(bundle.Manifest.Permissions, TextEnsure) {
		return ApprovalScopes{}, nil
	}
	var latest Approval
	for _, approval := range trust.Approvals[bundle.Manifest.ID] {
		if approval.ApprovedAt.After(latest.ApprovedAt) {
			latest = approval
		}
	}
	// A new digest can keep v1 roots. Elevated scopes require an explicit
	// new input and must never be inherited by a plugin that removed the grant.
	roots := slices.DeleteFunc(slices.Clone(latest.TextRoots), func(scope TextRoots) bool { return scope.Become != nil })
	return ApprovalScopes{TextRoots: roots}, nil
}

func (s Store) Approve(bundle VerifiedBundle, roots []TextRoots) error {
	return s.ApproveWithScopes(bundle, ApprovalScopes{TextRoots: roots})
}

func (s Store) ApproveWithScopes(bundle VerifiedBundle, scopes ApprovalScopes) error {
	approval := Approval{Grants: bundle.Manifest.Permissions, ApprovedAt: time.Now().UTC(),
		ResourceScopes: scopes.ResourceScopes, TextRoots: scopes.TextRoots, HTTPEndpoints: scopes.HTTPEndpoints, CommandProfiles: scopes.CommandProfiles}
	if err := validateApproval(bundle, approval); err != nil {
		return err
	}
	if s == "" {
		return fmt.Errorf("FleetKite data directory is unavailable")
	}
	if err := os.MkdirAll(s.directory(), 0700); err != nil {
		return err
	}
	return withFileLock(filepath.Join(s.directory(), "packages"), func() error {
		if _, err := s.Select(bundle.Manifest.ID, bundle.Manifest.Version, bundle.Digest); err != nil {
			return err
		}
		filename := filepath.Join(s.directory(), "trust.json")
		return withFileLock(filename, func() error {
			trust, err := s.approvals()
			if err != nil {
				return err
			}
			if trust.Approvals[bundle.Manifest.ID] == nil {
				trust.Approvals[bundle.Manifest.ID] = map[string]Approval{}
			}
			trust.Approvals[bundle.Manifest.ID][bundle.Digest] = approval
			return atomicJSON(filename, trust)
		})
	})
}

func (s Store) Revoke(bundle VerifiedBundle) error {
	if s == "" {
		return fmt.Errorf("FleetKite data directory is unavailable")
	}
	filename := filepath.Join(s.directory(), "trust.json")
	return withFileLock(filename, func() error {
		trust, err := s.approvals()
		if err != nil {
			return err
		}
		delete(trust.Approvals[bundle.Manifest.ID], bundle.Digest)
		if len(trust.Approvals[bundle.Manifest.ID]) == 0 {
			delete(trust.Approvals, bundle.Manifest.ID)
		}
		return atomicJSON(filename, trust)
	})
}

type Selected struct {
	Bundle   VerifiedBundle
	Approval Approval
}

// PluginResolver captures the pins and approval state for one validation or run.
type PluginResolver struct {
	store     Store
	lock      ProjectLock
	execution bool
	trust     trustFile
	trustErr  error
	mu        sync.Mutex
	selected  map[string]Selected
}

func (s Store) NewResolver(lock ProjectLock, execution bool) *PluginResolver {
	lock.Plugins = maps.Clone(lock.Plugins)
	r := &PluginResolver{store: s, lock: lock, execution: execution, selected: make(map[string]Selected)}
	if execution && len(lock.Plugins) > 0 {
		r.trust, r.trustErr = s.approvals()
	}
	return r
}

// Resolve verifies only the requested package. The first verified copy is reused
// by later tasks, including tasks loaded at execution time.
func (r *PluginResolver) Resolve(id string) (Selected, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if cached, ok := r.selected[id]; ok {
		return cached, nil
	}
	pin, ok := r.lock.Plugins[id]
	if !ok {
		return Selected{}, fmt.Errorf("plugin %s has no pin in %s", id, LockName)
	}
	bundle, err := r.store.Select(id, pin.Version, pin.Digest)
	if err != nil {
		return Selected{}, fmt.Errorf("locked plugin %s@%s (%s): %w", id, pin.Version, pin.Digest, err)
	}
	item := Selected{Bundle: bundle}
	if r.execution {
		if r.trustErr != nil {
			return Selected{}, fmt.Errorf("read plugin trust: %w", r.trustErr)
		}
		approval, ok := r.trust.Approvals[id][pin.Digest]
		if !ok {
			return Selected{}, fmt.Errorf("plugin %s@%s SHA-256 %s is not approved; review the pinned version in Plugin Manager or use fleetkite plugins trust", id, pin.Version, pin.Digest)
		}
		if err := validateApproval(bundle, approval); err != nil {
			return Selected{}, fmt.Errorf("plugin %s@%s has invalid approval: %w", id, pin.Version, err)
		}
		item.Approval = approval
	}
	r.selected[id] = item
	return item, nil
}

func (s Store) Resolve(lock ProjectLock, execution bool) (map[string]Selected, error) {
	selected := make(map[string]Selected, len(lock.Plugins))
	resolver := s.NewResolver(lock, execution)
	ids := make([]string, 0, len(lock.Plugins))
	for id := range lock.Plugins {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		plugin, err := resolver.Resolve(id)
		if err != nil {
			return nil, err
		}
		selected[id] = plugin
	}
	return selected, nil
}

func withFileLock(filename string, update func() error) error {
	lock := flock.New(filename+".lck", flock.SetPermissions(0600))
	if err := lock.Lock(); err != nil {
		return err
	}
	defer lock.Unlock()
	return update()
}

func atomicJSON(filename string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if len(data)+1 > maxMetadata {
		return fmt.Errorf("plugin metadata exceeds size limit")
	}
	temp, err := os.CreateTemp(filepath.Dir(filename), ".fleetkite-plugin-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(append(data, '\n'))
	if err == nil {
		err = temp.Sync()
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(temp.Name(), filename)
}

func readJSON(r io.Reader, target any) error {
	return readJSONWithLimit(r, target, maxMetadata)
}

func readJSONWithLimit(r io.Reader, target any, limit int) error {
	data, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil {
		return err
	}
	if len(data) > limit {
		return fmt.Errorf("plugin metadata exceeds size limit")
	}
	if err := checkJSONKeys(json.NewDecoder(bytes.NewReader(data)), 0); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return fmt.Errorf("unexpected JSON after plugin metadata")
	}
	return nil
}

func checkJSONKeys(decoder *json.Decoder, depth int) error {
	if depth > 32 {
		return fmt.Errorf("plugin metadata exceeds maximum nesting")
	}
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	switch token {
	case json.Delim('{'):
		seen := make(map[string]bool)
		for decoder.More() {
			token, err := decoder.Token()
			if err != nil {
				return err
			}
			key := token.(string)
			if seen[key] {
				return fmt.Errorf("duplicate JSON field %q", key)
			}
			seen[key] = true
			if err := checkJSONKeys(decoder, depth+1); err != nil {
				return err
			}
		}
		_, err = decoder.Token()
	case json.Delim('['):
		for decoder.More() {
			if err := checkJSONKeys(decoder, depth+1); err != nil {
				return err
			}
		}
		_, err = decoder.Token()
	}
	return err
}

func DecodeRoots(r io.Reader) ([]TextRoots, error) {
	var roots []TextRoots
	err := readJSON(r, &roots)
	return roots, err
}
