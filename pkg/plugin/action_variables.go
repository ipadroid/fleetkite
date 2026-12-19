package plugin

import "strings"

// ActionVariablesForArgs 根据传入的参数与字段按需加载 hostvars。
// 当所有 hostvars 引用均为字面量主机路径模板时，仅通过快照 Lookup 读取去重后的主机子集；
// 动态引用、混合表达式、不确定类型或已激活（eager / 已加载）快照会回退到完整 hostvars。
// 显式覆盖的 hostvars 绑定始终保留并参与敏感值扫描。
func (vs *VariableStore) ActionVariablesForArgs(debug bool, inputs ...any) (map[string]any, LoggingVariables) {
	includeHostVars, hosts := collectHostVarsPlan(inputs...)
	if len(hosts) > 0 && vs.hostVarsLoaded() {
		// 已激活快照（eager 或历史 loader 已触发）须保留完整 hostvars，以维持敏感值扫描语义。
		hosts = nil
	}
	return vs.actionVariables(includeHostVars, debug, hosts)
}

// HostVarsPlanIsSubset 判断给定参数在当前 VariableStore 上是否会按子集加载 hostvars。
// 未引用 hostvars、需要回退完整快照、显式覆盖、legacy loader 或快照已激活时均返回 false。
func (vs *VariableStore) HostVarsPlanIsSubset(inputs ...any) bool {
	includeHostVars, hosts := collectHostVarsPlan(inputs...)
	if !includeHostVars || len(hosts) == 0 {
		return false
	}
	return vs.hasDeferredUnloadedHostVars()
}

func (vs *VariableStore) hostVarsLoaded() bool {
	vs.mu.RLock()
	defer vs.mu.RUnlock()
	binding, ok := vs.vars["hostvars"].(*deferredHostVars)
	return ok && binding.loaded.Load()
}

func (vs *VariableStore) hasDeferredUnloadedHostVars() bool {
	vs.mu.RLock()
	defer vs.mu.RUnlock()
	binding, ok := vs.vars["hostvars"].(*deferredHostVars)
	return ok && binding.snapshot != nil && !binding.loaded.Load()
}

type hostVarsCollector struct {
	include     bool
	fallbackAll bool
	hosts       []string
	seen        map[string]struct{}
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
		c.addHost(host)
	}
}

func (c *hostVarsCollector) addHost(host string) {
	if c.seen == nil {
		c.seen = make(map[string]struct{}, 4)
	}
	if _, exists := c.seen[host]; exists {
		return
	}
	c.seen[host] = struct{}{}
	c.hosts = append(c.hosts, host)
}
