package executor

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

// PrivilegedFileStore uses the task's effective Linux account and locks trusted
// parent directories during mutations. The allowlist comes from the playbook.
type PrivilegedFileStore struct {
	conn        plugin.ServerConnection
	method      string
	user        string
	password    string
	privateRoot string
	security    *config.TransferSecurityConfig
}

type FileAttributes struct{ Mode, Owner, Group string }

type FileSnapshot struct {
	Exists            bool
	MatchesAttributes bool
	Identity          string
	Contents          []byte
}

func NewPrivilegedFileStore(ctx context.Context, conn plugin.ServerConnection, args map[string]any, security *config.TransferSecurityConfig) (*PrivilegedFileStore, error) {
	return newPrivilegedFileStore(ctx, conn, plugin.GetBecomeConfigFromArgs(args), security)
}

func newPrivilegedFileStore(ctx context.Context, conn plugin.ServerConnection, become plugin.BecomeConfig, security *config.TransferSecurityConfig) (*PrivilegedFileStore, error) {
	if !become.Enabled {
		return nil, nil
	}
	user, _ := ctx.Value(plugin.ContextKeySSHUser).(string)
	if user == become.User {
		return nil, nil
	}
	if (become.Method != "sudo" && become.Method != "su") || !privilegedName.MatchString(become.User) {
		return nil, fmt.Errorf("privileged file operations require sudo or non-interactive su with a valid user")
	}
	if security == nil || len(security.AllowedDirectories) == 0 {
		return nil, fmt.Errorf("privileged file operations require transfer_security.allowed_directories")
	}
	password, err := util.Decrypt(become.Password, util.VaultPassword())
	if err != nil {
		return nil, fmt.Errorf("decrypt sudo password: %w", err)
	}
	if strings.ContainsAny(password, "\x00\r\n") {
		return nil, fmt.Errorf("become password cannot contain a line break")
	}
	if become.Method == "su" && password != "" {
		return nil, fmt.Errorf("privileged files require non-interactive su; use sudo for password authentication")
	}
	return &PrivilegedFileStore{conn: conn, method: become.Method, user: become.User, password: password, security: security}, nil
}

var privilegedName = regexp.MustCompile(`^[a-zA-Z0-9_.][a-zA-Z0-9_.-]*$`)
var privilegedMode = regexp.MustCompile(`^0?[0-7]{3}$`)

func (s *PrivilegedFileStore) validate(dest string, attrs FileAttributes) error {
	if !path.IsAbs(dest) || path.Clean(dest) != dest || dest == "/" || strings.ContainsAny(dest, "\x00\r\n") {
		return fmt.Errorf("privileged file path must be a normalized absolute path")
	}
	inScope := false
	for _, dir := range s.security.AllowedDirectories {
		if path.IsAbs(dir) && path.Clean(dir) == dir && dir != "/" && strings.HasPrefix(dest, dir+"/") {
			inScope = true
			break
		}
	}
	if !inScope {
		return fmt.Errorf("privileged file path is outside allowed directories")
	}
	if attrs.Mode != "" && !privilegedMode.MatchString(attrs.Mode) {
		return fmt.Errorf("privileged file mode must be a three-digit octal permission")
	}
	if (attrs.Owner != "" && !privilegedName.MatchString(attrs.Owner)) ||
		(attrs.Group != "" && !privilegedName.MatchString(attrs.Group)) {
		return fmt.Errorf("unsafe privileged file owner or group")
	}
	return nil
}

