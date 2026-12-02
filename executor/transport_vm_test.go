package executor_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/executor"
	"github.com/ipadroid/fleetkite/logger"
	_ "github.com/ipadroid/fleetkite/plugins"
)

func TestTransportOrbStack(t *testing.T) {
	if os.Getenv("FLEETKITE_TEST_ORBSTACK") != "1" {
		t.Skip("set FLEETKITE_TEST_ORBSTACK=1 to run against the authorized OrbStack VMs")
	}
	currentUser, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"fleetkite-test-noble.orb.local", "fleetkite-test-rocky.orb.local"} {
		t.Run(host, func(t *testing.T) {
			ssh := func(command string) string {
				t.Helper()
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				out, err := exec.CommandContext(ctx, "ssh", "-o", "BatchMode=yes", host, command).CombinedOutput()
				if err != nil {
					t.Fatalf("%s: %v: %s", command, err, out)
				}
				return strings.TrimSpace(string(out))
			}
			dir := ssh("mktemp -d /tmp/fleetkite-transport.XXXXXXXX")
			t.Cleanup(func() { ssh("rm -rf -- " + dir) })
			yes, no := true, false
			cfg := &config.Config{Servers: []config.Server{{IP: host, User: currentUser.Username, Port: 22, KeyPath: filepath.Join(currentUser.HomeDir, ".ssh", "id_rsa")}}, Global: config.GlobalConfig{StrictHostKeyCheck: &yes}, GlobalVars: map[string]any{"method": "sudo", "run_user": "root", "literal": "value with 'quotes'"}}
			run := func(ctx context.Context, tasks ...config.Task) error {
				cfg.Plays = []config.Play{{Name: "vm transport", Hosts: "all", GatherFacts: &no, Tasks: tasks}}
				return executor.NewTaskRunner(cfg, 3*time.Second, logger.NewDiscardLogger(), 1, nil).RunWithContext(ctx)
			}
			shell := func(command string) config.Task {
				return config.Task{Name: "shell", Type: "shell", Args: map[string]any{"command": command}}
			}
			elevated := shell("id -u > " + dir + "/uid; printf '%s' \"{{ literal }}\" > " + dir + "/literal")
			elevated.Become = &yes
			elevated.BecomeUser = "{{ run_user }}"
			elevated.BecomeMethod = "{{ method }}"
			if err := run(t.Context(), elevated, shell("test -s "+dir+"/uid")); err != nil {
				t.Fatal(err)
			}
			if got := ssh("cat " + dir + "/uid " + dir + "/literal"); got != "0\nvalue with 'quotes'" {
				t.Fatal(got)
			}
			retry := shell(fmt.Sprintf("if mkdir %s/first 2>/dev/null; then sleep 2; fi", dir))
			retry.Timeout = "250ms"
			retry.Until = "true"
			retry.Retries = 2
			retry.Delay = 1
			if err := run(t.Context(), retry, shell("printf reused > "+dir+"/reused")); err != nil {
				t.Fatal(err)
			}
			if got := ssh("cat " + dir + "/reused"); got != "reused" {
				t.Fatal(got)
			}

			syncTask := shell("touch " + dir + "/sync-started; sleep 4")
			syncCtx, stopSync := context.WithCancel(t.Context())
			defer stopSync()
			syncDone := make(chan error, 1)
			go func() { syncDone <- run(syncCtx, syncTask) }()
			ssh("for i in $(seq 1 50); do test -f " + dir + "/sync-started && exit 0; sleep .1; done; exit 1")
			stopSync()
			select {
			case err := <-syncDone:
				if err == nil {
					t.Fatal("expected synchronous SSH cancellation")
				}
			case <-time.After(time.Second):
				t.Fatal("synchronous SSH action did not return after cancellation")
			}

			job := shell("cd " + dir + "; readlink /proc/$$/fd/1 > jobpath; touch started; sleep 4; touch survived")
			job.Async = 15
			job.Poll = 1
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- run(ctx, job) }()
			ssh("for i in $(seq 1 50); do test -f " + dir + "/started && exit 0; sleep .1; done; exit 1")
			cancel()
			if err := <-done; err == nil {
				t.Fatal("expected canceled run")
			}
			ssh("sleep 4; test ! -e " + dir + "/survived && test -s " + dir + "/jobpath && test ! -e \"$(dirname \"$(cat " + dir + "/jobpath)\")\"")
			local := shell("sleep 3")
			local.Connection = "local"
			local.Timeout = "100ms"
			start := time.Now()
			if err := run(t.Context(), local); err == nil || time.Since(start) > time.Second {
				t.Fatalf("local deadline: %v %s", err, time.Since(start))
			}
		})
	}
}
