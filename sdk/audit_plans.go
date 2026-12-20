package sdk

import (
	"context"
	"errors"
	"maps"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ipadroid/fleetkite/executor"
	"github.com/ipadroid/fleetkite/internal/auditruntime"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/ipadroid/fleetkite/sdk/securityaudit"
	"github.com/ipadroid/fleetkite/sdk/store"
)

type AuditPlanSummary struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func (a *FleetKite) ListAuditPlans() ([]AuditPlanSummary, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	plans, err := a.store.ListAuditPlans()
	if err != nil {
		return nil, err
	}
	out := make([]AuditPlanSummary, len(plans))
	for i, p := range plans {
		out[i] = AuditPlanSummary{ID: p.ID, Name: p.Name}
	}
	return out, nil
}

func auditDigests(pins map[string]extension.Pin) map[string]string {
	out := make(map[string]string, len(pins))
	for id, pin := range pins {
		out[id] = pin.Digest
	}
	return out
}

func (a *FleetKite) GetAuditPlan(id int64) (*AuditPlanDocument, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	p, err := a.store.GetAuditPlan(id)
	if err != nil {
		return nil, err
	}
	lock, err := extension.ReadLock(a.pluginProjectDirectory(p))
	if err != nil {
		return nil, errors.New("cannot read audit plan plugin lock")
	}
	return &AuditPlanDocument{ID: id, Name: p.Name, Source: p.Config, Pins: auditDigests(lock.Plugins)}, nil
}

// Verify both the editor baseline and the reviewed dependency snapshot.
// New documents never inherit pins from another project's directory.
func (a *FleetKite) auditBaseline(base AuditPlanDocument) (extension.ProjectLock, error) {
	if base.ID == 0 && base.Source == "" && len(base.Pins) == 0 {
		return extension.ProjectLock{Version: 1, Plugins: map[string]extension.Pin{}}, nil
	}
	p, err := a.store.GetAuditPlan(base.ID)
	if err != nil || p.Config != base.Source {
		return extension.ProjectLock{}, ErrProjectEditConflict
	}
	lock, err := extension.ReadLock(a.pluginProjectDirectory(p))
	if err != nil || !maps.Equal(auditDigests(lock.Plugins), base.Pins) {
		return extension.ProjectLock{}, ErrProjectEditConflict
	}
	return lock, nil
}

// SaveAuditPlan preflights the entire document locally, including disabled
// checks. The only path to a different pinned version is a new selection.
func (a *FleetKite) SaveAuditPlan(base AuditPlanDocument, source string, choices map[string]string) (*AuditPlanDocument, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	lock, err := a.auditBaseline(base)
	if err != nil {
		return nil, err
	}
	prepared, pins, err := prepareAuditPlan(source, extension.Store(a.store.DataDir()), lock, choices)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(prepared.Name())
	if name == "" || utf8.RuneCountInString(name) > 128 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return nil, errors.New("play name requires 1 to 128 printable characters")
	}
	p := &store.Project{ID: base.ID, Name: name, Config: source}
	if base.ID == 0 {
		p.ID, err = a.store.CreateAuditPlan(p)
		if err != nil {
			return nil, err
		}
	}
	dir := a.pluginProjectDirectory(p)
	if err = os.MkdirAll(dir, 0700); err == nil {
		err = extension.SaveWithExactProjectPins(dir, lock, pins, func() error {
			if base.ID == 0 {
				return nil
			}
			saved, err := a.store.UpdateAuditPlanIfCurrent(p.ID, p, base.Source)
			if err == nil && !saved {
				return ErrProjectEditConflict
			}
			return err
		})
	}
	if err != nil {
		if base.ID == 0 {
			return nil, errors.Join(err, a.store.DeleteAuditPlan(p.ID))
		}
		return nil, err
	}
	return &AuditPlanDocument{ID: p.ID, Name: name, Source: source, Pins: auditDigests(pins)}, nil
}

func (a *FleetKite) DeleteAuditPlan(base AuditPlanDocument) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if base.ID <= 0 {
		return ErrProjectEditConflict
	}
	if _, err := a.auditBaseline(base); err != nil {
		return err
	}
	return a.store.DeleteAuditPlan(base.ID)
}

func (a *FleetKite) prepareTrial(base AuditPlanDocument) (*auditruntime.Prepared, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if base.ID <= 0 {
		return nil, ErrProjectEditConflict
	}
	lock, err := a.auditBaseline(base)
	if err != nil {
		return nil, err
	}
	prepared, pins, err := prepareAuditPlan(base.Source, extension.Store(a.store.DataDir()), lock, nil)
	if err != nil {
		return nil, err
	}
	if !maps.Equal(pins, lock.Plugins) {
		return nil, ErrProjectEditConflict
	}
	return prepared, nil
}

// RunAuditPlanTrial only accepts a saved, unchanged snapshot and one asset.
// No inventory queries or connections take place before the restricted preflight.
func (a *FleetKite) RunAuditPlanTrial(ctx context.Context, base AuditPlanDocument, hostID int64) (*securityaudit.Report, error) {
	if hostID <= 0 {
		return nil, ErrHostNotFound
	}
	base.Pins = maps.Clone(base.Pins)
	prepared, err := a.prepareTrial(base)
	if err != nil {
		return nil, err
	}
	host, err := a.store.GetHost(hostID)
	if err != nil {
		return nil, err
	}
	target, open, err := a.auditTarget(host)
	if err != nil {
		return nil, err
	}
	return a.recordAuditTrial(ctx, base, prepared, target, open)
}

func (a *FleetKite) auditTarget(host *store.Host) (auditruntime.Target, func(context.Context) (auditruntime.Host, error), error) {
	cfg, err := a.inventory.sshConfigForHost(host)
	if err != nil {
		return auditruntime.Target{}, nil, errors.New("cannot resolve audit asset connection settings")
	}
	cfg.StrictHostKeyCheck = true
	cfg.TrustOnFirstUse = false
	target := auditruntime.Target{ID: host.ID, Name: host.Name, IP: cfg.Host, Port: cfg.Port, User: cfg.User}
	return target, func(runCtx context.Context) (auditruntime.Host, error) {
		client, err := util.NewSSHClientWithContext(runCtx, cfg)
		if err != nil {
			return nil, err
		}
		// Prepared.Run always cancels the per-asset context when it returns.
		context.AfterFunc(runCtx, func() { _ = client.Close() })
		return &planHost{AuditHost: executor.NewAuditHost(plugin.NewSSHAdapter(client)), client: client}, nil
	}, nil
}