func (s *PrivilegedFileStore) Snapshot(ctx context.Context, dest string, attrs FileAttributes) (FileSnapshot, error) {
	if err := s.validate(dest, attrs); err != nil {
		return FileSnapshot{}, err
	}
	out, _, err := s.run(ctx, "read", dest, "", attrs, nil)
	if err != nil {
		return FileSnapshot{}, err
	}
	meta, data, ok := bytes.Cut(out, []byte("\n"))
	if !ok {
		return FileSnapshot{}, fmt.Errorf("invalid privileged file metadata")
	}
	if string(meta) == "missing" {
		return FileSnapshot{Identity: "missing"}, nil
	}
	fields := strings.Fields(string(meta))
	if len(fields) != 2 || int64(len(data)) > transferLimit(s.security) {
		return FileSnapshot{}, fmt.Errorf("invalid or oversized privileged file snapshot")
	}
	return FileSnapshot{
		Exists: true, MatchesAttributes: fields[0] == "true", Identity: fields[1], Contents: data,
	}, nil
}

func (s *PrivilegedFileStore) Write(ctx context.Context, dest string, prior FileSnapshot, attrs FileAttributes, data []byte) error {
	_, err := s.WriteWithOutcome(ctx, dest, prior, attrs, data)
	return err
}

// WriteWithOutcome distinguishes local validation and session setup errors
// from failures after the remote helper may have replaced the destination.
func (s *PrivilegedFileStore) WriteWithOutcome(ctx context.Context, dest string, prior FileSnapshot, attrs FileAttributes, data []byte) (plugin.WriteOutcome, error) {
	return s.write(ctx, dest, prior, attrs, data, "")
}

func (s *PrivilegedFileStore) write(ctx context.Context, dest string, prior FileSnapshot, attrs FileAttributes, data []byte, validator string) (plugin.WriteOutcome, error) {
	if validator != "" && validator != "nginx-site" {
		return plugin.WriteOutcome{}, fmt.Errorf("unknown staged file validator")
	}
	if err := s.validate(dest, attrs); err != nil {
		return plugin.WriteOutcome{}, err
	}
	if plugin.IsCheckMode(ctx) {
		return plugin.WriteOutcome{}, fmt.Errorf("privileged write disallowed in check mode")
	}
	if int64(len(data)) > transferLimit(s.security) {
		return plugin.WriteOutcome{}, fmt.Errorf("privileged file exceeds maximum configured size")
	}
	expected := prior.Identity
	if validator != "" {
		expected += ":" + validator
	}
	_, dispatched, err := s.run(ctx, "write", dest, expected, attrs, data)
	return fileWriteOutcome(dispatched, err), err
}

func (s *PrivilegedFileStore) Manage(ctx context.Context, dest, state string, attrs FileAttributes) (bool, error) {
	changed, _, err := s.ManageWithOutcome(ctx, dest, state, attrs)
	return changed, err
}

// ManageWithOutcome distinguishes a preview or an unchanged path from a
// mutation whose receipt was lost after dispatch.
func (s *PrivilegedFileStore) ManageWithOutcome(ctx context.Context, dest, state string, attrs FileAttributes) (bool, plugin.WriteOutcome, error) {
	if err := s.validate(dest, attrs); err != nil {
		return false, plugin.WriteOutcome{}, err
	}
	switch state {
	case "file", "directory", "touch", "absent":
	default:
		return false, plugin.WriteOutcome{}, fmt.Errorf("unsupported privileged file state %q", state)
	}
	op := "manage"
	if plugin.IsCheckMode(ctx) {
		op = "preview"
	}
	out, dispatched, err := s.run(ctx, op, dest, state, attrs, nil)
	return fileChangeReceipt(out, dispatched && op == "manage", err)
}

// A preview validates the same receipt without recording a mutation.
func fileChangeReceipt(out []byte, mutationDispatched bool, err error) (bool, plugin.WriteOutcome, error) {
	changed := false
	if err == nil {
		switch string(out) {
		case "changed\n":
			changed = true
		case "unchanged\n":
		default:
			err = fmt.Errorf("invalid privileged file change receipt")
		}
	}
	return changed, fileWriteOutcome(mutationDispatched && (changed || err != nil), err), err
}

