package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestTerminalBashCwdHook(t *testing.T) {
	// Source the exact startup script without the user's login profiles.
	script := strings.SplitN(terminalBashCwdCommand, "unset __fleetkite_profile\n", 2)[1]
	script = strings.TrimSuffix(script, "FLEETKITE_CWD_RC\n")
	for _, prompt := range []string{"PROMPT_COMMAND='echo original'", "PROMPT_COMMAND=('echo first' 'echo second')"} {
		cmd := exec.Command("bash", "--noprofile", "--norc", "-c", prompt+"\n"+script+"\nprintf '%s\\n' \"${PROMPT_COMMAND[@]}\"\nfalse; __fleetkite_report_cwd; printf 'STATUS:%s' \"$?\"")
		dir := filepath.Join(t.TempDir(), "space % # 中文")
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("hook: %v %s", err, out)
		}
		got := string(out)
		if !strings.Contains(got, "\x1b]7;file://localhost/") || !strings.Contains(got, "space%20%25%20%23%20%E4%B8%AD%E6%96%87\x07") || !strings.HasSuffix(got, "STATUS:1") {
			t.Fatalf("bad cwd/status: %q", got)
		}
		if !strings.Contains(got, "original") && (!strings.Contains(got, "first") || !strings.Contains(got, "second")) {
			t.Fatalf("lost existing prompt: %q", got)
		}
	}
}
