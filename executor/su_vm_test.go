package executor_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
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

func TestSuPasswordOrbStack(t *testing.T) {
	machines := strings.Fields(os.Getenv("FLEETKITE_TEST_SU_CLONES"))
	if len(machines) == 0 {
		t.Skip("set FLEETKITE_TEST_SU_CLONES to dedicated OrbStack clones")
	}
	localUser, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(localUser.HomeDir, ".ssh", "id_rsa")
	publicKey, err := os.ReadFile(keyPath + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	for _, machine := range machines {
		t.Run(machine, func(t *testing.T) {
			if !strings.HasPrefix(machine, "fleetkite-test-su-") {
				t.Fatal("requires a dedicated fleetkite-test-su- clone")
			}
			var random [16]byte
			if _, err := rand.Read(random[:]); err != nil {
				t.Fatal(err)
			}
			suffix := hex.EncodeToString(random[:4])
			target, caller := "fksu"+suffix, "fkssh"+suffix
			// Generate an independent password so the account name reveals no part of it.
			if _, err := rand.Read(random[:]); err != nil {
				t.Fatal(err)
			}
			password := hex.EncodeToString(random[:])
			wrong := password + "wrong"
			vm := func(input string, args ...string) {
				t.Helper()
				ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, "orbctl", append([]string{"run", "-m", machine, "-u", "root"}, args...)...)
				cmd.Stdin = strings.NewReader(input)
				if err := cmd.Run(); err != nil {
					t.Fatalf("VM %s failed: %v", args[0], err)
				}
			}
			for _, account := range []string{target, caller} {
				vm("", "useradd", "-m", "-s", "/bin/sh", account)
				t.Cleanup(func() {
					vm("", "sh", "-c", `loginctl terminate-user "$1" >/dev/null 2>&1 || true
						for i in $(seq 1 15); do userdel -r "$1" && exit 0; sleep 1; done; exit 1`, "cleanup", account)
				})
			}
			vm(target+":"+password+"\n", "chpasswd")
			vm(string(publicKey), "sh", "-c", `
				set -eu
				install -d -m 700 -o "$1" -g "$1" "/home/$1/.ssh"
				install -m 600 -o "$1" -g "$1" /dev/null "/home/$1/.ssh/authorized_keys"
				cat > "/home/$1/.ssh/authorized_keys"
			`, "install-key", caller)

			yes, no := true, false
			for _, scenario := range []struct {
				name, password, command, timeout, logMarker string
				fail                                        bool
			}{
				{"correct", password, "id -un", "5s", "", false},
				{"wrong", wrong, "id -un", "8s", "Authentication failure", true},
				{"exit", password, "exit 23", "5s", "Command exited with status 23", true},
				{"timeout", password, "sleep 2", "700ms", "context deadline exceeded", true},
				{"no-auth", "fleetkite-nonsecret-stdin-sentinel",
					`printf 'Password:'; if IFS= read -r unexpected; then exit 41; fi; id -un`,
					"5s", "Password:", false},
			} {
				t.Run(scenario.name, func(t *testing.T) {
					if scenario.name == "no-auth" {
						vm("", "passwd", "-d", target)
					}
					var output bytes.Buffer
					log := logger.NewLogger(&logger.LogConfig{Level: "debug", Console: true, NoColor: true, ConsoleOutput: &output})
					task := config.Task{Name: "su integration", Type: "shell", Args: map[string]any{"command": scenario.command},
						Become: &yes, BecomeMethod: "su", BecomeUser: target, BecomePassword: scenario.password, Timeout: scenario.timeout, Register: "su_result"}
					tasks := []config.Task{task}
					if !scenario.fail {
						tasks = append(tasks, config.Task{Name: "verify identity", Type: "assert", Args: map[string]any{
							"that": []any{fmt.Sprintf("su_result.stdout contains '%s'", target)},
						}})
					}
					cfg := &config.Config{
						Servers: []config.Server{{IP: machine + ".orb.local", User: caller, Port: 22, KeyPath: keyPath}},
						Global:  config.GlobalConfig{StrictHostKeyCheck: &no},
						Plays:   []config.Play{{Name: "su", Hosts: "all", GatherFacts: &no, Tasks: tasks}},
					}
					start := time.Now()
					err := executor.NewTaskRunner(cfg, 10*time.Second, log, 1, nil).RunWithContext(t.Context())
					if strings.Contains(output.String()+fmt.Sprint(err), scenario.password) {
						t.Fatal("su password appeared in logs or returned error")
					}
					if (err != nil) != scenario.fail {
						t.Errorf("unexpected runner outcome: %v\n%s", err, output.String())
					}
					if !strings.Contains(output.String(), scenario.logMarker) {
						t.Errorf("expected runner log marker %q", scenario.logMarker)
					}
					if scenario.name == "timeout" && time.Since(start) >= 1800*time.Millisecond {
						t.Error("su task did not return promptly after its deadline")
					}
				})
			}
		})
	}
}
