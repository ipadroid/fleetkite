package plugins

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
	"golang.org/x/crypto/ssh"
)

// suLoginLauncher uses a trusted executable as su's login shell. It signals the
// end of authentication before executing any target-controlled login startup
// files or the requested command. Reject restricted shells, for which util-linux
// su can ignore the shell override.
const suLoginLauncher = `set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
account=$(getent -- passwd "$1")
login_shell=${account##*:}
login_shell=${login_shell:-/bin/sh}
case "$login_shell" in /*) ;; *) exit 1 ;; esac
if [ ! -x /bin/bash ] || [ ! -x "$login_shell" ] || ! grep -Fxq -- "$login_shell" /etc/shells; then
	printf '%s\n' 'FleetKite su requires Bash and a target shell listed in /etc/shells' >&2
	exit 1
fi
launcher=$(mktemp -d /tmp/fleetkite-su.XXXXXXXX)
trap 'rm -rf -- "$launcher"' EXIT
trap 'exit 1' HUP INT TERM
cat >"$launcher/login" <<'FLEETKITE_LOGIN'
#!/bin/bash -p
[ "$#" -eq 5 ] && [ "$1" = "-c" ] || exit 1
export SHELL="$3"
printf '%s:' "$4" || exit 1
exec -a "-${SHELL##*/}" "$SHELL" -c "$5" </dev/null
FLEETKITE_LOGIN
chmod 755 "$launcher/login" "$launcher"
LC_ALL=C su --login --shell "$launcher/login" -c "exit 125" -- "$1" "$login_shell" "$3" "$2"
`

// runPasswordSu executes su in a terminal for PAM and collects its actual
// exit status. Only output before the trusted launcher boundary can prompt.
func runPasswordSu(session *ssh.Session, command string, become plugin.BecomeConfig) ([]byte, error) {
	out, _, err := runPasswordSuWithWriteOutcome(session, command, become)
	return out, err
}

func runPasswordSuWithWriteOutcome(session *ssh.Session, command string, become plugin.BecomeConfig) ([]byte, plugin.WriteOutcome, error) {
	if strings.ContainsAny(become.Password, "\r\n") {
		return nil, plugin.WriteOutcome{}, fmt.Errorf("su password must be a single line")
	}
	var nonce [16]byte
	_, _ = rand.Read(nonce[:])
	marker := "fleetkite-su-" + hex.EncodeToString(nonce[:])
	remote := "sh -c " + util.ShellEscape(suLoginLauncher) + " fleetkite-su " +
		util.ShellEscape(become.User) + " " + util.ShellEscape(command) + " " + util.ShellEscape(marker)

	if err := session.RequestPty("xterm", 24, 80, ssh.TerminalModes{ssh.ECHO: 0}); err != nil {
		return nil, plugin.WriteOutcome{}, err
	}
	stdin, err := session.StdinPipe()
	if err != nil {
		return nil, plugin.WriteOutcome{}, err
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		return nil, plugin.WriteOutcome{}, err
	}
	if err := session.Start(remote); err != nil {
		return nil, plugin.WriteOutcome{Unconfirmed: true}, err
	}

	output, started, readErr := readSuOutput(stdout, stdin, marker+":", become.Password)
	if readErr != nil {
		_ = session.Close()
	}
	waitErr := session.Wait()
	var writes plugin.WriteOutcome
	if readErr != nil {
		writes = plugin.WriteOutcome{Unconfirmed: true}
	} else if !started && waitErr == nil {
		waitErr = fmt.Errorf("su exited before the login launcher started")
	} else {
		writes = sshWriteOutcome(waitErr)
	}
	return bytes.ReplaceAll(output, []byte(become.Password), []byte("[REDACTED]")), writes, errors.Join(waitErr, readErr)
}

func readSuOutput(stdout io.Reader, stdin io.WriteCloser, boundary, password string) ([]byte, bool, error) {
	reader := bufio.NewReader(stdout)
	var output bytes.Buffer
	answered, lineStart := false, true
	for {
		chunk, err := reader.ReadString(':')
		if strings.HasSuffix(chunk, boundary) {
			output.WriteString(strings.TrimSuffix(chunk, boundary))
			_ = stdin.Close()
			_, err := io.Copy(&output, reader)
			return output.Bytes(), true, err
		}
		output.WriteString(chunk)
		if newline := strings.LastIndexByte(chunk, '\n'); newline >= 0 {
			chunk, lineStart = chunk[newline+1:], true
		}
		if !answered && lineStart && chunk == "Password:" {
			if _, err := io.WriteString(stdin, password+"\n"); err != nil {
				return output.Bytes(), false, err
			}
			answered = true
		}
		lineStart = lineStart && chunk == ""
		if errors.Is(err, io.EOF) {
			return output.Bytes(), false, nil
		}
		if err != nil {
			return output.Bytes(), false, err
		}
	}
}
