package plugins

import (
	"bytes"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

type suInputRecorder struct {
	bytes.Buffer
	closed bool
}

func (r *suInputRecorder) Close() error {
	r.closed = true
	return nil
}

func TestReadSuOutputAuthenticationBoundary(t *testing.T) {
	const marker = "trusted-launcher:"
	const sentinel = "nonsecret-auth-input"
	for _, tc := range []struct {
		name, remoteOutput, wantInput, wantOutput string
	}{
		{"no authentication", marker + "Password: command output", "", "Password: command output"},
		{"authentication", "Password: \r\n" + marker + "Password: command output",
			sentinel + "\n", "Password: \r\nPassword: command output"},
		{"prompt within preamble line", "Notice:Password:\r\n" + marker,
			"", "Notice:Password:\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var input suInputRecorder
			output, started, err := readSuOutput(strings.NewReader(tc.remoteOutput), &input, marker, sentinel)
			if err != nil || !started || !input.closed {
				t.Fatalf("launcher transition: started=%t, input closed=%t, err=%v", started, input.closed, err)
			}
			if input.String() != tc.wantInput || string(output) != tc.wantOutput {
				t.Fatal("unexpected authentication input or command output")
			}
		})
	}
}

func TestLocalPasswordSuRequiresSSH(t *testing.T) {
	ctx := plugin.WithLocalConnection(t.Context(), t.TempDir())
	result, err := (&ShellPlugin{}).Execute(ctx, nil, map[string]any{
		"command": "true", "_become_enabled": true, "_become_method": "su", "_become_password": "test-only",
	})
	if err == nil || result.Status != plugin.StatusFailed || !strings.Contains(err.Error(), "requires an SSH session") {
		t.Fatalf("local password su: status=%s err=%v", result.Status, err)
	}
}