func (s *PrivilegedFileStore) command(command string) string {
	if s.method == "" {
		return command
	}
	if s.method == "su" {
		return "su -s /bin/bash -c " + util.ShellEscape(command) + " -- " + util.ShellEscape(s.user)
	}
	return "sudo -n -u " + util.ShellEscape(s.user) + " -- " + command
}

func (s *PrivilegedFileStore) helper(operation, dest, expected string, attrs FileAttributes) string {
	limit := transferLimit(s.security)
	args := []string{operation, dest, expected, attrs.Mode, attrs.Owner, attrs.Group, strconv.FormatInt(limit, 10), s.privateRoot}
	for i := range args {
		args[i] = util.ShellEscape(args[i])
	}
	return "/bin/bash -c " + util.ShellEscape(privilegedFileHelper) + " fleetkite " + strings.Join(args, " ")
}

func (s *PrivilegedFileStore) sudoWithPassword(command string) string {
	// Authenticate separately so a sudo timestamp or NOPASSWD rule cannot
	// leave the password line on the payload stream.
	return "/bin/bash -c " + util.ShellEscape(`set -eu
IFS= read -r password
printf '%s\n' "$password" | /usr/bin/sudo -S -p '' -v
unset password
status=0
`+command+` || status=$?
exit "$status"`)
}

func (s *PrivilegedFileStore) run(ctx context.Context, operation, dest, expected string, attrs FileAttributes, body []byte) ([]byte, bool, error) {
	helper := s.helper(operation, dest, expected, attrs)
	command := s.command(helper)
	var stdin io.Reader = bytes.NewReader(body)
	if s.password != "" {
		if operation == "write" && s.user == "root" {
			// Stage the body as the SSH user. The root helper reads the stage
			// through runuser, so replacing it cannot grant access to root files.
			stage := `set -eu
PATH=/usr/bin:/bin
IFS= read -r password
umask 077
stage=$(mktemp /tmp/.fleetkite-stage.XXXXXXXX)
trap 'rm -f -- "$stage"' EXIT
trap 'exit 1' HUP INT TERM
head -c "$1" > "$stage"
printf '%s\n' "$password" | sudo -S -p '' -u root -- ` + helper + ` "$stage"`
			command = "/bin/bash -c " + util.ShellEscape(stage) + " fleetkite " + strconv.FormatInt(transferLimit(s.security)+1, 10)
			stdin = io.MultiReader(strings.NewReader(s.password+"\n"), bytes.NewReader(body))
		} else if operation == "write" {
			command = s.sudoWithPassword(command)
			stdin = io.MultiReader(strings.NewReader(s.password+"\n"), stdin)
		} else {
			command = "sudo -S -p '' -u " + util.ShellEscape(s.user) + " -- " + helper
			stdin = strings.NewReader(s.password + "\n")
		}
	}
	return runFileSession(ctx, s.conn, operation, command, stdin, transferLimit(s.security)+1024)
}

func fileWriteOutcome(dispatched bool, err error) plugin.WriteOutcome {
	return plugin.WriteOutcome{Applied: dispatched && err == nil, Unconfirmed: dispatched && err != nil}
}

// The second return value becomes true at the dispatch boundary. An SSH
// transport error after that point cannot prove the command never ran.
func runFileSession(ctx context.Context, conn plugin.ServerConnection, operation, command string, stdin io.Reader, limit int64) ([]byte, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	session, err := conn.NewSession()
	if err != nil {
		return nil, false, err
	}
	defer session.Close()
	session.Stdin = stdin
	stdout := fileSessionOutput{limit: limit}
	stderr := fileSessionOutput{limit: 16 << 10}
	session.Stdout = &stdout
	session.Stderr = &stderr
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if err := session.Run(command); err != nil {
		if ctx.Err() != nil {
			return nil, true, ctx.Err()
		}
		return nil, true, fmt.Errorf("remote file %s: %w (%s)", operation, err, strings.TrimSpace(stderr.data.String()))
	}
	if stdout.truncated {
		return nil, true, fmt.Errorf("remote file %s exceeded its output limit", operation)
	}
	return stdout.data.Bytes(), true, nil
}

