package extension

import (
	"fmt"
	"maps"
	"slices"
	"sync"
)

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
		approval, ok, err := r.trust.approval(bundle)
		if !ok {
			return Selected{}, fmt.Errorf("plugin %s@%s SHA-256 %s is not approved; review the pinned version in Plugin Manager or use fleetkite plugins trust", id, pin.Version, pin.Digest)
		}
		if err != nil {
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
