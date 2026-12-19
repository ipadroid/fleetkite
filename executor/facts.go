package executor

import (
	"context"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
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
	own      map[string]map[string]any
	hostvars *hostVarsSnapshot
	eager    bool
}

// hostVarsSnapshot 为单个 Play 持有的私有不可变主机变量快照，按 label 和 alias 建立索引。
// 内部 map/slice 在构造后绝不修改，每次对外返回均执行深拷贝和动态脱敏检查。
type hostVarsSnapshot struct {
	runner  *TaskRunner
	index   map[string]int
	entries []hostVarsEntry
}

type hostVarsEntry struct {
	label, alias string
	values       map[string]any
}

func (s *hostVarsSnapshot) All() map[string]any {
	hosts := make(map[string]any, len(s.index))
	// Preserve the two names for a host within one detached result.
	for _, entry := range s.entries {
		values := s.runner.safeFacts(entry.values)
		hosts[entry.label] = values
		if entry.alias != "" {
			hosts[entry.alias] = values
		}
	}
	return hosts
}

func (s *hostVarsSnapshot) Lookup(path []string) (any, bool) {
	if len(path) == 0 {
		return s.All(), true
	}
	pos, ok := s.index[path[0]]
	if !ok {
		return nil, false
	}
	var current any = s.entries[pos].values
	for _, part := range path[1:] {
		if strings.HasPrefix(part, "[") && strings.HasSuffix(part, "]") {
			index, err := strconv.Atoi(strings.Trim(part, "[]"))
			if err != nil {
				return nil, false
			}
			slice, ok := current.([]any)
			if !ok || index < 0 || index >= len(slice) {
				return nil, false
			}
			current = slice[index]
			continue
		}
		m, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		if s.runner.policy.IsSensitiveKey(part) || part == "hostvars" {
			return nil, false
		}
		next, exists := m[part]
		if !exists {
			return nil, false
		}
		current = next
	}
	return s.runner.safeFactValue(current)
}

func (tr *TaskRunner) safeFacts(values map[string]any) map[string]any {
	safe := make(map[string]any, len(values))
	for key, value := range values {
		if tr.policy.IsSensitiveKey(key) || key == "hostvars" {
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
		own: make(map[string]map[string]any, len(tr.config.Servers)),
		hostvars: &hostVarsSnapshot{
			runner:  tr,
			index:   make(map[string]int, len(tr.config.Servers)*2),
			entries: make([]hostVarsEntry, 0, len(tr.config.Servers)),
		},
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
		// Both local bindings and inventory readers detach facts on access.
		host["facts"] = facts
		host["inventory_hostname"] = effective.IP
		host["port"] = effective.Port
		label := effective.IP
		alias := ""
		if names[effective.IP] > 1 {
			label = key
		} else {
			alias = effective.User + "@" + net.JoinHostPort(effective.IP, strconv.Itoa(effective.Port))
		}
		pos := len(snapshot.hostvars.entries)
		snapshot.hostvars.entries = append(snapshot.hostvars.entries, hostVarsEntry{label, alias, host})
		snapshot.hostvars.index[label] = pos
		if alias != "" {
			snapshot.hostvars.index[alias] = pos
		}
		// A sensitive inventory name or an "answer" field can make otherwise
		// safe facts contribute to redaction. Preserve eager scanning in that case.
		if !snapshot.eager {
			snapshot.eager = len(tr.policy.SensitiveValues(map[string]any{"hostvars": map[string]any{label: host}})) > 0 || tr.policy.IsSensitiveKey(alias)
		}
	}
	return snapshot
}
