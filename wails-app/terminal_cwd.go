package main

import (
	"github.com/ipadroid/fleetkite/pkg/util"
	"golang.org/x/crypto/ssh"
)

// Bootstrap only a detected Bash login shell. Other shells and restricted SSH
// servers retain the ordinary shell request and prompt-based CWD fallback.
func startTerminalShell(client *util.SSHClient, session *ssh.Session) error {
	probe, err := client.NewSession()
	if err != nil {
		return session.Shell()
	}
	version, probeErr := probe.Output(`printf '%s' "${BASH_VERSION-}"`)
	_ = probe.Close()
	if probeErr != nil || len(version) == 0 || version[0] < '0' || version[0] > '9' {
		return session.Shell()
	}
	return session.Start(terminalBashCwdCommand)
}

// The rc file is supplied through a descriptor, never written to the host. Load
// normal login profiles before installing the hook; preserve PROMPT_COMMAND's
// string/array shape and existing hooks. URI-encode bytes, including %, # and UTF-8.
const terminalBashCwdCommand = `exec "$BASH" --rcfile /dev/fd/3 -i 3<<'FLEETKITE_CWD_RC'
shopt -s login_shell
if [ -r /etc/profile ]; then . /etc/profile; fi
for __fleetkite_profile in ~/.bash_profile ~/.bash_login ~/.profile; do
    if [ -r "$__fleetkite_profile" ]; then . "$__fleetkite_profile"; break; fi
done
unset __fleetkite_profile
__fleetkite_report_cwd() {
    local __fk_status=$? LC_ALL=C __fk_path="$PWD" __fk_uri='' __fk_byte __fk_hex __fk_i
    for ((__fk_i=0; __fk_i<${#__fk_path}; __fk_i++)); do
        __fk_byte=${__fk_path:__fk_i:1}
        case "$__fk_byte" in
            [a-zA-Z0-9/._~-]) __fk_uri+="$__fk_byte" ;;
            *) printf -v __fk_hex '%d' "'$__fk_byte"; printf -v __fk_hex '%%%02X' "$((__fk_hex & 255))"; __fk_uri+="$__fk_hex" ;;
        esac
    done
    printf '\033]7;file://localhost%s\007' "$__fk_uri"
    return "$__fk_status"
}
if [[ $(declare -p PROMPT_COMMAND 2>/dev/null) == 'declare -a '* ]]; then
    PROMPT_COMMAND+=(__fleetkite_report_cwd)
else
    PROMPT_COMMAND="${PROMPT_COMMAND:+${PROMPT_COMMAND}
}__fleetkite_report_cwd"
fi
exec 3<&-
FLEETKITE_CWD_RC
`
