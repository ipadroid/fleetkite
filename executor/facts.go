package executor

import (
	"context"
	"maps"
	"net"
	"slices"
	"strconv"
	"sync"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

type hostFacts struct {
	mu     sync.RWMutex
	values map[string]map[string]any
}

type onceFactsKey struct{}
type playFactsKey struct{}
type playFacts struct {
	own   map[string]map[string]any
	hosts []hostVarsEntry
	eager bool
}

type hostVarsEntry struct {
	label  string
	alias  string
	values map[string]any
}

func (tr *TaskRunner) copyHostVars(snapshot []hostVarsEntry) map[string]any {
	hosts := make(map[string]any, len(snapshot)*2)
	for _, host := range snapshot {
		// Recheck for secrets registered since the Play snapshot was taken.
		values := tr.safeFacts(host.values)
		hosts[host.label] = values
		if host.alias != "" {
			hosts[host.alias] = values
		}
	}
	return hosts
}

func (tr *TaskRunner) safeFacts(values map[string]any) map[string]any {
	safe := make(map[string]any, len(values))
	for key, value := range values {
		if plugin.IsSensitiveKey(key) || key == "hostvars" {
			continue
		}
		if item, ok := tr.safeFactValue(value); ok {
			safe[key] = item
		}
	}
	return safe
}

func (tr *TaskRunner) safeFactValue(value any) (any, bool) {
	switch v := value.(type) {
	case map[string]any:
		return tr.safeFacts(v), true
	case []any:
		out := make([]any, len(v))
		for i, val := range v {
			// Rejected values are nil so the remaining indexes stay stable.
			out[i], _ = tr.safeFactValue(val)
		}
		return out, true
	case []string:
		out := slices.Clone(v)
		for i, val := range v {
			if _, ok := tr.safeFactValue(val); !ok {
				out[i] = ""
			}
		}
		return out, true
	case string:
		if util.IsVaultValue(v) || tr.logger.Redact(v) != v {
			return nil, false
		}
		return v, true
	case int, int64, uint64, float64, bool, nil:
		return v, true
	}
	return nil, false
}

func (tr *TaskRunner) saveFacts(ctx context.Context, server config.Server, task config.Task, result plugin.Result, vs *plugin.VariableStore) {
	if tr.facts == nil || result.Status == plugin.StatusFailed || result.Status == plugin.StatusSkipped {
		return
	}
	var values map[string]any
	switch task.Type {
	case "setup":
		values = result.Data
	case "set_fact":
		if enabled, _ := result.Data["cacheable"].(bool); !enabled {
			return
		}
		values = make(map[string]any)
		names, _ := result.Data["set_facts"].([]string)
		for _, name := range names {
			values[name] = vs.Get(name)
		}
	default:
		return
	}
	tr.publishFacts(ctx, server, values)
}

// Copy and filter again when replaying a shared commit. A secret may have
// been registered since the leader ran, and each host owns its cached values.
func (tr *TaskRunner) publishFacts(ctx context.Context, server config.Server, values map[string]any) {
	values = tr.safeFacts(values)
	if len(values) == 0 {
		return
	}
	if shared, ok := ctx.Value(onceFactsKey{}).(map[string]any); ok {
		maps.Copy(shared, values)
	}
	tr.facts.mu.Lock()
	defer tr.facts.mu.Unlock()
	key := serverKey(tr.config.GetEffectiveServer(server))
	if tr.facts.values[key] == nil {
		tr.facts.values[key] = make(map[string]any)
	}
	maps.Copy(tr.facts.values[key], values)
}

func (tr *TaskRunner) snapshotFacts() playFacts {
	tr.facts.mu.RLock()
	defer tr.facts.mu.RUnlock()
	snapshot := playFacts{
		own:   make(map[string]map[string]any, len(tr.config.Servers)),
		hosts: make([]hostVarsEntry, 0, len(tr.config.Servers)),
	}
	names := make(map[string]int)
	for _, server := range tr.config.Servers {
		names[server.IP]++
	}
	for _, server := range tr.config.Servers {
		effective := tr.config.GetEffectiveServer(server)
		key := serverKey(effective)
		facts := tr.safeFacts(tr.facts.values[key])
		snapshot.own[key] = facts
		host := tr.safeFacts(tr.config.TargetVars(effective))
		// Local bindings may expose mutable values from own. Keep the shared
		// snapshot for hostvars independent of those bindings.
		host["facts"] = tr.safeFacts(facts)
		host["inventory_hostname"] = effective.IP
		host["port"] = effective.Port
		entry := hostVarsEntry{label: effective.IP, values: host}
		if names[effective.IP] > 1 {
			entry.label = key
		} else {
			entry.alias = effective.User + "@" + net.JoinHostPort(effective.IP, strconv.Itoa(effective.Port))
		}
		// A sensitive inventory name or an "answer" field can make otherwise
		// safe facts contribute to redaction. Preserve eager scanning in that case.
		if !snapshot.eager {
			snapshot.eager = len(plugin.SensitiveValues(map[string]any{"hostvars": map[string]any{entry.label: host}})) > 0 || plugin.IsSensitiveKey(entry.alias)
		}
		snapshot.hosts = append(snapshot.hosts, entry)
	}
	return snapshot
}
