package executor

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const maxText = 256 << 10
const maxPluginDiff = 64 << 10

var systemdUnit = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:_.@-]{0,247}\.service$`)

type extensionHost struct {
	conn          plugin.ServerConnection
	become        plugin.BecomeConfig
	roots         map[string]string
	httpEndpoints map[string]extension.HTTPEndpoint
	commands      []string
	security      *config.TransferSecurityConfig
	check         bool
	diff          bool
	changed       bool
	writes        plugin.WriteOutcome
	skipped       bool
	newCalls      int
	diffs         strings.Builder
	diffTruncated bool
	planned       map[string]string
	operations    []extension.OperationOutcome
	log           func(string, string)
	redact        func(string) string
	resources     extension.ResourceScopes
	grants        []string
	artifacts     map[string][]byte
	plannedKinds  map[string]string
}

func (h *extensionHost) PluginLog(_ context.Context, level, message string) {
	if h.log != nil {
		h.log(level, message)
	}
}

func (h *extensionHost) operation(capability string, status extension.OperationStatus, reason string) extension.OperationOutcome {
	result := extension.OperationOutcome{Capability: capability, Status: status, Reason: reason}
	// Keep the most recent status even when omitting high-volume operation details.
	switch status {
	case extension.OperationWouldChange:
		h.changed = true
	case extension.OperationApplied:
		h.changed, h.writes.Applied = true, true
	case extension.OperationSkipped:
		h.skipped = true
	}
	if len(h.operations) < 256 {
		h.operations = append(h.operations, result)
	}
	return result
}

func (h *extensionHost) Facts(ctx context.Context) (extension.HostFacts, error) {
	const command = `if [ -r /etc/os-release ]; then cat /etc/os-release; fi
