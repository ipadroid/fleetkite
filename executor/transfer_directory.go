package executor

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/pkg/sftp"
)

const maxDirectoryEntries = 4096

type directoryTransferEntry struct {
	local, remote string
	dir, changed  bool
	mode          os.FileMode
	data          []byte
	prior         FileSnapshot
}

// TransferDirectory plans the complete upload before applying per-file atomic
// replacements. It does not delete unrelated destination entries.
func TransferDirectory(ctx context.Context, conn plugin.ServerConnection, privileged *PrivilegedFileStore,
	workspace, local, remote string, excludes []string, security *config.TransferSecurityConfig, compressed bool) (int, error) {
	if err := validateRemotePath(remote); err != nil {
		return 0, err
	}
	if remote == "/" || path.Clean(remote) != remote || strings.ContainsAny(remote, "\x00\r\n") {
		return 0, fmt.Errorf("recursive upload requires a normalized absolute destination below /")
	}
	if workspace == "" {
		return 0, fmt.Errorf("recursive upload requires a workspace")
	}
	source, err := filepath.Rel(workspace, local)
	if err != nil || !filepath.IsLocal(source) {
		return 0, fmt.Errorf("recursive upload source must be within the workspace")
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	for name := source; name != "."; name = filepath.Dir(name) {
		info, err := root.Lstat(name)
		if err != nil {
			return 0, err
		}
		if !info.IsDir() {
			return 0, fmt.Errorf("recursive upload source must be a directory without symlinks")
		}
	}
	entries, err := planDirectoryTransfer(ctx, root, source, remote, excludes, transferLimit(security))
	if err != nil {
		return 0, err
	}
	if privileged != nil {
		return transferPrivilegedDirectory(ctx, privileged, entries, compressed)
	}
	session, err := conn.NewSession()
	if err != nil {
		return 0, err
	}
	output, err := plugin.CombinedOutputContext(ctx, session, "id -u")
	session.Close()
	if err != nil {
		return 0, fmt.Errorf("cannot identify recursive upload user: %w", err)
	}
	uid, err := strconv.ParseUint(strings.TrimSpace(string(output)), 10, 32)
	if err != nil {
		return 0, fmt.Errorf("invalid recursive upload user ID")
	}
	return transferSFTPDirectory(ctx, conn, entries, security, uint32(uid), compressed)
}

func planDirectoryTransfer(ctx context.Context, root *os.Root, source, remote string, excludes []string, limit int64) ([]directoryTransferEntry, error) {
	for _, pattern := range excludes {
		if _, err := path.Match(pattern, ""); err != nil || pattern == "" {
			return nil, fmt.Errorf("invalid recursive transfer exclude pattern")
		}
	}
	entries := make([]directoryTransferEntry, 0)
	total := int64(0)
	err := fs.WalkDir(root.FS(), filepath.ToSlash(source), func(name string, child fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		relative, err := filepath.Rel(source, filepath.FromSlash(name))
		if err != nil {
			return err
		}
		if relative != "." && ExcludedTransferPath(filepath.ToSlash(relative), excludes) {
			if child.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if len(entries) >= maxDirectoryEntries {
			return fmt.Errorf("recursive upload exceeds %d entries", maxDirectoryEntries)
		}
		if strings.ContainsAny(relative, "\\\r\n") || !filepath.IsLocal(relative) {
			return fmt.Errorf("unsafe path in recursive upload")
		}
		info, err := child.Info()
		if err != nil {
			return err
		}
		entry := directoryTransferEntry{local: filepath.FromSlash(name), remote: path.Join(remote, filepath.ToSlash(relative)),
			dir: info.IsDir(), mode: info.Mode().Perm()}
		if !entry.dir {
			if !info.Mode().IsRegular() || info.Size() > limit-total {
				return fmt.Errorf("recursive source contains a link, nonregular entry or exceeds the transfer size limit")
			}
			file, err := root.Open(entry.local)
			if err != nil {
				return err
			}
			current, err := file.Stat()
			if err == nil && !os.SameFile(info, current) {
				err = fmt.Errorf("recursive source changed while being read")
			}
			if err == nil {
				entry.data, err = io.ReadAll(io.LimitReader(file, limit-total+1))
			}
			file.Close()
			if err != nil {
				return err
			}
			total += int64(len(entry.data))
			if total > limit {
				return fmt.Errorf("recursive upload exceeds transfer size limit")
			}
		}
		entries = append(entries, entry)
		return nil
	})
	return entries, err
}

func ExcludedTransferPath(relative string, patterns []string) bool {
	for _, pattern := range patterns {
		target := relative
		if !strings.Contains(pattern, "/") {
			target = path.Base(relative)
		}
		match, _ := path.Match(pattern, target)
		if match {
			return true
		}
	}
	return false
}

func transferPrivilegedDirectory(ctx context.Context, store *PrivilegedFileStore, entries []directoryTransferEntry, compressed bool) (int, error) {
	preview := context.WithValue(ctx, plugin.ContextKeyCheckMode, true)
	pendingDirs := make(map[string]bool)
	count := 0
	for i := range entries {
		entry := &entries[i]
		if err := store.validate(entry.remote, FileAttributes{}); err != nil {
			return 0, err
		}
		if pendingDirs[path.Dir(entry.remote)] {
			entry.changed = true
			entry.prior.Identity = "missing"
		} else if entry.dir {
			var err error
			entry.changed, err = store.Manage(preview, entry.remote, "directory", FileAttributes{})
			if err != nil {
				return 0, err
			}
		} else {
			var err error
			entry.prior, err = store.Snapshot(ctx, entry.remote, FileAttributes{})
			if err != nil {
				return 0, err
			}
			entry.changed = !entry.prior.Exists || !bytes.Equal(entry.prior.Contents, entry.data)
			entry.prior.Contents = nil
		}
		if entry.changed {
			count++
			pendingDirs[entry.remote] = entry.dir
		}
	}
	if plugin.IsCheckMode(ctx) || count == 0 {
		return count, nil
	}
	if compressed {
		return count, streamDirectory(ctx, store.conn, store, entries, transferLimit(store.security))
	}
	for _, entry := range entries {
		if !entry.changed {
			continue
		}
		if entry.dir {
			if _, err := store.Manage(ctx, entry.remote, "directory", FileAttributes{}); err != nil {
				return 0, err
			}
		} else if err := store.Write(ctx, entry.remote, entry.prior, FileAttributes{}, entry.data); err != nil {
			return 0, err
		}
	}
	return count, nil
}

func transferSFTPDirectory(ctx context.Context, conn plugin.ServerConnection, entries []directoryTransferEntry, security *config.TransferSecurityConfig, uid uint32, compressed bool) (int, error) {
	ftp, close, err := transferClient(ctx, conn.GetClient())
	if err != nil {
		return 0, err
	}
	defer close()
	count := 0
	for i := range entries {
		entry := &entries[i]
		if err := verifyDirectoryRemotePath(ftp, entry.remote, security, uid); err != nil {
			return 0, err
		}
		info, err := ftp.Lstat(entry.remote)
		switch {
		case os.IsNotExist(err):
			entry.changed = true
		case err != nil:
			return 0, err
		case entry.dir && !info.IsDir(), !entry.dir && !info.Mode().IsRegular():
			return 0, fmt.Errorf("remote entry has an incompatible file type")
		case !entry.dir:
			entry.changed, err = sftpFileDiffers(ftp, entry, info)
			if err != nil {
				return 0, err
			}
		}
		if entry.changed {
			count++
		}
	}
	if plugin.IsCheckMode(ctx) || count == 0 {
		return count, nil
	}
	if compressed {
		return count, streamDirectory(ctx, conn, nil, entries, transferLimit(security))
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if !entry.changed {
			continue
		}
		if err := verifyDirectoryRemotePath(ftp, entry.remote, security, uid); err != nil {
			return 0, err
		}
		if entry.dir {
			// SFTP Mkdir relies on the server umask. Create a private
			// directory from the first instant it exists.
			session, err := conn.NewSession()
			if err != nil {
				return 0, err
			}
			_, err = plugin.CombinedOutputContext(ctx, session, "mkdir -m 0700 -- "+util.ShellEscape(entry.remote))
			session.Close()
			if err != nil {
				return 0, fmt.Errorf("create private upload directory: %w", err)
			}
		} else if err := uploadDirectoryMember(ftp, entry); err != nil {
			return 0, err
		}
	}
	return count, nil
}

func verifyDirectoryRemotePath(ftp *sftp.Client, remote string, security *config.TransferSecurityConfig, uid uint32) error {
	canonical, err := remoteTransferPath(ftp, remote, security)
	if err != nil {
		return err
	}
	if canonical != remote {
		return fmt.Errorf("remote recursive upload cannot traverse symbolic links")
	}
	for dir := path.Dir(remote); dir != "/"; dir = path.Dir(dir) {
		info, err := ftp.Lstat(dir)
		if os.IsNotExist(err) {
			continue // Missing parents will be created in traversal order.
		}
		if err != nil {
			return err
		}
		stat, ok := info.Sys().(*sftp.FileStat)
		if !ok || !info.IsDir() || (stat.UID != 0 && stat.UID != uid) {
			return fmt.Errorf("remote recursive upload parent is not controlled by root or the SSH user")
		}
		if info.Mode().Perm()&0022 != 0 {
			sharedTemporary := (dir == "/tmp" || dir == "/var/tmp") && stat.UID == 0 && info.Mode()&os.ModeSticky != 0
			if !sharedTemporary {
				return fmt.Errorf("remote recursive upload parent is writable by other users")
			}
		}
	}
	return nil
}

func sftpFileDiffers(ftp *sftp.Client, entry *directoryTransferEntry, info os.FileInfo) (bool, error) {
	if info.Size() != int64(len(entry.data)) || info.Mode().Perm() != entry.mode {
		return true, nil
	}
	file, err := ftp.Open(entry.remote)
	if err != nil {
		return false, err
	}
	defer file.Close()
	old, err := io.ReadAll(io.LimitReader(file, int64(len(entry.data))+1))
	return !bytes.Equal(old, entry.data), err
}

func uploadDirectoryMember(ftp *sftp.Client, entry directoryTransferEntry) error {
	tmp := path.Join(path.Dir(entry.remote), ".fleetkite-"+rand.Text())
	file, err := ftp.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_EXCL)
	if err != nil {
		return err
	}
	defer ftp.Remove(tmp)
	defer file.Close()
	if err := file.Chmod(0600); err != nil {
		return err
	}
	if _, err := file.Write(entry.data); err != nil {
		return err
	}
	if err := file.Chmod(entry.mode); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return ftp.PosixRename(tmp, entry.remote)
}
