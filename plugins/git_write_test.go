package plugins

import (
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
