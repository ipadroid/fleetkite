package plugin

import "strings"

// ActionVariablesForArgs 根据传入的参数与字段按需加载 hostvars。
// 当所有 hostvars 引用均为字面量主机路径模板时，仅通过快照 Lookup 读取去重后的主机子集；
// 动态引用、混合表达式、不确定类型或已激活（eager / 已加载）快照会回退到完整 hostvars。
// 显式覆盖的 hostvars 绑定始终保留并参与敏感值扫描。
// 第三个返回值表示此次读取只包含主机子集，供 debug 二次取值时判断。
func (vs *VariableStore) ActionVariablesForArgs(debug bool, inputs ...any) (map[string]any, LoggingVariables, bool) {
	includeHostVars, hosts := collectHostVarsPlan(inputs...)
	// Use the same binding for the plan and read. An eager replacement
	// must never lose the full scan, even during a concurrent override.
	vs.mu.RLock()
	defer vs.mu.RUnlock()
	if len(hosts) > 0 {
		binding, ok := vs.vars["hostvars"].(*deferredHostVars)
		if !ok || binding.snapshot == nil || binding.loaded.Load() {
			hosts = nil
		}
	}
	values, logging := vs.actionVariablesLocked(includeHostVars, debug, hosts)
	return values, logging, len(hosts) > 0
}

type hostNames struct {
	hosts []string
	seen  map[string]struct{}
}

func (c *hostNames) add(host string) {
	if len(c.hosts) == 0 {
		c.hosts = []string{host}
		return
	}
	if len(c.hosts) == 1 && c.hosts[0] == host {
		return
	}
	if c.seen == nil {
		c.seen = make(map[string]struct{}, 4)
		c.seen[c.hosts[0]] = struct{}{}
	}
	if _, ok := c.seen[host]; ok {
		return
	}
	c.seen[host] = struct{}{}
	c.hosts = append(c.hosts, host)
}

type hostVarsCollector struct {
	hostNames
	include     bool
	fallbackAll bool
}

func collectHostVarsPlan(inputs ...any) (bool, []string) {
	var c hostVarsCollector
	for _, input := range inputs {
		c.scan(input)
		if c.fallbackAll {
			return true, nil
		}
	}
	if !c.include {
		return false, nil
	}
	return true, c.hosts
}

func (c *hostVarsCollector) scan(value any) {
	if c.fallbackAll || value == nil {
		return
	}
	switch v := value.(type) {
	case string:
		c.scanString(v)
	case map[string]any:
		for _, item := range v {
			c.scan(item)
			if c.fallbackAll {
				return
			}
		}
	case map[string]string:
		for _, item := range v {
			c.scanString(item)
			if c.fallbackAll {
				return
			}
		}
	case []any:
		for _, item := range v {
			c.scan(item)
			if c.fallbackAll {
				return
			}
		}
	case []string:
		for _, item := range v {
			c.scanString(item)
			if c.fallbackAll {
				return
			}
		}
	case []map[string]any:
		for _, item := range v {
			c.scan(item)
			if c.fallbackAll {
				return
			}
		}
	case bool,
		int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64, uintptr,
		float32, float64:
		return
	default:
		// 未知类型无法静态证明不包含动态 hostvars 引用，回退到完整快照。
		c.include = true
		c.fallbackAll = true
	}
}

func (c *hostVarsCollector) scanString(s string) {
	if !strings.Contains(s, "hostvars") {
		return
	}
	c.include = true
	hosts := templateHosts(s)
	if len(hosts) == 0 {
		c.fallbackAll = true
		return
	}
	for _, host := range hosts {
		c.add(host)
	}
}
