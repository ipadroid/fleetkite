package executor

import (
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

type playFactsKey struct{}
type playFacts struct {
	own   map[string]map[string]any
	hosts []hostVarsEntry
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

func (tr *TaskRunner) saveFacts(server config.Server, task config.Task, result plugin.Result, vs *plugin.VariableStore) {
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
	values = tr.safeFacts(values)
	tr.facts.mu.Lock()
	defer tr.facts.mu.Unlock()
	key := serverKey(tr.config.GetEffectiveServer(server))
	if tr.facts.values[key] == nil {
		tr.facts.values[key] = make(map[string]any)
	}
	for name, value := range values {
		tr.facts.values[key][name] = value
	}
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
		snapshot.hosts = append(snapshot.hosts, entry)
	}
	return snapshot
}
