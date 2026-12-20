package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func releaseDigest(payload string) string {
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

func TestAuditPlanReleaseStorageEncryptionAndIsolation(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	normalID, err := s.CreateProject(&Project{Name: "normal-project", Config: "plays: []"})
	if err != nil {
		t.Fatal(err)
	}
	planA, err := s.CreateAuditPlan(&Project{Name: "plan-a", Config: "plays: []"})
	if err != nil {
		t.Fatal(err)
	}
	planB, err := s.CreateAuditPlan(&Project{Name: "plan-b", Config: "plays: []"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.CreateAuditPlanRelease(nil); err == nil {
		t.Fatal("expected nil release to be rejected")
	}
	if _, err := s.CreateAuditPlanRelease(&AuditPlanRelease{PlanID: normalID, Name: "wrong", Payload: "secret-normal"}); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("normal project accepted as release plan: %v", err)
	}
	if _, err := s.CreateAuditPlanRelease(&AuditPlanRelease{PlanID: 99999, Name: "missing", Payload: "secret-missing"}); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("missing plan accepted as release plan: %v", err)
	}

	payloadA1 := `{"name":"plan-a","secret":"release-one-secret"}`
	first := &AuditPlanRelease{PlanID: planA, Name: "v1", Payload: payloadA1}
	id1, err := s.CreateAuditPlanRelease(first)
	if err != nil {
		t.Fatal(err)
	}
	wantDigest := releaseDigest(payloadA1)
	if id1 <= 0 || first.ID != id1 || first.Digest != wantDigest {
		t.Fatalf("unexpected created release metadata: id=%d release=%+v wantDigest=%s", id1, first, wantDigest)
	}

	var rawPlan int64
	var rawName, rawDigest, rawPayload string
	if err := s.DB().QueryRow(
		`SELECT plan_id, name, digest, payload FROM audit_plan_releases WHERE id=?`, id1,
	).Scan(&rawPlan, &rawName, &rawDigest, &rawPayload); err != nil {
		t.Fatal(err)
	}
	if rawPlan != planA || rawName != "v1" || rawDigest != wantDigest {
		t.Fatalf("plaintext metadata mismatch: plan=%d name=%q digest=%q", rawPlan, rawName, rawDigest)
	}
	if rawDigest != strings.ToLower(rawDigest) {
		t.Fatalf("digest is not lowercase: %q", rawDigest)
	}
	if !strings.HasPrefix(rawPayload, encryptedPrefix) || strings.Contains(rawPayload, "release-one-secret") {
		t.Fatalf("release payload is not sealed: %q", rawPayload)
	}

	// Same plan_id+digest is idempotent and does not rename or duplicate the release.
	second := &AuditPlanRelease{PlanID: planA, Name: "v1-renamed", Payload: payloadA1}
	id1Again, err := s.CreateAuditPlanRelease(second)
	if err != nil {
		t.Fatal(err)
	}
	if id1Again != id1 || second.ID != id1 || second.Digest != wantDigest {
		t.Fatalf("idempotent create returned id=%d second=%+v, want id=%d", id1Again, second, id1)
	}
	var count int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM audit_plan_releases WHERE plan_id=? AND digest=?`, planA, wantDigest).Scan(&count); err != nil || count != 1 {
		t.Fatalf("duplicate release row count=%d err=%v", count, err)
	}
	if err := s.DB().QueryRow(`SELECT name FROM audit_plan_releases WHERE id=?`, id1).Scan(&rawName); err != nil || rawName != "v1" {
		t.Fatalf("idempotent create changed stored name: %q %v", rawName, err)
	}

	payloadA2 := `{"name":"plan-a","secret":"release-two-secret"}`
	id2, err := s.CreateAuditPlanRelease(&AuditPlanRelease{PlanID: planA, Name: "v2", Payload: payloadA2})
	if err != nil {
		t.Fatal(err)
	}
	if id2 <= id1 {
		t.Fatalf("expected increasing release id, got %d <= %d", id2, id1)
	}
	// The same payload on a different plan is a separate release.
	payloadB1 := payloadA1
	id3, err := s.CreateAuditPlanRelease(&AuditPlanRelease{PlanID: planB, Name: "b-v1", Payload: payloadB1})
	if err != nil {
		t.Fatal(err)
	}
	if id3 <= id2 {
		t.Fatalf("expected increasing release id, got %d <= %d", id3, id2)
	}

	got, err := s.GetAuditPlanRelease(id1)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != id1 || got.PlanID != planA || got.Name != "v1" || got.Digest != wantDigest || got.Payload != payloadA1 {
		t.Fatalf("unexpected release readback: %+v", got)
	}
	rawJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(rawJSON, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["id"] != float64(id1) || fields["plan_id"] != float64(planA) || fields["name"] != "v1" || fields["digest"] != wantDigest {
		t.Fatalf("release JSON metadata mismatch: %s", rawJSON)
	}
	if _, ok := fields["Payload"]; ok {
		t.Fatalf("release JSON exposed Payload: %s", rawJSON)
	}
	if _, ok := fields["payload"]; ok {
		t.Fatalf("release JSON exposed payload: %s", rawJSON)
	}
	if strings.Contains(string(rawJSON), "release-one-secret") {
		t.Fatalf("release JSON leaked payload content: %s", rawJSON)
	}

	list, err := s.ListAuditPlanReleases()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 {
		t.Fatalf("expected 3 releases, got %d: %+v", len(list), list)
	}
	wantIDs := []int64{id3, id2, id1}
	for i, item := range list {
		if item.ID != wantIDs[i] {
			t.Fatalf("release list order mismatch at %d: %+v", i, list)
		}
		if item.Payload != "" {
			t.Fatalf("ListAuditPlanReleases returned payload: %+v", item)
		}
		if item.Digest == "" || item.Name == "" || item.PlanID <= 0 {
			t.Fatalf("release list metadata incomplete: %+v", item)
		}
	}
	if list[0].PlanID != planB || list[0].Name != "b-v1" || list[0].Digest != releaseDigest(payloadB1) {
		t.Fatalf("unexpected release list metadata: %+v", list[0])
	}

	if _, err := s.GetAuditPlanRelease(99999); !errors.Is(err, ErrAuditPlanReleaseNotFound) {
		t.Fatalf("missing release error mismatch: %v", err)
	}
	if _, err := s.GetAuditPlanRelease(0); !errors.Is(err, ErrAuditPlanReleaseNotFound) {
		t.Fatalf("zero release id error mismatch: %v", err)
	}

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	dbBytes, err := os.ReadFile(filepath.Join(dir, "fleetkite.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"release-one-secret", "release-two-secret"} {
		if strings.Contains(string(dbBytes), secret) {
			t.Fatalf("database retained plaintext release payload: %s", secret)
		}
	}
}

func TestAuditPlanReleaseConcurrentIdempotentCreate(t *testing.T) {
	dir := t.TempDir()
	first, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	planID, err := first.CreateAuditPlan(&Project{Name: "plan", Config: "plays: []"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()

	payload := "concurrent-release-payload"
	if _, err := first.CreateAuditPlanRelease(&AuditPlanRelease{
		PlanID:  planID,
		Name:    "bad-digest",
		Digest:  strings.Repeat("0", 64),
		Payload: payload,
	}); err == nil {
		t.Fatal("mismatched supplied digest accepted")
	}

	start := make(chan struct{})
	type outcome struct {
		id  int64
		err error
	}
	results := make(chan outcome, 2)
	for _, s := range []*Store{first, second} {
		go func(s *Store) {
			<-start
			id, err := s.CreateAuditPlanRelease(&AuditPlanRelease{PlanID: planID, Name: "v1", Payload: payload})
			results <- outcome{id, err}
		}(s)
	}
	close(start)
	left, right := <-results, <-results
	if left.err != nil || right.err != nil || left.id != right.id || left.id <= 0 {
		t.Fatalf("concurrent idempotent create mismatch: %+v %+v", left, right)
	}
	var count int
	if err := first.DB().QueryRow(`SELECT COUNT(*) FROM audit_plan_releases WHERE plan_id=? AND digest=?`, planID, releaseDigest(payload)).Scan(&count); err != nil || count != 1 {
		t.Fatalf("concurrent create row count=%d err=%v", count, err)
	}
}

func TestAuditPlanReleaseDigestVerificationAndTamper(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	planID, err := s.CreateAuditPlan(&Project{Name: "plan", Config: "plays: []"})
	if err != nil {
		t.Fatal(err)
	}
	payload := `{"secret":"digest-check-secret"}`
	releaseID, err := s.CreateAuditPlanRelease(&AuditPlanRelease{PlanID: planID, Name: "v1", Payload: payload})
	if err != nil {
		t.Fatal(err)
	}
	goodDigest := releaseDigest(payload)

	// Plaintext tamper with unchanged digest must be rejected on read.
	tampered, err := s.seal(`{"secret":"tampered-secret"}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE audit_plan_releases SET payload=? WHERE id=?`, tampered, releaseID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetAuditPlanRelease(releaseID); err == nil || got != nil {
		t.Fatalf("digest mismatch accepted: %+v %v", got, err)
	}

	// A non-lowercase digest is not the canonical lowercase SHA-256.
	sealed, err := s.seal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE audit_plan_releases SET payload=?, digest=? WHERE id=?`, sealed, strings.ToUpper(goodDigest), releaseID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetAuditPlanRelease(releaseID); err == nil {
		t.Fatal("uppercase digest accepted")
	}

	// Corrupt ciphertext must fail authentication rather than fall back to plaintext.
	if _, err := s.DB().Exec(`UPDATE audit_plan_releases SET payload=?, digest=? WHERE id=?`, encryptedPrefix+"not-valid-base64", goodDigest, releaseID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetAuditPlanRelease(releaseID); err == nil {
		t.Fatal("corrupt ciphertext accepted")
	}

	if _, err := s.DB().Exec(`UPDATE audit_plan_releases SET payload=?, digest=? WHERE id=?`, sealed, goodDigest, releaseID); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetAuditPlanRelease(releaseID)
	if err != nil || got.Payload != payload || got.Digest != goodDigest {
		t.Fatalf("restored release read failed: %+v %v", got, err)
	}
}

func TestAuditPlanReleaseSchemaAndPlaintextMigration(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	planID, err := s.CreateAuditPlan(&Project{Name: "plan", Config: "plays: []"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Simulate an older database that predates the release table.
	raw, err := sql.Open("sqlite", filepath.Join(dir, "fleetkite.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`DROP TABLE audit_plan_releases`); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = New(dir)
	if err != nil {
		t.Fatalf("opening legacy database failed: %v", err)
	}
	list, err := s.ListAuditPlanReleases()
	if err != nil || len(list) != 0 {
		t.Fatalf("new release table not initialized: %+v %v", list, err)
	}
	payload := "legacy-release-plaintext-secret"
	releaseID, err := s.CreateAuditPlanRelease(&AuditPlanRelease{PlanID: planID, Name: "legacy", Payload: payload})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Simulate a legacy plaintext payload row; reopening must seal it.
	raw, err = sql.Open("sqlite", filepath.Join(dir, "fleetkite.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`UPDATE audit_plan_releases SET payload=? WHERE id=?`, payload, releaseID); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = New(dir)
	if err != nil {
		t.Fatalf("reopening for encryption migration failed: %v", err)
	}
	got, err := s.GetAuditPlanRelease(releaseID)
	if err != nil || got.Payload != payload {
		t.Fatalf("migrated release mismatch: %+v %v", got, err)
	}
	var rawPayload string
	if err := s.DB().QueryRow(`SELECT payload FROM audit_plan_releases WHERE id=?`, releaseID).Scan(&rawPayload); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(rawPayload, encryptedPrefix) || strings.Contains(rawPayload, payload) {
		t.Fatalf("legacy release payload not sealed: %q", rawPayload)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	dbBytes, err := os.ReadFile(filepath.Join(dir, "fleetkite.db"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(dbBytes), payload) {
		t.Fatal("database retained plaintext release payload after migration")
	}
}

func setupReleaseOnlyStore(t *testing.T) (dir string, releaseID int64, payload string, key []byte) {
	t.Helper()
	dir = t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	planID, err := s.CreateAuditPlan(&Project{Name: "plan", Config: "plays: []"})
	if err != nil {
		t.Fatal(err)
	}
	payload = "key-isolation-release-secret"
	releaseID, err = s.CreateAuditPlanRelease(&AuditPlanRelease{PlanID: planID, Name: "v1", Payload: payload})
	if err != nil {
		t.Fatal(err)
	}
	// Remove the draft so the published release is the only protected row left.
	if err := s.DeleteAuditPlan(planID); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	key, err = os.ReadFile(filepath.Join(dir, "credentials.key"))
	if err != nil {
		t.Fatal(err)
	}
	return dir, releaseID, payload, key
}

func TestAuditPlanReleaseMissingAndRotatedKey(t *testing.T) {
	t.Run("missing key", func(t *testing.T) {
		dir, _, _, _ := setupReleaseOnlyStore(t)
		if err := os.Remove(filepath.Join(dir, "credentials.key")); err != nil {
			t.Fatal(err)
		}
		if _, err := New(dir); err == nil {
			t.Fatal("expected New to fail when credentials.key is missing for a sealed release")
		}
		if _, err := os.Stat(filepath.Join(dir, "credentials.key")); !os.IsNotExist(err) {
			t.Fatal("missing key was silently recreated")
		}
	})

	t.Run("rotated key", func(t *testing.T) {
		dir, releaseID, payload, originalKey := setupReleaseOnlyStore(t)
		otherDigest := sha256.Sum256([]byte("replacement-key-material"))
		replacement := []byte(otherDigest[:])
		keyPath := filepath.Join(dir, "credentials.key")
		if err := os.WriteFile(keyPath, replacement, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := New(dir); err == nil {
			t.Fatal("expected New to reject a rotated key that cannot decrypt sealed releases")
		}
		storedKey, err := os.ReadFile(keyPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(storedKey) != string(replacement) {
			t.Fatal("failed open modified the replacement key")
		}
		if err := os.WriteFile(keyPath, originalKey, 0600); err != nil {
			t.Fatal(err)
		}
		s, err := New(dir)
		if err != nil {
			t.Fatalf("reopening with original key failed: %v", err)
		}
		defer s.Close()
		got, err := s.GetAuditPlanRelease(releaseID)
		if err != nil || got.Payload != payload {
			t.Fatalf("release lost across key restore: %+v %v", got, err)
		}
	})
}

func TestAuditPlanReleaseDeleteDraftAndReopenIsolation(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	normalID, err := s.CreateProject(&Project{Name: "normal", Config: "plays: []"})
	if err != nil {
		t.Fatal(err)
	}
	planID, err := s.CreateAuditPlan(&Project{Name: "plan", Config: "secret: draft-plan-secret"})
	if err != nil {
		t.Fatal(err)
	}
	payload := "published-payload-json-secret"
	releaseID, err := s.CreateAuditPlanRelease(&AuditPlanRelease{PlanID: planID, Name: "published-v1", Payload: payload})
	if err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteProject(planID); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("normal delete removed audit plan: %v", err)
	}
	if err := s.DeleteAuditPlan(normalID); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("audit delete removed normal project: %v", err)
	}
	if err := s.DeleteAuditPlan(planID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetAuditPlan(planID); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("draft plan still present: %v", err)
	}
	if _, err := s.CreateAuditPlanRelease(&AuditPlanRelease{PlanID: planID, Name: "after-delete", Payload: "new-payload"}); !errors.Is(err, ErrProjectNotFound) {
		t.Fatalf("new release accepted for deleted draft: %v", err)
	}
	got, err := s.GetAuditPlanRelease(releaseID)
	if err != nil || got.PlanID != planID || got.Name != "published-v1" || got.Payload != payload {
		t.Fatalf("draft deletion affected published release: %+v %v", got, err)
	}
	list, err := s.ListAuditPlanReleases()
	if err != nil || len(list) != 1 || list[0].ID != releaseID || list[0].Payload != "" {
		t.Fatalf("published release list affected by draft deletion: %+v %v", list, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err = s.GetAuditPlanRelease(releaseID)
	if err != nil || got.Payload != payload {
		t.Fatalf("published release lost after reopen: %+v %v", got, err)
	}
}

func TestSecurityAuditTargetRefReleaseValidation(t *testing.T) {
	if ref, err := ParseSecurityAuditTargetRef(`{"scope":"all"}`); err != nil || ref.ReleaseID != 0 || ref.PlaybookID != 0 {
		t.Fatalf("old target ref parsing changed: %+v %v", ref, err)
	}
	legacyFormatted, err := FormatSecurityAuditTargetRef(SecurityAuditTargetRef{Scope: SecurityAuditScopeAll})
	if err != nil || legacyFormatted != `{"scope":"all"}` {
		t.Fatalf("old target ref formatting changed: %q %v", legacyFormatted, err)
	}
	formatted, err := FormatSecurityAuditTargetRef(SecurityAuditTargetRef{Scope: SecurityAuditScopeAll, ReleaseID: 42})
	if err != nil || !strings.Contains(formatted, `"release_id":42`) {
		t.Fatalf("release target formatting mismatch: %q %v", formatted, err)
	}
	parsed, err := ParseSecurityAuditTargetRef(formatted)
	if err != nil || parsed.ReleaseID != 42 || parsed.PlaybookID != 0 {
		t.Fatalf("release target parsing mismatch: %+v %v", parsed, err)
	}
	if _, err := FormatSecurityAuditTargetRef(SecurityAuditTargetRef{Scope: SecurityAuditScopeAll, ReleaseID: -1}); err == nil {
		t.Fatal("negative release_id formatted")
	}

	invalid := []string{
		`{"scope":"all","release_id":0}`,
		`{"scope":"all","release_id":-1}`,
		`{"scope":"all","release_id":null}`,
		`{"scope":"all","release_id":"5"}`,
		`{"scope":"all","release_id":1.5}`,
		`{"scope":"all","playbook_id":2,"release_id":5}`,
	}
	for _, raw := range invalid {
		if _, err := ParseSecurityAuditTargetRef(raw); err == nil {
			t.Fatalf("invalid target ref accepted: %s", raw)
		}
	}
}

func TestScheduledTaskReleaseReferenceValidation(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	planID, err := s.CreateAuditPlan(&Project{Name: "plan", Config: "plays: []"})
	if err != nil {
		t.Fatal(err)
	}
	releaseID, err := s.CreateAuditPlanRelease(&AuditPlanRelease{PlanID: planID, Name: "v1", Payload: "release-payload-one"})
	if err != nil {
		t.Fatal(err)
	}
	release2, err := s.CreateAuditPlanRelease(&AuditPlanRelease{PlanID: planID, Name: "v2", Payload: "release-payload-two"})
	if err != nil {
		t.Fatal(err)
	}
	normalID, err := s.CreateProject(&Project{Name: "normal", Config: "plays: []"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)

	missingRef, err := FormatSecurityAuditTargetRef(SecurityAuditTargetRef{Scope: SecurityAuditScopeAll, ReleaseID: 99999})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateScheduledTask(&ScheduledTask{
		Name:       "missing-release",
		Enabled:    true,
		CronExpr:   "0 * * * *",
		TargetType: TargetTypeSecurityAudit,
		TargetRef:  missingRef,
	}, now); !errors.Is(err, ErrAuditPlanReleaseNotFound) {
		t.Fatalf("missing release reference error mismatch: %v", err)
	}

	bothRef := `{"scope":"all","playbook_id":` + jsonInt64(normalID) + `,"release_id":` + jsonInt64(releaseID) + `}`
	if _, err := s.CreateScheduledTask(&ScheduledTask{
		Name:       "conflicting-reference",
		Enabled:    true,
		CronExpr:   "0 * * * *",
		TargetType: TargetTypeSecurityAudit,
		TargetRef:  bothRef,
	}, now); err == nil {
		t.Fatal("conflicting playbook_id and release_id accepted")
	}
	if _, err := s.CreateScheduledTask(&ScheduledTask{
		Name:       "explicit-zero-release",
		Enabled:    true,
		CronExpr:   "0 * * * *",
		TargetType: TargetTypeSecurityAudit,
		TargetRef:  `{"scope":"all","release_id":0}`,
	}, now); err == nil {
		t.Fatal("explicit zero release_id accepted")
	}

	releaseRef, err := FormatSecurityAuditTargetRef(SecurityAuditTargetRef{Scope: SecurityAuditScopeAll, ReleaseID: releaseID})
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := s.CreateScheduledTask(&ScheduledTask{
		Name:       "release-task",
		Enabled:    true,
		CronExpr:   "0 * * * *",
		TargetType: TargetTypeSecurityAudit,
		TargetRef:  releaseRef,
	}, now)
	if err != nil {
		t.Fatalf("create release task failed: %v", err)
	}
	task, err := s.GetScheduledTask(taskID)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseSecurityAuditTargetRef(task.TargetRef)
	if err != nil || parsed.ReleaseID != releaseID || parsed.PlaybookID != 0 {
		t.Fatalf("release task target not preserved: %+v %v", task.TargetRef, err)
	}

	// Updating to a missing release must fail without overwriting the existing target.
	if err := s.UpdateScheduledTask(taskID, &ScheduledTask{
		Name:       "release-task",
		Enabled:    true,
		CronExpr:   "0 * * * *",
		TargetType: TargetTypeSecurityAudit,
		TargetRef:  missingRef,
	}, now); !errors.Is(err, ErrAuditPlanReleaseNotFound) {
		t.Fatalf("update with missing release error mismatch: %v", err)
	}
	task, err = s.GetScheduledTask(taskID)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err = ParseSecurityAuditTargetRef(task.TargetRef)
	if err != nil || parsed.ReleaseID != releaseID {
		t.Fatalf("failed update altered task target: %+v %v", task.TargetRef, err)
	}
	releaseRef2, err := FormatSecurityAuditTargetRef(SecurityAuditTargetRef{Scope: SecurityAuditScopeAll, ReleaseID: release2})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateScheduledTask(taskID, &ScheduledTask{
		Name:       "release-task",
		Enabled:    true,
		CronExpr:   "0 * * * *",
		TargetType: TargetTypeSecurityAudit,
		TargetRef:  releaseRef2,
	}, now); err != nil {
		t.Fatalf("valid release update failed: %v", err)
	}

	// Legacy targets without release_id remain valid and keep their behavior.
	legacyRef, err := FormatSecurityAuditTargetRef(SecurityAuditTargetRef{Scope: SecurityAuditScopeAll})
	if err != nil {
		t.Fatal(err)
	}
	legacyTaskID, err := s.CreateScheduledTask(&ScheduledTask{
		Name:       "legacy-task",
		Enabled:    true,
		CronExpr:   "0 * * * *",
		TargetType: TargetTypeSecurityAudit,
		TargetRef:  legacyRef,
	}, now)
	if err != nil {
		t.Fatalf("legacy target task failed: %v", err)
	}
	legacyTask, err := s.GetScheduledTask(legacyTaskID)
	if err != nil {
		t.Fatal(err)
	}
	legacyParsed, err := ParseSecurityAuditTargetRef(legacyTask.TargetRef)
	if err != nil || legacyParsed.ReleaseID != 0 || legacyParsed.PlaybookID != 0 {
		t.Fatalf("legacy task target changed: %+v %v", legacyParsed, err)
	}
	playbookRef, err := FormatSecurityAuditTargetRef(SecurityAuditTargetRef{Scope: SecurityAuditScopeAll, PlaybookID: normalID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateScheduledTask(&ScheduledTask{
		Name:       "playbook-task",
		Enabled:    true,
		CronExpr:   "0 * * * *",
		TargetType: TargetTypeSecurityAudit,
		TargetRef:  playbookRef,
	}, now); err != nil {
		t.Fatalf("legacy playbook target failed: %v", err)
	}

	// Publishing a release and then deleting its draft keeps references valid.
	if err := s.DeleteAuditPlan(planID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetAuditPlanRelease(release2); err != nil {
		t.Fatalf("published release disappeared with draft: %v", err)
	}
	if _, err := s.CreateScheduledTask(&ScheduledTask{
		Name:       "post-delete-release-task",
		Enabled:    true,
		CronExpr:   "0 * * * *",
		TargetType: TargetTypeSecurityAudit,
		TargetRef:  releaseRef2,
	}, now); err != nil {
		t.Fatalf("published release reference rejected after draft deletion: %v", err)
	}
}

func jsonInt64(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
