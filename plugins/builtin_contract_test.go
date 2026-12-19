package plugins

import (
	"maps"
	"slices"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

type builtinPluginContract struct {
	localMode    bool
	checkMode    bool
	writeAware   bool
	invalidArgs  map[string]any
	renderedOnly bool // true 表示仅要求渲染后 ValidateRendered 拒绝，静态 Validate 允许包含模板占位符
}

// builtinPluginContracts 显式声明全部内置插件的能力与至少一个非法参数用例。
// 新增或移除内置插件时须同步更新本表，确保注册表与契约双向一致。
var builtinPluginContracts = map[string]builtinPluginContract{
	"apt": {
		checkMode:   true,
		writeAware:  true,
		invalidArgs: map[string]any{"name": "nginx", "state": "invalid"},
	},
	"assert": {
		localMode:   true,
		checkMode:   true,
		invalidArgs: map[string]any{},
	},
	"async_status": {
		checkMode:    true,
		invalidArgs:  map[string]any{"jid": "{{ job_id }}"},
		renderedOnly: true,
	},
	"cron": {
		checkMode:   true,
		writeAware:  true,
		invalidArgs: map[string]any{"name": "job", "state": "invalid"},
	},
	"debug": {
		localMode:   true,
		checkMode:   true,
		invalidArgs: map[string]any{"msg": 5},
	},
	"dnf": {
		checkMode:   true,
		writeAware:  true,
		invalidArgs: map[string]any{"name": "nginx", "state": "invalid"},
	},
	"docker": {
		writeAware:  true,
		invalidArgs: map[string]any{"name": "app", "state": "invalid"},
	},
	"expect": {
		writeAware: true,
		invalidArgs: map[string]any{
			"command": "echo hi",
			"expect_pairs": []any{
				map[string]any{"prompt": "[", "answer": "ok"},
			},
		},
	},
	"fail": {
		localMode:   true,
		checkMode:   true,
		invalidArgs: map[string]any{"when": false},
	},
	"file": {
		localMode:   true,
		checkMode:   true,
		writeAware:  true,
		invalidArgs: map[string]any{"path": "/tmp/contract", "state": "invalid"},
	},
	"get_url": {
		localMode:   true,
		checkMode:   true,
		writeAware:  true,
		invalidArgs: map[string]any{"url": "ftp://example.invalid/file", "dest": "/tmp/contract"},
	},
	"git": {
		writeAware:  true,
		invalidArgs: map[string]any{"repo": "https://example.invalid/repo.git"},
	},
	"http": {
		localMode:   true,
		checkMode:   true,
		writeAware:  true,
		invalidArgs: map[string]any{"url": "https://example.invalid", "timeout": 2.5},
	},
	"lineinfile": {
		localMode:   true,
		checkMode:   true,
		writeAware:  true,
		invalidArgs: map[string]any{"path": "/tmp/contract", "state": "invalid"},
	},
	"podman": {
		writeAware:  true,
		invalidArgs: map[string]any{"name": "app", "state": "invalid"},
	},
	"service": {
		checkMode:   true,
		writeAware:  true,
		invalidArgs: map[string]any{"name": "nginx", "state": "invalid"},
	},
	"set_fact": {
		localMode:    true,
		checkMode:    true,
		invalidArgs:  map[string]any{"fact_key": "value", "cacheable": "{{ flag }}"},
		renderedOnly: true,
	},
	"setup": {
		localMode:   true,
		checkMode:   true,
		invalidArgs: map[string]any{"unexpected": "value"},
	},
	"shell": {
		localMode:  true,
		writeAware: true,
		invalidArgs: map[string]any{
			"command": "echo hi",
			"expect_pairs": []any{
				map[string]any{"prompt": "[", "answer": "ok"},
			},
		},
	},
	"stat": {
		localMode:   true,
		checkMode:   true,
		invalidArgs: map[string]any{},
	},
	"systemd": {
		writeAware:  true,
		invalidArgs: map[string]any{"name": "nginx", "state": "invalid"},
	},
	"template": {
		localMode:   true,
		checkMode:   true,
		writeAware:  true,
		invalidArgs: map[string]any{"src": "a.tmpl", "dest": "/tmp/contract", "engine": "invalid"},
	},
	"transfer_file": {
		checkMode:   true,
		writeAware:  true,
		invalidArgs: map[string]any{"local_path": "a", "remote_path": "/tmp/contract", "direction": "invalid"},
	},
	"unarchive": {
		localMode:   true,
		checkMode:   true,
		writeAware:  true,
		invalidArgs: map[string]any{"src": "a.tar.gz", "dest": "/tmp/contract", "remote_src": "notabool"},
	},
	"user": {
		writeAware:  true,
		invalidArgs: map[string]any{"name": "alice", "state": "invalid"},
	},
	"wait_for": {
		localMode:   true,
		checkMode:   true,
		invalidArgs: map[string]any{"port": 0},
	},
	"yum": {
		checkMode:   true,
		writeAware:  true,
		invalidArgs: map[string]any{"name": "nginx", "state": "invalid"},
	},
}

func TestBuiltinContractRegistryMatch(t *testing.T) {
	registered := plugin.Names()
	expected := slices.Sorted(maps.Keys(builtinPluginContracts))
	slices.Sort(registered)
	if !slices.Equal(registered, expected) {
		t.Fatalf("built-in plugin registry mismatch:\n got: %v\nwant: %v", registered, expected)
	}
}

func TestBuiltinContractCapabilitiesAndValidation(t *testing.T) {
	for _, name := range slices.Sorted(maps.Keys(builtinPluginContracts)) {
		contract := builtinPluginContracts[name]
		t.Run(name, func(t *testing.T) {
			p, ok := plugin.GetPlugin(name)
			if !ok {
				t.Fatalf("plugin %q not found in registry", name)
			}

			if got := plugin.SupportsLocalMode(p); got != contract.localMode {
				t.Errorf("%s SupportsLocalMode() = %v, want %v", name, got, contract.localMode)
			}
			if got := plugin.SupportsCheckMode(p); got != contract.checkMode {
				t.Errorf("%s SupportsCheckMode() = %v, want %v", name, got, contract.checkMode)
			}
			if _, got := p.(plugin.WriteAwarePlugin); got != contract.writeAware {
				t.Errorf("%s implements plugin.WriteAwarePlugin = %v, want %v", name, got, contract.writeAware)
			}

			rv, ok := p.(plugin.RenderedValidator)
			if !ok {
				t.Fatalf("%s must implement plugin.RenderedValidator", name)
			}
			if err := p.Validate(contract.invalidArgs); (err == nil) != contract.renderedOnly {
				t.Errorf("%s static validation returned %v, expected template deferral=%v", name, err, contract.renderedOnly)
			}
			if err := rv.ValidateRendered(contract.invalidArgs); err == nil {
				t.Errorf("%s accepted invalid rendered arguments", name)
			}
		})
	}
}
