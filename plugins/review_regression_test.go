package plugins

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestReviewUnsafePluginsNeverExecuteInCheckMode(t *testing.T) {
	for _, p := range []plugin.Plugin{&ShellPlugin{}, &GitPlugin{}, &SystemdPlugin{}, &DockerPlugin{}, &PodmanPlugin{}} {
		t.Run(p.Name(), func(t *testing.T) {
			result, err := p.Execute(withCheckMode(context.Background(), true), nil, map[string]interface{}{"state": "absent", "command": "dangerous"})
			if err != nil || result.Status != plugin.StatusSkipped {
				t.Fatalf("unsafe prediction %+v %v", result, err)
			}
		})
	}
}
func TestReviewGetURLHeaderIsDataNotShell(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	os.MkdirAll(bin, 0700)
	script := `#!/bin/sh
while [ "$#" -gt 0 ]; do
 case "$1" in
 -H) printf '%s\n' "$2" >> "$HEADER_LOG"; shift 2;;
 -o) output=$2; shift 2;;
 *) shift;;
 esac
done
printf 'downloaded' > "$output"
`
	if err := os.WriteFile(filepath.Join(bin, "curl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "injected")
	payload := fmt.Sprintf("safe'; touch %s; #", marker)
	target := filepath.Join(root, "artifact")
	conn, commands := newMockSSHServer(t, func(command string) (string, string, int) {
		if strings.HasPrefix(command, "[ ") {
			return "", "", 1
		}
		return "", "", 0
	})
	p := &GetUrlPlugin{}
	_, err := p.Execute(context.Background(), conn, map[string]interface{}{"url": "https://example.invalid/artifact", "dest": target, "headers": map[string]interface{}{"X-Test": payload}})
	if err != nil {
		t.Fatal(err)
	}
	var command string
	for _, candidate := range *commands {
		if strings.Contains(candidate, "curl -fsSL") {
			command = candidate
		}
	}
	if command == "" {
		t.Fatal("download command missing")
	}
	// All network commands are replaced by a local stub; only files under TempDir are touched.
	process := exec.Command("/bin/sh", "-c", command)
	headerLog := filepath.Join(root, "headers")
	process.Env = append(os.Environ(), "PATH="+bin+":/usr/bin:/bin", "HEADER_LOG="+headerLog)
	if output, err := process.CombinedOutput(); err != nil {
		t.Fatalf("quoted command failed: %v %s", err, output)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("header executed as shell")
	}
	header, err := os.ReadFile(headerLog)
	if err != nil || string(header) != "X-Test: "+payload+"\n" {
		t.Fatalf("header was altered: %q %v", header, err)
	}
}
func TestReviewMalformedChecksumFailsBeforeSSH(t *testing.T) {
	for _, checksum := range []string{"sha256;touch /tmp/invalid:bad", "sha256:not-a-hash", "sha256:1234", "other:1234"} {
		_, err := (&GetUrlPlugin{}).Execute(context.Background(), nil, map[string]interface{}{"url": "https://example.invalid/file", "dest": "/tmp/file", "checksum": checksum})
		if err == nil {
			t.Fatalf("invalid checksum accepted: %s", checksum)
		}
	}
}
func TestReviewTaggedContainerIsIdempotent(t *testing.T) {
	conn, commands := newMockSSHServer(t, func(command string) (string, string, int) { return "true:registry.local:5000/app:v2\n", "", 0 })
	result, err := (&DockerPlugin{}).Execute(context.Background(), conn, map[string]interface{}{"name": "app", "image": "registry.local:5000/app:v2"})
	if err != nil || result.Status != plugin.StatusOk {
		t.Fatalf("tagged image recreated: %+v %v", result, err)
	}
	for _, command := range *commands {
		if strings.Contains(command, " rm ") || strings.Contains(command, " run ") {
			t.Fatalf("unexpected mutation: %s", command)
		}
	}
}
