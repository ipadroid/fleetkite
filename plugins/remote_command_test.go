package plugins

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

// Script replies in dispatch order. Assert the command count as well as
// the result so that an extra probe or duplicate mutation fails the test.
type remoteStep struct {
	command, output string
	exit            int
}

func scriptedRemote(t *testing.T, steps ...remoteStep) plugin.ServerConnection {
	t.Helper()
	var index atomic.Int32
	conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
		i := int(index.Add(1)) - 1
		if i >= len(steps) || !strings.Contains(cmd, steps[i].command) {
			t.Errorf("unexpected SSH command at step %d", i+1)
			return "", "", 127
		}
		return steps[i].output, "", steps[i].exit
	})
	t.Cleanup(func() {
		if got := int(index.Load()); got != len(steps) {
			t.Errorf("ran %d commands, want %d", got, len(steps))
		}
	})
	return conn
}

func checkMutation(t *testing.T, ctx context.Context, p plugin.WriteAwarePlugin, args map[string]any, status string, want plugin.WriteOutcome, steps ...remoteStep) {
	t.Helper()
	result, writes, err := p.ExecuteWithWriteOutcome(ctx, scriptedRemote(t, steps...), args)
	if result.Status != status || (err != nil) != (status == plugin.StatusFailed) || writes != want {
		t.Fatalf("%s status=%q writes=%+v err=%v, want %q %+v", p.Name(), result.Status, writes, err, status, want)
	}
	if strings.Contains(fmt.Sprint(err, result), "fixture-credential") {
		t.Error("credential in diagnostic or result")
	}
	// Legacy callers still receive the same result and error.
	old, oldErr := p.Execute(ctx, scriptedRemote(t, steps...), args)
	if old.Status != result.Status || old.Msg != result.Msg || fmt.Sprint(oldErr) != fmt.Sprint(err) {
		t.Errorf("Execute differs from ExecuteWithWriteOutcome for %s", p.Name())
	}
}