type fileSessionOutput struct {
	data      bytes.Buffer
	limit     int64
	truncated bool
}

func (out *fileSessionOutput) Write(p []byte) (int, error) {
	length := len(p)
	if n := max(0, out.limit-int64(out.data.Len())); int64(length) > n {
		p, out.truncated = p[:n], true
	}
	_, _ = out.data.Write(p)
	return length, nil
}

const privilegedFileHelper = `
set -euo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin LC_ALL=C
umask 077
op=$1 dest=$2 expected=$3 mode=$4 owner=$5 group=$6 limit=$7 private_root=$8 stage=${9:-}
parent=${dest%/*}
deny() { printf '%s\n' "$1" >&2; exit 1; }
# Every ancestor is controlled by root or this account. A sticky /tmp may contain a
# protected child, but the destination cannot be directly under a sticky dir.
check_parent() {
    local wanted_parent=$1 current= part uid perms
    local -a parts
    IFS=/ read -r -a parts <<< "${wanted_parent#/}"
    for part in "${parts[@]}"; do
        current="$current/$part"
        [[ -d $current && ! -L $current ]] || deny 'destination parent must exist without symlinks'
        read -r uid perms <<< "$(stat -c '%u %a' -- "$current")"
        [[ $uid == 0 || $uid == "$EUID" ]] || deny 'destination parent must be owned by root or the effective user'
        if (( (8#$perms & 0022) != 0 )); then
            [[ $uid == 0 && ( $current == /tmp || $current == /var/tmp ) ]] &&
                [[ $current != "$wanted_parent" || $op == stream || $op == mkdir-stream ]] && (( (8#$perms & 01000) != 0 )) ||
                deny 'destination parent must be protected from other users'
        fi
        if [[ -n $private_root && ( $current == "$private_root" || $current == "$private_root/"* ) ]]; then
            [[ $uid == "$EUID" && $perms == 700 ]] || deny 'plugin directory must be owned by the effective user with mode 0700'
        fi
    done
}
check_parent "$parent"
if [[ $op == link || $op == preview-link ]]; then
    check_parent "${expected%/*}"
fi

exec 9<"$parent"
if [[ $op == write || $op == manage || $op == stream || $op == mkdir-stream || $op == link ]]; then
    flock -x 9
else
    flock -s 9
fi
if [[ $op == stat ]]; then
    if [[ -L $dest ]]; then printf 'symlink 0\n'; exit 0; fi
    if [[ ! -e $dest ]]; then printf 'missing 0\n'; exit 0; fi
    if [[ -d $dest ]]; then
        if [[ -n $private_root && $(stat -c %u -- "$dest") != "$EUID" ]]; then deny 'plugin directory is owned by another user'; fi
        printf 'directory 0\n'; exit 0
    fi
fi
if [[ $op == link || $op == preview-link ]]; then
    [[ $expected == "$private_root/"* && -f $expected && ! -L $expected ]] || deny 'link target must be a regular file in the approved root'
    if [[ -L $dest ]]; then
        [[ $(readlink -- "$dest") == "$expected" ]] || deny 'refusing to replace an existing symlink'
        printf 'unchanged\n'; exit 0
    fi
    [[ ! -e $dest ]] || deny 'refusing to replace an existing link destination'
    if [[ $op == link ]]; then ln -sT -- "$expected" "$dest"; fi
    printf 'changed\n'; exit 0
fi
if [[ -n $private_root && $expected == absent && -L $dest && ( $op == manage || $op == preview ) ]]; then
    if [[ $op == manage ]]; then rm -- "$dest"; fi
    printf 'changed\n'; exit 0
fi
[[ ! -L $dest ]] || deny 'destination cannot be a symlink'
exists=false
if [[ -e $dest ]]; then exists=true; fi
if [[ $exists == true ]]; then
    [[ -f $dest || -d $dest ]] || deny 'destination must be a regular file or directory'
    if [[ -f $dest ]]; then
        [[ $(stat -c %h -- "$dest") == 1 ]] || deny 'destination cannot be a hard link'
        if [[ -n $private_root ]]; then
            read -r file_uid file_mode <<< "$(stat -c '%u %a' -- "$dest")"
            [[ $file_uid == "$EUID" ]] && (( (8#$file_mode & 07000) == 0 )) || deny 'plugin file must be owned by the effective user without special modes'
        fi
    fi
fi
if [[ $op == stat ]]; then
    [[ -f $dest ]] || deny 'destination is not a regular file'
    printf 'file %s\n' "$(stat -c %s -- "$dest")"
    exit 0
fi
if [[ $op == mkdir-stream ]]; then
    if [[ $exists == true ]]; then
        [[ -d $dest ]] || deny 'destination is a file'
        [[ $(stat -c %u -- "$dest") == "$EUID" ]] || deny 'new destination directory was created by another user'
    else
        mkdir -m 0700 -- "$dest"
    fi
    exit 0
fi

identity() { stat -c '%d:%i:%s:%y:%z' -- "$dest" | sha256sum | cut -d ' ' -f1; }
resolve_id() {
    if [[ $2 =~ ^[0-9]+$ ]]; then
        printf '%s' "$2"
    else
        local entry
        entry=$(getent "$1" "$2") || deny 'unknown owner or group'
        cut -d: -f3 <<< "$entry"
    fi
}
if [[ -n $owner ]]; then owner=$(resolve_id passwd "$owner"); fi
if [[ -n $group ]]; then group=$(resolve_id group "$group"); fi
if [[ -n $mode ]]; then printf -v mode '%o' "$((8#$mode))"; fi

same_attrs() {
    local oldmode olduid oldgid
    read -r oldmode olduid oldgid <<< "$(stat -c '%a %u %g' -- "$dest")"
    [[ ( -z $mode || $mode == "$oldmode" ) && ( -z $owner || $owner == "$olduid" ) && ( -z $group || $group == "$oldgid" ) ]]
}
if [[ $op == read ]]; then
    if [[ $exists == false ]]; then printf 'missing\n'; exit 0; fi
    [[ -f $dest ]] || deny 'destination is a directory'
    [[ $(stat -c %s -- "$dest") -le $limit ]] || deny 'destination exceeds maximum file size'
    match=false
    if same_attrs; then match=true; fi
    printf '%s %s\n' "$match" "$(identity)"
    head -c "$((limit+1))" -- "$dest"
    exit 0
fi
if [[ $op == write || $op == stream ]]; then
    validator=
    if [[ $op == write && $expected == *:* ]]; then
        validator=${expected#*:}
        expected=${expected%%:*}
    fi
    if [[ $exists == true ]]; then
        [[ -f $dest ]] || deny 'destination is a directory'
        read -r oldmode olduid oldgid <<< "$(stat -c '%a %u %g' -- "$dest")"
        if [[ $op == stream ]]; then
            [[ $olduid == "$EUID" ]] || deny 'remote file is owned by another user'
        else
            [[ $(identity) == "$expected" ]] || deny 'destination changed after inspection'
        fi
    else
        [[ $op == stream || $expected == missing ]] || deny 'destination changed after inspection'
        oldmode=600 olduid=$EUID oldgid=
    fi
    tmp=$(mktemp -- "$parent/.fleetkite-write.XXXXXXXX")
    validation_dir=
    cleanup_write() {
        rm -f -- "$tmp"
        if [[ -n $validation_dir ]]; then rm -f -- "$validation_dir/site.conf" "$validation_dir/nginx.conf" "$validation_dir/nginx.pid"; rmdir -- "$validation_dir" || true; fi
    }
    trap cleanup_write EXIT
    trap 'exit 1' HUP INT TERM
    if [[ -n $stage ]]; then
        [[ $stage == /tmp/.fleetkite-stage.* && -n ${SUDO_USER:-} ]] || deny 'invalid stage'
        runuser -u "$SUDO_USER" -- head -c "$((limit+1))" -- "$stage" > "$tmp"
    else
        head -c "$((limit+1))" > "$tmp"
    fi
    [[ $(stat -c %s -- "$tmp") -le $limit ]] || deny 'write exceeds maximum file size'
    if [[ $validator == nginx-site ]]; then
        [[ -x /usr/sbin/nginx ]] || deny 'nginx-site validation requires /usr/sbin/nginx'
        validation_dir=$(mktemp -d -- "$parent/.fleetkite-validate.XXXXXXXX")
        cp -- "$tmp" "$validation_dir/site.conf"
        printf '%s\n' 'error_log stderr;' 'pid nginx.pid;' 'events {}' 'http { access_log off; include site.conf; }' > "$validation_dir/nginx.conf"
        /usr/sbin/nginx -t -e stderr -p "$validation_dir/" -c "$validation_dir/nginx.conf" >/dev/null 2>&1 ||
            deny 'staged nginx-site syntax validation failed'
    fi
    read -r tmpuid tmpgid <<< "$(stat -c '%u %g' -- "$tmp")"
    wanted_uid=${owner:-$olduid} wanted_gid=${group:-${oldgid:-$tmpgid}}
    if [[ $wanted_uid != "$tmpuid" ]]; then chown -- "$wanted_uid" "$tmp"; fi
    if [[ $wanted_gid != "$tmpgid" ]]; then chgrp -- "$wanted_gid" "$tmp"; fi
    chmod -- "${mode:-$oldmode}" "$tmp"
    if [[ $exists == true ]]; then mv -fT -- "$tmp" "$dest"; else ln -T -- "$tmp" "$dest"; fi
    exit 0
fi

change=false
case $expected in
    directory)
        [[ $exists == false || -d $dest ]] || deny 'destination is a file'
        if [[ $exists == false ]]; then change=true; fi ;;
    touch|file)
        [[ $exists == false || -f $dest ]] || deny 'destination is a directory'
        if [[ $exists == false ]]; then
            [[ $expected == touch ]] || deny 'destination file does not exist'
            change=true
        fi ;;
    absent)
        if [[ $exists == false ]]; then printf 'unchanged\n'; exit 0; fi
        if [[ -n $private_root && -d $dest && $(stat -c %u -- "$dest") != "$EUID" ]]; then deny "plugin directory is owned by another user"; fi
        if [[ -d $dest && -n $(find "$dest" -mindepth 1 -maxdepth 1 -printf x -quit) ]]; then
            deny 'privileged directory removal requires an empty directory'
        fi
        if [[ $op == manage ]]; then
            if [[ -d $dest ]]; then rmdir -- "$dest"; else rm -- "$dest"; fi
        fi
        printf 'changed\n'; exit 0 ;;
esac

if [[ $exists == true ]] && ! same_attrs; then change=true; fi
if [[ $change == false ]]; then printf 'unchanged\n'; exit 0; fi
if [[ $op == manage ]]; then
    if [[ $exists == false ]]; then
        if [[ $expected == directory ]]; then mkdir -- "$dest"; else touch -- "$dest"; fi
    fi
    if [[ -n $owner && -n $group ]]; then
        chown -- "$owner:$group" "$dest"
    elif [[ -n $owner ]]; then
        chown -- "$owner" "$dest"
    elif [[ -n $group ]]; then
        chgrp -- "$group" "$dest"
    fi
    if [[ -n $mode ]]; then chmod -- "$mode" "$dest"; fi
fi
printf 'changed\n'
`
