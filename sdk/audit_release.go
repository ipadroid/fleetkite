package sdk

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/ipadroid/fleetkite/internal/auditruntime"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/sdk/securityaudit"
	"github.com/ipadroid/fleetkite/sdk/store"
)

// Only metadata crosses the desktop bridge. A copy of the source can be
// requested explicitly for editing, never for executing a client-supplied snapshot.
type AuditPlanRelease struct {
	ID     int64  `json:"id"`
	PlanID int64  `json:"plan_id"`
	Name   string `json:"name"`
	Digest string `json:"digest"`
}

type auditSnapshot struct {
	Protocol int                      `json:"protocol"`
	Scoring  string                   `json:"scoring"`
	PlanID   int64                    `json:"plan_id"`
	Name     string                   `json:"name"`
	Source   string                   `json:"source"`
	Pins     map[string]extension.Pin `json:"pins"`
}

var errReleaseUnavailable = errors.New("体检版本不可用或校验失败，请重新核对已发布版本")
var errReleaseDependency = errors.New("体检版本预检失败，请核对插件版本、权限和授权")

func releaseMetadata(r store.AuditPlanRelease) AuditPlanRelease {
	return AuditPlanRelease{ID: r.ID, PlanID: r.PlanID, Name: r.Name, Digest: r.Digest}
}

func (a *FleetKite) PublishAuditPlan(base AuditPlanDocument) (AuditPlanRelease, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if base.ID <= 0 {
		return AuditPlanRelease{}, ErrProjectEditConflict
	}
	lock, err := a.auditBaseline(base)
	if err != nil {
		return AuditPlanRelease{}, err
	}
	prepared, pins, err := prepareAuditPlan(base.Source, extension.Store(a.store.DataDir()), lock, nil)
	if err != nil {
		return AuditPlanRelease{}, errReleaseDependency
	}
	if !maps.Equal(pins, lock.Plugins) {
		return AuditPlanRelease{}, ErrProjectEditConflict
	}
	snapshot := auditSnapshot{Protocol: 1, Scoring: securityaudit.BaselineScoreVersion, PlanID: base.ID, Name: strings.TrimSpace(prepared.Name()), Source: base.Source, Pins: pins}
	return a.storeAuditSnapshot(snapshot)
}

// FreezeAuditPreset regenerates the trusted template server-side. A preset never
// creates a personal draft or inherits plugins from a similarly named project.
func (a *FleetKite) FreezeAuditPreset(english bool, kind string) (AuditPlanRelease, error) {
	id := securityaudit.PresetPlanID(kind)
	if id == 0 {
		return AuditPlanRelease{}, errReleaseUnavailable
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	source, err := a.NewAuditBaseline(english, kind)
	if err != nil {
		return AuditPlanRelease{}, err
	}
	prepared, pins, err := prepareAuditPlan(source, extension.Store(a.store.DataDir()), extension.ProjectLock{}, nil)
	if err != nil || len(pins) != 0 {
		return AuditPlanRelease{}, errReleaseDependency
	}
	return a.storeAuditSnapshot(auditSnapshot{Protocol: 1, Scoring: securityaudit.BaselineScoreVersion, PlanID: id, Name: prepared.Name(), Source: source, Pins: pins})
}

func (a *FleetKite) storeAuditSnapshot(snapshot auditSnapshot) (AuditPlanRelease, error) {
	payload, err := json.Marshal(snapshot)
	if err != nil {
		return AuditPlanRelease{}, errReleaseUnavailable
	}
	r := store.AuditPlanRelease{PlanID: snapshot.PlanID, Name: snapshot.Name, Digest: fmt.Sprintf("%x", sha256.Sum256(payload)), Payload: string(payload)}
	r.ID, err = a.store.CreateAuditPlanRelease(&r)
	if err != nil {
		return AuditPlanRelease{}, err
	}
	return releaseMetadata(r), nil
}

func (a *FleetKite) ListAuditPlanReleases() ([]AuditPlanRelease, error) {
	rows, err := a.store.ListAuditPlanReleases()
	if err != nil {
		return nil, err
	}
	out := make([]AuditPlanRelease, len(rows))
	for i, r := range rows {
		out[i] = releaseMetadata(r)
	}
	return out, nil
}

func (a *FleetKite) readAuditSnapshot(id int64) (auditSnapshot, string, error) {
	var s auditSnapshot
	r, err := a.store.GetAuditPlanRelease(id)
	if err != nil || r == nil || id <= 0 || r.ID != id || json.Unmarshal([]byte(r.Payload), &s) != nil || s.Protocol != 1 || s.PlanID != r.PlanID || s.Name != r.Name || s.Pins == nil {
		return auditSnapshot{}, "", errReleaseUnavailable
	}
	return s, r.Digest, nil
}

func (a *FleetKite) GetAuditPlanRelease(id int64) (AuditPlanDocument, error) {
	s, _, err := a.readAuditSnapshot(id)
	if err != nil {
		return AuditPlanDocument{}, err
	}
	// ID zero ensures a restored version can only be used as a new draft.
	return AuditPlanDocument{Name: s.Name, Source: s.Source, Pins: auditDigests(s.Pins)}, nil
}

type preparedRelease struct {
	auditSnapshot
	digest string
	plan   *auditruntime.Prepared
}

func (a *FleetKite) prepareRelease(id int64) (*preparedRelease, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	s, digest, err := a.readAuditSnapshot(id)
	if err != nil || s.Scoring != securityaudit.BaselineScoreVersion {
		return nil, errReleaseUnavailable
	}
	lock := extension.ProjectLock{Version: 1, Plugins: s.Pins}
	plan, pins, err := prepareAuditPlan(s.Source, extension.Store(a.store.DataDir()), lock, nil)
	if err != nil || !maps.Equal(pins, s.Pins) {
		return nil, errReleaseDependency
	}
	return &preparedRelease{s, digest, plan}, nil
}

func (v *preparedRelease) annotate(s *store.Store, report *securityaudit.Report) {
	report.AuditProtocol = v.Protocol
	report.PluginDigests = auditDigests(v.Pins)
	report.PlanSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(v.Source)))
	report.ReleaseDigest = v.digest
	// A missing or unreadable previous report must not prevent recording new evidence.
	if prev, err := s.PreviousPublishedAudit(v.PlanID); err == nil && prev != nil {
		securityaudit.CompareAuditReports(prev, report)
	}
}
