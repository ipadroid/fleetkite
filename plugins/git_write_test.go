package plugins

import (
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestGitPluginWriteOutcome(t *testing.T) {
	const repo = "https://fixture-credential@example.invalid/demo.git"
	ctx, p := t.Context(), &GitPlugin{}
	args := map[string]any{"repo": repo, "dest": "/opt/app"}
	var none plugin.WriteOutcome
	applied, unknown := plugin.WriteOutcome{Applied: true}, plugin.WriteOutcome{Unconfirmed: true}
	both := plugin.WriteOutcome{Applied: true, Unconfirmed: true}
	missing, existing := remoteStep{"test -d", "", 1}, remoteStep{"test -d", "exists", 0}
	origin := remoteStep{"git remote get-url", repo, 0}
	clone, fetch := remoteStep{"git clone", "", 0}, remoteStep{"git fetch", "", 0}
	branch, target := remoteStep{"git symbolic-ref", "main", 0}, remoteStep{"git rev-parse --verify", "new", 0}
	current, old := remoteStep{"git rev-parse HEAD", "new", 0}, remoteStep{"git rev-parse HEAD", "old", 0}
	clean := remoteStep{"git status --porcelain", "", 0}

	checkMutation(t, withCheckMode(ctx, true), p, args, plugin.StatusSkipped, none)
	checkMutation(t, ctx, p, map[string]any{"repo": repo}, plugin.StatusFailed, none)
	checkMutation(t, ctx, p, args, plugin.StatusFailed, none, remoteStep{"test -d", repo, 2})
	checkMutation(t, ctx, p, args, plugin.StatusFailed, none, existing, remoteStep{"git remote get-url", "other", 0})
	checkMutation(t, ctx, p, args, plugin.StatusFailed, unknown, missing, remoteStep{"git clone", repo, -1})
	checkMutation(t, ctx, p, args, plugin.StatusFailed, unknown, existing, origin, remoteStep{"git fetch", repo, -1})
	checkMutation(t, ctx, p, args, plugin.StatusChanged, applied, missing, clone, branch, target, current)
	checkMutation(t, ctx, p, args, plugin.StatusOk, applied, existing, origin, fetch, branch, target, current)
	checkMutation(t, ctx, p, args, plugin.StatusFailed, applied, missing, clone, branch, remoteStep{"git rev-parse", repo, 1})
	checkMutation(t, ctx, p, args, plugin.StatusFailed, applied, existing, origin, fetch, branch, target, old, remoteStep{"git status", "dirty", 0})
	checkMutation(t, ctx, p, args, plugin.StatusChanged, applied, existing, origin, fetch, branch, target, old, clean, remoteStep{"git checkout --detach", "", 0})
	for _, code := range []int{1, -1} {
		checkMutation(t, ctx, p, args, plugin.StatusFailed, both, existing, origin, fetch, branch, target, old, clean, remoteStep{"git checkout --detach", repo, code})
	}
}

func TestGitPluginArgumentValidation(t *testing.T) {
	const (
		repo   = "https://fixture-credential@example.invalid/demo.git"
		dest   = "/opt/app"
		secret = "secret-sentinel"
	)
	ctx, p := t.Context(), &GitPlugin{}
	var none plugin.WriteOutcome

	// 缺省 version 应默认为 HEAD，force 默认为 false。
	opts, err := parseGitOptions(map[string]any{"repo": repo, "dest": dest}, false)
	if err != nil {
		t.Fatalf("parseGitOptions valid minimal args error = %v", err)
	}
	if opts.version != "HEAD" || opts.force {
		t.Fatalf("parseGitOptions defaults = {version:%q force:%v}, want {HEAD false}", opts.version, opts.force)
	}

	// 合法参数组合在 Validate 与 ValidateRendered 均应通过。
	for _, args := range []map[string]any{
		{"repo": repo, "dest": dest},
		{"repo": repo, "dest": dest, "version": "main", "force": true},
		{"repo": repo, "dest": dest, "version": "v1.0.0", "force": "yes"},
		{"repo": repo, "dest": dest, "version": "v1.0.0", "force": "0"},
		{"repo": repo, "dest": dest, "version": "v1.0.0", "force": "FALSE"},
	} {
		if err := p.Validate(args); err != nil {
			t.Errorf("Validate(%v) unexpected error: %v", args, err)
		}
		if err := p.ValidateRendered(args); err != nil {
			t.Errorf("ValidateRendered(%v) unexpected error: %v", args, err)
		}
	}

	// force 未解析模板仅在 Validate 阶段允许，ValidateRendered 与执行阶段必须拒绝且零 I/O。
	templatedForce := map[string]any{"repo": repo, "dest": dest, "force": "{{ " + secret + " }}"}
	if err := p.Validate(templatedForce); err != nil {
		t.Fatalf("Validate templated force unexpected error: %v", err)
	}
	for _, runCtx := range []struct {
		name string
		err  error
	}{
		{"ValidateRendered", p.ValidateRendered(templatedForce)},
	} {
		if runCtx.err == nil {
			t.Fatalf("%s accepted unresolved force template", runCtx.name)
		}
		if !strings.Contains(runCtx.err.Error(), "force") || strings.Contains(runCtx.err.Error(), secret) {
			t.Errorf("%s error = %q, want field 'force' without echoing secret", runCtx.name, runCtx.err)
		}
	}
	res, writes, execErr := p.ExecuteWithWriteOutcome(ctx, scriptedRemote(t), templatedForce)
	if res.Status != plugin.StatusFailed || writes != none || execErr == nil {
		t.Fatalf("Execute templated force = (%q, %+v, %v), want failed with zero writes", res.Status, writes, execErr)
	}
	if !strings.Contains(execErr.Error(), "force") || strings.Contains(execErr.Error(), secret) {
		t.Errorf("Execute error = %q, want field 'force' without echoing secret", execErr)
	}

	// 必填、null、错类型校验：错误信息须包含字段名且不回显值，执行阶段零 I/O。
	cases := []struct {
		name  string
		args  map[string]any
		field string
	}{
		{"nil args", nil, "repo"},
		{"repo missing", map[string]any{"dest": dest}, "repo"},
		{"repo empty", map[string]any{"repo": "", "dest": dest}, "repo"},
		{"repo null", map[string]any{"repo": nil, "dest": dest}, "repo"},
		{"repo wrong type", map[string]any{"repo": 123, "dest": dest}, "repo"},
		{"dest missing", map[string]any{"repo": repo}, "dest"},
		{"dest empty", map[string]any{"repo": repo, "dest": ""}, "dest"},
		{"dest null", map[string]any{"repo": repo, "dest": nil}, "dest"},
		{"dest wrong type", map[string]any{"repo": repo, "dest": true}, "dest"},
		{"version null", map[string]any{"repo": repo, "dest": dest, "version": nil}, "version"},
		{"version wrong type", map[string]any{"repo": repo, "dest": dest, "version": 42}, "version"},
		{"version slice", map[string]any{"repo": repo, "dest": dest, "version": []string{secret}}, "version"},
		{"force null", map[string]any{"repo": repo, "dest": dest, "force": nil}, "force"},
		{"force int", map[string]any{"repo": repo, "dest": dest, "force": 1}, "force"},
		{"force invalid string", map[string]any{"repo": repo, "dest": dest, "force": secret}, "force"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, check := range []struct {
				stage string
				err   error
			}{
				{"Validate", p.Validate(tc.args)},
				{"ValidateRendered", p.ValidateRendered(tc.args)},
			} {
				if check.err == nil {
					t.Fatalf("%s expected error for field %q", check.stage, tc.field)
				}
				if !strings.Contains(check.err.Error(), tc.field) {
					t.Errorf("%s error = %q, want field name %q", check.stage, check.err, tc.field)
				}
				if strings.Contains(check.err.Error(), secret) || strings.Contains(check.err.Error(), "fixture-credential") {
					t.Errorf("%s error leaked value: %q", check.stage, check.err)
				}
			}
			// 执行阶段应零 I/O 失败返回，错误包含字段名且不回显值。
			checkMutation(t, ctx, p, tc.args, plugin.StatusFailed, none)
			_, _, execErr := p.ExecuteWithWriteOutcome(ctx, scriptedRemote(t), tc.args)
			if execErr == nil || !strings.Contains(execErr.Error(), tc.field) || strings.Contains(execErr.Error(), secret) {
				t.Errorf("ExecuteWithWriteOutcome error = %v, want field %q without value", execErr, tc.field)
			}
		})
	}
}