printf 'FK_ARCH=%s\n' "$(uname -m)"
if [ -d /run/systemd/system ]; then printf 'FK_MANAGER=systemd\n'; fi`
	out, err := h.query(ctx, command, false)
	if err != nil {
		return extension.HostFacts{}, err
	}
	fields := parseProperties(out)
	return extension.HostFacts{
		OSID:           strings.Trim(fields["ID"], "\"'"),
		OSVersionID:    strings.Trim(fields["VERSION_ID"], "\"'"),
		Architecture:   fields["FK_ARCH"],
		ServiceManager: fields["FK_MANAGER"],
	}, nil
}

func (h *extensionHost) ServiceStatus(ctx context.Context, unit string) (extension.ServiceStatus, error) {
	if !systemdUnit.MatchString(unit) {
		return extension.ServiceStatus{}, fmt.Errorf("expected one valid .service systemd unit name")
	}
	command := "if [ ! -d /run/systemd/system ] || ! command -v systemctl >/dev/null 2>&1; then exit 44; fi; " +
		"LC_ALL=C systemctl show --no-pager --property=Id,LoadState,ActiveState,SubState,UnitFileState -- " + util.ShellEscape(unit)
	out, err := h.query(ctx, command, true)
	if ctx.Err() != nil {
		return extension.ServiceStatus{}, ctx.Err()
	}
	var exit *ssh.ExitError
	if errors.As(err, &exit) && exit.ExitStatus() == 44 {
		return extension.ServiceStatus{}, fmt.Errorf("%w: systemd is unavailable", extension.ErrUnsupported)
	}

	fields := parseProperties(out)
	if fields["LoadState"] == "not-found" && fields["Id"] == unit && (err == nil || errors.As(err, &exit)) {
		return extension.ServiceStatus{Unit: unit, LoadState: "not-found"}, nil
	}
	if err != nil {
		return extension.ServiceStatus{}, fmt.Errorf("systemd status query failed: %w", err)
	}
	if fields["Id"] == "" || fields["LoadState"] == "" || fields["ActiveState"] == "" {
		return extension.ServiceStatus{}, fmt.Errorf("systemd returned incomplete unit status")
	}
	return extension.ServiceStatus{
		Unit: fields["Id"], Exists: true, LoadState: fields["LoadState"], ActiveState: fields["ActiveState"],
		SubState: fields["SubState"], UnitFileState: fields["UnitFileState"],
	}, nil
}

func parseProperties(text string) map[string]string {
	result := make(map[string]string)
	for _, line := range strings.Split(text, "\n") {
		if name, value, ok := strings.Cut(line, "="); ok {
			result[name] = value
		}
	}
	return result
}

func (h *extensionHost) query(ctx context.Context, command string, mayBecome bool) (string, error) {
	return h.runRemote(ctx, command, mayBecome, false)
}

// Mark the uncertainty only once a write reaches the session. Failure to
// acquire a session or validate privilege escalation is safe to retry.
func (h *extensionHost) runRemote(ctx context.Context, command string, mayBecome, writes bool) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	session, err := h.conn.NewSession()
	if err != nil {
		return "", err
	}
	defer session.Close()
	stop := context.AfterFunc(ctx, func() { session.Close() })
	defer stop()
	if mayBecome && h.become.Enabled {
		if h.become.Method == "su" && h.become.Password != "" {
			return "", fmt.Errorf("plugin host commands require non-interactive su; use sudo for password authentication")
		}
		command = plugin.WrapWithBecome(command, h.become)
		if h.become.Password != "" {
			session.Stdin = strings.NewReader(h.become.Password + "\n")
			if h.become.Method == "sudo" {
				command = strings.Replace(command, "sudo ", "sudo -S -p '' ", 1)
			}
		}
	}
	output := fileSessionOutput{limit: maxPluginDiff}
	stderr := fileSessionOutput{limit: maxPluginDiff}
	session.Stdout, session.Stderr = &output, &stderr
	err = session.Run(command)
	if canceled := ctx.Err(); canceled != nil {
		err = canceled
	}
	if writes && (err != nil || output.truncated || stderr.truncated) {
		h.writes.Unconfirmed = true
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "", err
	}
	if output.truncated || stderr.truncated {
		return "", fmt.Errorf("remote plugin query output exceeds size limit")
	}
	if err != nil && stderr.data.Len() != 0 {
		err = fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.data.String()))
	}
	return output.data.String(), err
}

func (h *extensionHost) EnsureText(ctx context.Context, request extension.TextRequest) (extension.TextOutcome, error) {
	root, allowed := h.roots[request.Root]
	if !allowed {
		return extension.TextOutcome{}, fmt.Errorf("text.ensure root %q is not approved for this SSH host and effective identity", request.Root)
	}
	if request.Path == "." || !fs.ValidPath(request.Path) || strings.ContainsAny(request.Path, "\\\x00\n\r") {
		return extension.TextOutcome{}, fmt.Errorf("text.ensure path must be a relative file path without traversal")
	}
	if len(request.Content) > maxText || !utf8.ValidString(request.Content) || strings.ContainsRune(request.Content, 0) {
		return extension.TextOutcome{}, fmt.Errorf("text.ensure requires UTF-8 text of at most %d bytes", maxText)
	}
	remote := path.Join(root, request.Path)
	if h.become.Enabled {
		if !slices.Contains(h.grants, extension.TextEnsureBecome) {
			return extension.TextOutcome{}, fmt.Errorf("elevated text.ensure is not approved")
		}
		return h.ensurePrivilegedText(ctx, root, remote, request)
	}
	connection := h.conn.GetClient()
	if connection == nil {
		return extension.TextOutcome{}, fmt.Errorf("text.ensure requires SFTP")
	}
	user, err := h.query(ctx, "id -u", false)
	if err != nil {
		return extension.TextOutcome{}, err
	}
	uid, err := strconv.ParseUint(strings.TrimSpace(user), 10, 32)
	if err != nil {
		return extension.TextOutcome{}, fmt.Errorf("could not identify the SSH login user: %w", err)
	}
	client, err := sftp.NewClient(connection)
	if err != nil {
		return extension.TextOutcome{}, err
	}
	defer client.Close()
	if err := validateTextParents(client, root, path.Dir(remote), uint32(uid)); err != nil {
		return extension.TextOutcome{}, err
	}
	old, info, err := h.readText(ctx, client, remote, uint32(uid))
	if err != nil {
		return extension.TextOutcome{}, err
	}
	return h.finishText("text.ensure", remote, request, old, info != nil, func() (plugin.WriteOutcome, error) {
		return writeText(ctx, client, remote, request.Content, info)
	})
}

func (h *extensionHost) ensurePrivilegedText(ctx context.Context, root, remote string, request extension.TextRequest) (extension.TextOutcome, error) {
	if h.security == nil {
		return extension.TextOutcome{}, fmt.Errorf("elevated text.ensure requires transfer_security.allowed_directories")
	}
	security := *h.security
	security.MaxFileSize = min(transferLimit(h.security), maxText)
	if int64(len(request.Content)) > security.MaxFileSize {
		return extension.TextOutcome{}, fmt.Errorf("text.ensure content exceeds the project transfer size limit")
	}
	store, err := newPrivilegedFileStore(ctx, h.conn, h.become, &security)
	if err != nil {
		return extension.TextOutcome{}, err
	}
	if store == nil {
		return extension.TextOutcome{}, fmt.Errorf("expected a distinct effective identity for elevated text.ensure")
	}
	store.privateRoot = root
	prior, err := store.Snapshot(ctx, remote, FileAttributes{})
	if err != nil {
		return extension.TextOutcome{}, err
	}
	if !utf8.Valid(prior.Contents) || bytes.IndexByte(prior.Contents, 0) >= 0 {
		return extension.TextOutcome{}, fmt.Errorf("text.ensure requires an existing UTF-8 text file")
	}
	return h.finishText("text.ensure", remote, request, string(prior.Contents), prior.Exists, func() (plugin.WriteOutcome, error) {
		return store.WriteWithOutcome(ctx, remote, prior, FileAttributes{}, []byte(request.Content))
	})
}

func (h *extensionHost) finishText(capability, remote string, request extension.TextRequest, old string, exists bool, write func() (plugin.WriteOutcome, error)) (extension.TextOutcome, error) {
	if prior, ok := h.planned[remote]; ok {
		old, exists = prior, true
	}
	action := "update"
	switch {
	case !exists:
		action = "create"
	case old == request.Content:
		h.operation(capability, extension.OperationUnchanged, "")
		return extension.TextOutcome{Action: "unchanged"}, nil
	}
	if h.check {
		if h.planned == nil {
			h.planned = make(map[string]string)
		}
		h.planned[remote] = request.Content
		h.operation(capability, extension.OperationWouldChange, "")
	} else {
		writes, err := write()
		h.writes.Merge(writes)
		if err != nil {
			return extension.TextOutcome{}, err
		}
		h.operation(capability, extension.OperationApplied, "")
	}
	if h.diff {
		h.appendDiff(request.Path, old, request.Content, exists)
	}
	return extension.TextOutcome{Action: action, Applied: !h.check}, nil
}

func validateTextParents(client *sftp.Client, root, parent string, uid uint32) error {
	dir := "/"
	for _, segment := range strings.Split(strings.TrimPrefix(parent, "/"), "/") {
		dir = path.Join(dir, segment)
		info, err := client.Lstat(dir)
		if os.IsNotExist(err) {
			return fmt.Errorf("text.ensure parent directory %q must already exist", dir)
		}
		if err != nil {
			return err
		}
		attrs, ok := info.Sys().(*sftp.FileStat)
		if !info.IsDir() || !ok || (attrs.UID != 0 && attrs.UID != uid) {
			return fmt.Errorf("text.ensure requires trusted non-symlink parent directory %q", dir)
		}
		withinRoot := dir == root || strings.HasPrefix(dir, root+"/")
		if withinRoot {
			if attrs.UID != uid || info.Mode().Perm() != 0700 {
				return fmt.Errorf("text.ensure test directory %q must be owned by the SSH user and private (0700)", dir)
			}
		} else if info.Mode().Perm()&0022 != 0 && (attrs.UID != 0 || info.Mode()&os.ModeSticky == 0) {
			return fmt.Errorf("text.ensure refuses writable ancestor directory %q", dir)
		}
	}
	return nil
}

func (h *extensionHost) readText(ctx context.Context, client *sftp.Client, remote string, uid uint32) (string, os.FileInfo, error) {
	info, err := client.Lstat(remote)
	if os.IsNotExist(err) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	attrs, ok := info.Sys().(*sftp.FileStat)
	if !ok || attrs.UID != uid || !info.Mode().IsRegular() || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || info.Size() > maxText {
		return "", nil, fmt.Errorf("text.ensure requires a regular, size-limited file owned by the SSH user")
	}
	links, err := h.query(ctx, "LC_ALL=C stat -c %h -- "+util.ShellEscape(remote), false)
	if err != nil {
		return "", nil, err
	}
	if strings.TrimSpace(links) != "1" {
		return "", nil, fmt.Errorf("text.ensure refuses files with multiple hard links")
	}
	file, err := client.Open(remote)
	if err != nil {
		return "", nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxText+1))
	if err != nil {
		return "", nil, err
	}
	if len(data) > maxText || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", nil, fmt.Errorf("text.ensure refuses existing files outside its UTF-8 text or size limits")
	}
	return string(data), info, nil
}

func writeText(ctx context.Context, client *sftp.Client, remote, content string, previous os.FileInfo) (plugin.WriteOutcome, error) {
	if err := ctx.Err(); err != nil {
		return plugin.WriteOutcome{}, err
	}
	temp := path.Join(path.Dir(remote), ".fleetkite-text-"+rand.Text())
	file, err := client.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return plugin.WriteOutcome{}, err
	}
	defer client.Remove(temp)
	mode := os.FileMode(0600)
	if previous != nil {
		mode = previous.Mode().Perm()
	}
	err = file.Chmod(0600)
	if err == nil {
		_, err = file.Write([]byte(content))
	}
	if err == nil && previous != nil {
		before := previous.Sys().(*sftp.FileStat)
		var now os.FileInfo
		now, err = file.Stat()
		if err == nil {
			if attrs, ok := now.Sys().(*sftp.FileStat); !ok {
				err = fmt.Errorf("cannot verify temporary file ownership")
			} else if before.UID != attrs.UID || before.GID != attrs.GID {
				err = file.Chown(int(before.UID), int(before.GID))
			}
		}
	}
	if err == nil && mode != 0600 {
		err = file.Chmod(mode)
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return plugin.WriteOutcome{}, err
	}
	if err := ctx.Err(); err != nil {
		return plugin.WriteOutcome{}, err
	}
	// Only the final rename can change the destination. Never retry a
	// failed replacement with a weaker operation when its reply is lost.
	if previous == nil {
		// SFTP rename without overwrite preserves a concurrently created target.
		err = client.Rename(temp, remote)
	} else {
		if _, ok := client.HasExtension("posix-rename@openssh.com"); !ok {
			return plugin.WriteOutcome{}, fmt.Errorf("text.ensure update requires atomic replacement via SFTP posix-rename")
		}
		err = client.PosixRename(temp, remote)
	}
	return fileWriteOutcome(true, err), err
}

func (h *extensionHost) appendDiff(name, old, content string, exists bool) {
	if h.diffTruncated {
		return
	}
	const marker = "\n[plugin diff omitted or truncated due to size]\n"
	if (strings.Count(old, "\n")+2)*(strings.Count(content, "\n")+2) > 1<<20 || len(old)+len(content) > maxPluginDiff {
		h.diffs.WriteString(marker)
		h.diffTruncated = true
		return
	}
	if h.redact != nil {
		name, old, content = h.redact(name), h.redact(old), h.redact(content)
	}
	diff := util.GenerateUnifiedDiff(name, old, content)
	if diff == "" {
		switch {
		case !exists:
			diff = "--- /dev/null\n+++ b/" + name + "\n"
		default:
			diff = "[file bytes changed; textual diff unavailable after normalization or redaction]\n"
		}
	} else if exists && old == "" {
		diff = strings.Replace(diff, "--- /dev/null", "--- a/"+name, 1)
	}
	if content == "" && exists {
		diff = strings.Replace(diff, "+++ /dev/null", "+++ b/"+name, 1)
	}
	if h.diffs.Len()+len(diff)+len(marker) > maxPluginDiff {
		h.diffs.WriteString(marker)
		h.diffTruncated = true
		return
	}
	h.diffs.WriteString(diff)
}
