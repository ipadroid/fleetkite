package plugins

import (
	"context"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestGitPluginWriteOutcome(t *testing.T) {
	const (
		secretToken = "secret-token-12345"
		repoURL     = "https://user:" + secretToken + "@example.com/org/repo.git"
		dest        = "/opt/app"
		oldRev      = "1111111111111111111111111111111111111111"
		newRev      = "2222222222222222222222222222222222222222"
	)

	var _ plugin.WriteAwarePlugin = (*GitPlugin)(nil)
	p := &GitPlugin{}
	baseArgs := map[string]any{
		"repo": repoURL,
		"dest": dest,
	}

	assertNoSecret := func(t *testing.T, err error) {
		t.Helper()
		if err != nil && strings.Contains(err.Error(), secretToken) {
			t.Fatalf("error leaked repository credential: %v", err)
		}
	}

	t.Run("check mode skips without writes", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			return "", "", 0
		})
		ctx := context.WithValue(context.Background(), plugin.ContextKeyCheckMode, true)
		res, outcome, err := p.ExecuteWithWriteOutcome(ctx, conn, baseArgs)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Status != plugin.StatusSkipped {
			t.Fatalf("expected skipped, got %s", res.Status)
		}
		if outcome != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero outcome, got %+v", outcome)
		}
		if len(*cmds) != 0 {
			t.Fatalf("expected no remote commands, got %v", *cmds)
		}
	})

	t.Run("missing args fails without writes", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			return "", "", 0
		})
		res, outcome, err := p.ExecuteWithWriteOutcome(context.Background(), conn, map[string]any{"repo": repoURL})
		if err == nil {
			t.Fatal("expected error for missing dest")
		}
		assertNoSecret(t, err)
		if res.Status != plugin.StatusFailed {
			t.Fatalf("expected failed, got %s", res.Status)
		}
		if outcome != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero outcome, got %+v", outcome)
		}
		if len(*cmds) != 0 {
			t.Fatalf("expected no remote commands, got %v", *cmds)
		}
	})

	t.Run("probe failure has no writes", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			return "", "permission denied", 2
		})
		res, outcome, err := p.ExecuteWithWriteOutcome(context.Background(), conn, baseArgs)
		if err == nil {
			t.Fatal("expected probe error")
		}
		assertNoSecret(t, err)
		if res.Status != plugin.StatusFailed {
			t.Fatalf("expected failed, got %s", res.Status)
		}
		if outcome != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero outcome, got %+v", outcome)
		}
		if len(*cmds) != 1 || !strings.Contains((*cmds)[0], "test -d") {
			t.Fatalf("unexpected commands: %v", *cmds)
		}
	})

	t.Run("origin mismatch fails without writes", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			switch {
			case strings.Contains(cmd, "test -d"):
				return "exists\n", "", 0
			case strings.Contains(cmd, "git remote get-url origin"):
				return "https://example.com/other/repo.git\n", "", 0
			default:
				return "", "unexpected command", 1
			}
		})
		res, outcome, err := p.ExecuteWithWriteOutcome(context.Background(), conn, baseArgs)
		if err == nil {
			t.Fatal("expected origin mismatch error")
		}
		assertNoSecret(t, err)
		if res.Status != plugin.StatusFailed {
			t.Fatalf("expected failed, got %s", res.Status)
		}
		if outcome != (plugin.WriteOutcome{}) {
			t.Fatalf("expected zero outcome, got %+v", outcome)
		}
		if len(*cmds) != 2 {
			t.Fatalf("expected only probe and origin query, got %v", *cmds)
		}
	})

	t.Run("clone success reports applied", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			switch {
			case strings.Contains(cmd, "test -d"):
				return "", "", 1
			case strings.Contains(cmd, "git clone"):
				return "", "", 0
			case strings.Contains(cmd, "git symbolic-ref"):
				return "main\n", "", 0
			case strings.Contains(cmd, "git rev-parse --verify"):
				return newRev + "\n", "", 0
			case strings.Contains(cmd, "git rev-parse HEAD"):
				return newRev + "\n", "", 0
			default:
				return "", "unexpected command: " + cmd, 1
			}
		})
		res, outcome, err := p.ExecuteWithWriteOutcome(context.Background(), conn, baseArgs)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Status != plugin.StatusChanged {
			t.Fatalf("expected changed, got %s", res.Status)
		}
		want := plugin.WriteOutcome{Applied: true}
		if outcome != want {
			t.Fatalf("expected outcome %+v, got %+v", want, outcome)
		}
		if len(*cmds) != 5 || !strings.Contains((*cmds)[1], "git clone") {
			t.Fatalf("unexpected command order: %v", *cmds)
		}
	})

	t.Run("fetch success counts as applied even when result is ok", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			switch {
			case strings.Contains(cmd, "test -d"):
				return "exists\n", "", 0
			case strings.Contains(cmd, "git remote get-url origin"):
				return repoURL + "\n", "", 0
			case strings.Contains(cmd, "git fetch"):
				return "", "", 0
			case strings.Contains(cmd, "git symbolic-ref"):
				return "main\n", "", 0
			case strings.Contains(cmd, "git rev-parse --verify"):
				return oldRev + "\n", "", 0
			case strings.Contains(cmd, "git rev-parse HEAD"):
				return oldRev + "\n", "", 0
			default:
				return "", "unexpected command: " + cmd, 1
			}
		})
		res, outcome, err := p.ExecuteWithWriteOutcome(context.Background(), conn, baseArgs)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Status != plugin.StatusOk {
			t.Fatalf("expected ok, got %s", res.Status)
		}
		want := plugin.WriteOutcome{Applied: true}
		if outcome != want {
			t.Fatalf("expected outcome %+v, got %+v", want, outcome)
		}
		if len(*cmds) != 6 || !strings.Contains((*cmds)[2], "git fetch") {
			t.Fatalf("unexpected command order: %v", *cmds)
		}
	})

	t.Run("fetch and checkout success reports applied", func(t *testing.T) {
		conn, cmds := newMockSSHServer(t, func(cmd string) (string, string, int) {
			switch {
			case strings.Contains(cmd, "test -d"):
				return "exists\n", "", 0
			case strings.Contains(cmd, "git remote get-url origin"):
				return repoURL + "\n", "", 0
			case strings.Contains(cmd, "git fetch"):
				return "", "", 0
			case strings.Contains(cmd, "git symbolic-ref"):
				return "main\n", "", 0
			case strings.Contains(cmd, "git rev-parse --verify"):
				return newRev + "\n", "", 0
			case strings.Contains(cmd, "git rev-parse HEAD"):
				return oldRev + "\n", "", 0
			case strings.Contains(cmd, "git status --porcelain"):
				return "", "", 0
			case strings.Contains(cmd, "git checkout"):
				return "", "", 0
			default:
				return "", "unexpected command: " + cmd, 1
			}
		})
		res, outcome, err := p.ExecuteWithWriteOutcome(context.Background(), conn, baseArgs)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Status != plugin.StatusChanged {
			t.Fatalf("expected changed, got %s", res.Status)
		}
		if res.Msg != "repository updated to "+newRev {
			t.Fatalf("unexpected message: %q", res.Msg)
		}
		want := plugin.WriteOutcome{Applied: true}
		if outcome != want {
			t.Fatalf("expected outcome %+v, got %+v", want, outcome)
		}
		if len(*cmds) != 8 || !strings.Contains((*cmds)[2], "git fetch") || !strings.Contains((*cmds)[7], "git checkout") {
			t.Fatalf("unexpected command order: %v", *cmds)
		}
	})

	t.Run("clone applied then rev-parse fails retains applied", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			switch {
			case strings.Contains(cmd, "test -d"):
				return "", "", 1
			case strings.Contains(cmd, "git clone"):
				return "", "", 0
			case strings.Contains(cmd, "git symbolic-ref"):
				return "main\n", "", 0
			case strings.Contains(cmd, "git rev-parse --verify"):
				return "", "not a valid object", 128
			default:
				return "", "unexpected command: " + cmd, 1
			}
		})
		res, outcome, err := p.ExecuteWithWriteOutcome(context.Background(), conn, baseArgs)
		if err == nil {
			t.Fatal("expected rev-parse error")
		}
		assertNoSecret(t, err)
		if res.Status != plugin.StatusFailed {
			t.Fatalf("expected failed, got %s", res.Status)
		}
		want := plugin.WriteOutcome{Applied: true}
		if outcome != want {
			t.Fatalf("expected outcome %+v, got %+v", want, outcome)
		}
	})

	t.Run("fetch applied then dirty status fails retains applied", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			switch {
			case strings.Contains(cmd, "test -d"):
				return "exists\n", "", 0
			case strings.Contains(cmd, "git remote get-url origin"):
				return repoURL + "\n", "", 0
			case strings.Contains(cmd, "git fetch"):
				return "", "", 0
			case strings.Contains(cmd, "git symbolic-ref"):
				return "main\n", "", 0
			case strings.Contains(cmd, "git rev-parse --verify"):
				return newRev + "\n", "", 0
			case strings.Contains(cmd, "git rev-parse HEAD"):
				return oldRev + "\n", "", 0
			case strings.Contains(cmd, "git status --porcelain"):
				return " M file.txt\n", "", 0
			default:
				return "", "unexpected command: " + cmd, 1
			}
		})
		res, outcome, err := p.ExecuteWithWriteOutcome(context.Background(), conn, baseArgs)
		if err == nil {
			t.Fatal("expected local modifications error")
		}
		assertNoSecret(t, err)
		if res.Status != plugin.StatusFailed {
			t.Fatalf("expected failed, got %s", res.Status)
		}
		want := plugin.WriteOutcome{Applied: true}
		if outcome != want {
			t.Fatalf("expected outcome %+v, got %+v", want, outcome)
		}
	})

	t.Run("fetch applied then checkout fails sets both flags", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			switch {
			case strings.Contains(cmd, "test -d"):
				return "exists\n", "", 0
			case strings.Contains(cmd, "git remote get-url origin"):
				return repoURL + "\n", "", 0
			case strings.Contains(cmd, "git fetch"):
				return "", "", 0
			case strings.Contains(cmd, "git symbolic-ref"):
				return "main\n", "", 0
			case strings.Contains(cmd, "git rev-parse --verify"):
				return newRev + "\n", "", 0
			case strings.Contains(cmd, "git rev-parse HEAD"):
				return oldRev + "\n", "", 0
			case strings.Contains(cmd, "git status --porcelain"):
				return "", "", 0
			case strings.Contains(cmd, "git checkout"):
				return "", "checkout conflict", 1
			default:
				return "", "unexpected command: " + cmd, 1
			}
		})
		res, outcome, err := p.ExecuteWithWriteOutcome(context.Background(), conn, baseArgs)
		if err == nil {
			t.Fatal("expected checkout error")
		}
		assertNoSecret(t, err)
		if res.Status != plugin.StatusFailed {
			t.Fatalf("expected failed, got %s", res.Status)
		}
		want := plugin.WriteOutcome{Applied: true, Unconfirmed: true}
		if outcome != want {
			t.Fatalf("expected outcome %+v, got %+v", want, outcome)
		}
	})

	t.Run("fetch applied then checkout lost reply sets both flags", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			switch {
			case strings.Contains(cmd, "test -d"):
				return "exists\n", "", 0
			case strings.Contains(cmd, "git remote get-url origin"):
				return repoURL + "\n", "", 0
			case strings.Contains(cmd, "git fetch"):
				return "", "", 0
			case strings.Contains(cmd, "git symbolic-ref"):
				return "main\n", "", 0
			case strings.Contains(cmd, "git rev-parse --verify"):
				return newRev + "\n", "", 0
			case strings.Contains(cmd, "git rev-parse HEAD"):
				return oldRev + "\n", "", 0
			case strings.Contains(cmd, "git status --porcelain"):
				return "", "", 0
			case strings.Contains(cmd, "git checkout"):
				return "", "", -1
			default:
				return "", "unexpected command: " + cmd, 1
			}
		})
		res, outcome, err := p.ExecuteWithWriteOutcome(context.Background(), conn, baseArgs)
		if err == nil {
			t.Fatal("expected missing exit status error")
		}
		assertNoSecret(t, err)
		if res.Status != plugin.StatusFailed {
			t.Fatalf("expected failed, got %s", res.Status)
		}
		want := plugin.WriteOutcome{Applied: true, Unconfirmed: true}
		if outcome != want {
			t.Fatalf("expected outcome %+v, got %+v", want, outcome)
		}
	})

	t.Run("clone lost reply sets unconfirmed without leaking credential", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			switch {
			case strings.Contains(cmd, "test -d"):
				return "", "", 1
			case strings.Contains(cmd, "git clone"):
				return "", "", -1
			default:
				return "", "unexpected command: " + cmd, 1
			}
		})
		res, outcome, err := p.ExecuteWithWriteOutcome(context.Background(), conn, baseArgs)
		if err == nil {
			t.Fatal("expected missing exit status error")
		}
		assertNoSecret(t, err)
		if res.Status != plugin.StatusFailed {
			t.Fatalf("expected failed, got %s", res.Status)
		}
		want := plugin.WriteOutcome{Unconfirmed: true}
		if outcome != want {
			t.Fatalf("expected outcome %+v, got %+v", want, outcome)
		}
	})

	t.Run("fetch lost reply sets unconfirmed without leaking credential", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			switch {
			case strings.Contains(cmd, "test -d"):
				return "exists\n", "", 0
			case strings.Contains(cmd, "git remote get-url origin"):
				return repoURL + "\n", "", 0
			case strings.Contains(cmd, "git fetch"):
				return "", "", -1
			default:
				return "", "unexpected command: " + cmd, 1
			}
		})
		res, outcome, err := p.ExecuteWithWriteOutcome(context.Background(), conn, baseArgs)
		if err == nil {
			t.Fatal("expected missing exit status error")
		}
		assertNoSecret(t, err)
		if res.Status != plugin.StatusFailed {
			t.Fatalf("expected failed, got %s", res.Status)
		}
		want := plugin.WriteOutcome{Unconfirmed: true}
		if outcome != want {
			t.Fatalf("expected outcome %+v, got %+v", want, outcome)
		}
	})

	t.Run("execute wrapper matches result and error", func(t *testing.T) {
		conn, _ := newMockSSHServer(t, func(cmd string) (string, string, int) {
			switch {
			case strings.Contains(cmd, "test -d"):
				return "exists\n", "", 0
			case strings.Contains(cmd, "git remote get-url origin"):
				return repoURL + "\n", "", 0
			case strings.Contains(cmd, "git fetch"):
				return "", "", 0
			case strings.Contains(cmd, "git symbolic-ref"):
				return "main\n", "", 0
			case strings.Contains(cmd, "git rev-parse --verify"):
				return oldRev + "\n", "", 0
			case strings.Contains(cmd, "git rev-parse HEAD"):
				return oldRev + "\n", "", 0
			default:
				return "", "unexpected command: " + cmd, 1
			}
		})
		res, err := p.Execute(context.Background(), conn, baseArgs)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Status != plugin.StatusOk || res.Msg != "repository at target revision" {
			t.Fatalf("unexpected result: %+v", res)
		}
	})
}
