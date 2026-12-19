package plugins

import (
	"context"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestServiceWriteOutcome(t *testing.T) {
	var none plugin.WriteOutcome
	applied, unknown := plugin.WriteOutcome{Applied: true}, plugin.WriteOutcome{Unconfirmed: true}
	both := plugin.WriteOutcome{Applied: true, Unconfirmed: true}
	ctx := t.Context()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	restart := map[string]any{"name": "demo", "state": "restarted"}
	started := map[string]any{"name": "demo", "state": "started"}
	for _, p := range []plugin.WriteAwarePlugin{&ServicePlugin{}, &SystemdPlugin{}} {
		t.Run(p.Name(), func(t *testing.T) {
			checkMutation(t, ctx, p, map[string]any{"state": "invalid"}, plugin.StatusFailed, none)
			checkMutation(t, ctx, p, started, plugin.StatusFailed, none, remoteStep{"is-active", "", 127})
			checkMutation(t, ctx, p, started, plugin.StatusOk, none, remoteStep{"is-active", "active", 0})
			checkMutation(t, canceled, p, restart, plugin.StatusFailed, none)
			preview := plugin.StatusChanged
			if p.Name() == "systemd" {
				preview = plugin.StatusSkipped
			}
			checkMutation(t, withCheckMode(ctx, true), p, restart, preview, none)
			checkMutation(t, ctx, p, restart, plugin.StatusChanged, applied, remoteStep{"systemctl restart", "", 0})
			for _, code := range []int{1, -1} {
				checkMutation(t, ctx, p, restart, plugin.StatusFailed, unknown, remoteStep{"systemctl restart", "", code})
			}
		})
	}
	p := &SystemdPlugin{}
	reload := map[string]any{"daemon_reload": true}
	reloaded := remoteStep{"daemon-reload", "", 0}
	checkMutation(t, canceled, p, reload, plugin.StatusFailed, none)
	checkMutation(t, ctx, p, reload, plugin.StatusChanged, applied, reloaded)
	checkMutation(t, ctx, p, reload, plugin.StatusFailed, unknown, remoteStep{"daemon-reload", "", -1})
	args := map[string]any{"name": "demo", "state": "started", "enabled": true, "daemon_reload": true}
	checkMutation(t, ctx, p, args, plugin.StatusFailed, applied, reloaded, remoteStep{"is-active", "", 1})
	inactive, disabled := remoteStep{"is-active", "inactive", 3}, remoteStep{"is-enabled", "disabled", 1}
	start := remoteStep{"systemctl start", "", 0}
	for _, code := range []int{1, -1} {
		checkMutation(t, ctx, p, args, plugin.StatusFailed, both, reloaded, inactive, disabled, start, remoteStep{"systemctl enable", "", code})
	}
	checkMutation(t, ctx, p, args, plugin.StatusChanged, applied, reloaded, inactive, disabled, start, remoteStep{"systemctl enable", "", 0})
	args["daemon_reload"] = false
	checkMutation(t, ctx, p, args, plugin.StatusFailed, unknown, inactive, disabled, remoteStep{"systemctl start", "", -1})
}
