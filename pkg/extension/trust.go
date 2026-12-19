package extension

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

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

// Distinguish a missing grant from a recorded but invalid approval.
func (t trustFile) approval(bundle VerifiedBundle) (Approval, bool, error) {
	approval, ok := t.Approvals[bundle.Manifest.ID][bundle.Digest]
	if !ok {
		return Approval{}, false, nil
	}
	return approval, true, validateApproval(bundle, approval)
}

// Approvals returns valid approvals for the supplied packages, indexed by digest.
func (s Store) Approvals(bundles []VerifiedBundle) (map[string]Approval, error) {
	trust, err := s.approvals()
	if err != nil {
		return nil, err
	}
	approved := make(map[string]Approval, len(bundles))
	for _, bundle := range bundles {
		if approval, ok, err := trust.approval(bundle); ok && err == nil {
			approved[bundle.Digest] = approval
		}
	}
	return approved, nil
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
		return s.updateTrust(func(trust trustFile) {
			id := bundle.Manifest.ID
			if trust.Approvals[id] == nil {
				trust.Approvals[id] = map[string]Approval{}
			}
			trust.Approvals[id][bundle.Digest] = approval
		})
	})
}

func (s Store) Revoke(bundle VerifiedBundle) error {
	return s.updateTrust(func(trust trustFile) {
		id := bundle.Manifest.ID
		delete(trust.Approvals[id], bundle.Digest)
		if len(trust.Approvals[id]) == 0 {
			delete(trust.Approvals, id)
		}
	})
}

// Callers that also need the package lock must take it first. Always reload
// under the trust lock so concurrent changes to other digests survive.
func (s Store) updateTrust(update func(trustFile)) error {
	if s == "" {
		return fmt.Errorf("FleetKite data directory is unavailable")
	}
	filename := filepath.Join(s.directory(), "trust.json")
	return withFileLock(filename, func() error {
		trust, err := s.approvals()
		if err != nil {
			return err
		}
		update(trust)
		return atomicJSON(filename, trust)
	})
}

func DecodeRoots(r io.Reader) ([]TextRoots, error) {
	var roots []TextRoots
	err := readJSON(r, &roots)
	return roots, err
}
