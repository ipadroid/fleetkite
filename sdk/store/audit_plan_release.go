package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/ipadroid/fleetkite/sdk/securityaudit"
)

// ErrAuditPlanReleaseNotFound 表示只读体检方案发布版本不存在。
var ErrAuditPlanReleaseNotFound = errors.New("audit plan release not found")

// AuditPlanRelease represents an immutable published version of a read-only audit plan.
type AuditPlanRelease struct {
	ID      int64  `json:"id"`
	PlanID  int64  `json:"plan_id"`
	Name    string `json:"name"`
	Digest  string `json:"digest"`
	Payload string `json:"-"`
}

func auditPlanReleaseDigest(payload string) string {
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

// CreateAuditPlanRelease stores an immutable release for an existing audit plan or a built-in preset.
// Releases with the same plan_id and payload digest are idempotent.
func (s *Store) CreateAuditPlanRelease(r *AuditPlanRelease) (int64, error) {
	if r == nil {
		return 0, errors.New("audit plan release is required")
	}
	digest := auditPlanReleaseDigest(r.Payload)
	if r.Digest != "" && !strings.EqualFold(r.Digest, digest) {
		return 0, errors.New("audit plan release digest does not match payload")
	}
	sealed, err := s.seal(r.Payload)
	if err != nil {
		return 0, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	// Presets have no editable project. Restrict the exception to their
	// reserved IDs, and check user plan existence in the INSERT itself.
	preset := securityaudit.IsPresetPlan(r.PlanID)
	if _, err := s.db.Exec(
		`INSERT INTO audit_plan_releases (plan_id, name, digest, payload)
		 SELECT ?, ?, ?, ?
		 WHERE ? OR EXISTS (SELECT 1 FROM projects WHERE id=? AND audit_protocol=?)
		 ON CONFLICT(plan_id, digest) DO NOTHING`,
		r.PlanID, r.Name, digest, sealed, preset, r.PlanID, projectAuditProtocolAuditPlan,
	); err != nil {
		return 0, err
	}

	var id int64
	var storedPayload string
	err = s.db.QueryRow(
		`SELECT id, payload FROM audit_plan_releases WHERE plan_id=? AND digest=?
		 AND (? OR EXISTS (SELECT 1 FROM projects WHERE id=? AND audit_protocol=?))`,
		r.PlanID, digest, preset, r.PlanID, projectAuditProtocolAuditPlan,
	).Scan(&id, &storedPayload)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrProjectNotFound
	}
	if err != nil {
		return 0, err
	}
	plain, err := s.open(storedPayload)
	if err != nil {
		return 0, err
	}
	if auditPlanReleaseDigest(plain) != digest {
		return 0, fmt.Errorf("audit plan release %d digest mismatch", id)
	}
	r.ID = id
	r.Digest = digest
	return id, nil
}

// GetAuditPlanRelease reads and decrypts a single immutable release, verifying its digest.
func (s *Store) GetAuditPlanRelease(id int64) (*AuditPlanRelease, error) {
	var r AuditPlanRelease
	var sealedPayload string
	err := s.db.QueryRow(
		`SELECT id, plan_id, name, digest, payload FROM audit_plan_releases WHERE id=?`,
		id,
	).Scan(&r.ID, &r.PlanID, &r.Name, &r.Digest, &sealedPayload)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAuditPlanReleaseNotFound
	}
	if err != nil {
		return nil, err
	}
	plain, err := s.open(sealedPayload)
	if err != nil {
		return nil, err
	}
	if auditPlanReleaseDigest(plain) != r.Digest {
		return nil, fmt.Errorf("audit plan release %d digest mismatch", id)
	}
	r.Payload = plain
	return &r, nil
}

// ListAuditPlanReleases lists release metadata only, newest first.
func (s *Store) ListAuditPlanReleases() ([]AuditPlanRelease, error) {
	rows, err := s.db.Query(
		`SELECT id, plan_id, name, digest FROM audit_plan_releases ORDER BY id DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]AuditPlanRelease, 0)
	for rows.Next() {
		var item AuditPlanRelease
		if err := rows.Scan(&item.ID, &item.PlanID, &item.Name, &item.Digest); err != nil {
			return nil, err
		}
		list = append(list, item)
	}
	return list, rows.Err()
}
