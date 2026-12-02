package executor

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func transferLimit(security *config.TransferSecurityConfig) int64 {
	if security != nil && security.MaxFileSize > 0 {
		return security.MaxFileSize
	}
	return 100 * 1024 * 1024
}

// remoteTransferPath resolves existing ancestors on the remote machine, including
// symlinks. Local filesystem state is irrelevant to a remote destination.
func remoteTransferPath(client *sftp.Client, remote string, security *config.TransferSecurityConfig) (string, error) {
	if err := validateRemotePath(remote); err != nil {
		return "", err
	}
	resolved, err := canonicalRemotePath(client, remote)
	if err != nil {
		return "", err
	}

	if security != nil && len(security.AllowedDirectories) > 0 {
		allowed := false
		for _, dir := range security.AllowedDirectories {
			if !path.IsAbs(dir) {
				return "", fmt.Errorf("allowed directory must be absolute")
			}
			// Resolve the allowlist too, so an administrator can deliberately allow a symlink.
			base, err := canonicalRemotePath(client, path.Clean(dir))
			if err != nil {
				base = path.Clean(dir)
			}
			if resolved == base || strings.HasPrefix(resolved, strings.TrimSuffix(base, "/")+"/") {
				allowed = true
				break
			}
		}
		if !allowed {
			return "", fmt.Errorf("remote path is outside allowed directories")
		}
	}
	return resolved, nil
}
func transferClient(ctx context.Context, client *ssh.Client) (*sftp.Client, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if client == nil {
		return nil, nil, fmt.Errorf("SSH client is required")
	}
	// Closing the transport interrupts even a blocked subsystem handshake.
	stop := context.AfterFunc(ctx, func() { client.Close() })
	ftp, err := sftp.NewClient(client)
	if err != nil {
		stop()
		return nil, nil, err
	}
	return ftp, func() { stop(); ftp.Close() }, nil
}
func copyLimited(dst io.Writer, src io.Reader, limit int64) error {
	n, err := io.Copy(dst, io.LimitReader(src, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return fmt.Errorf("file exceeds maximum transfer size (%d bytes)", limit)
	}
	return nil
}
func TransferFileWithContext(ctx context.Context, client *ssh.Client, local, remote string, security *config.TransferSecurityConfig) error {
	if err := validateRemotePath(remote); err != nil {
		return err
	}
	f, err := os.Open(local)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() > transferLimit(security) {
		return fmt.Errorf("file exceeds maximum transfer size")
	}
	ftp, close, err := transferClient(ctx, client)
	if err != nil {
		return err
	}
	defer close()
	destination, err := remoteTransferPath(ftp, remote, security)
	if err != nil {
		return err
	}
	if err = ftp.MkdirAll(path.Dir(destination)); err != nil {
		return err
	}
	// A random sibling avoids truncating the old destination on a failed copy.
	nonce, err := os.CreateTemp("", "mini-transfer-*")
	if err != nil {
		return err
	}
	name := filepath.Base(nonce.Name())
	nonce.Close()
	os.Remove(nonce.Name())
	temporary := path.Join(path.Dir(destination), "."+name)
	out, err := ftp.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
	if err != nil {
		return err
	}
	defer ftp.Remove(temporary)
	err = copyLimited(out, f, transferLimit(security))
	if err == nil {
		err = out.Chmod(info.Mode().Perm())
	}
	closeErr := out.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err = ftp.PosixRename(temporary, destination); err != nil {
		return ftp.Rename(temporary, destination)
	}
	return nil
}
func DownloadFileWithContext(ctx context.Context, client *ssh.Client, remote, local string, security *config.TransferSecurityConfig) error {
	if err := validateRemotePath(remote); err != nil {
		return err
	}
	if strings.Contains(local, "..") {
		return fmt.Errorf("local path traversal detected")
	}
	destination, err := filepath.Abs(local)
	if err != nil {
		return err
	}
	ftp, close, err := transferClient(ctx, client)
	if err != nil {
		return err
	}
	defer close()
	source, err := remoteTransferPath(ftp, remote, security)
	if err != nil {
		return err
	}
	in, err := ftp.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if info.Size() > transferLimit(security) {
		return fmt.Errorf("file exceeds maximum transfer size")
	}
	if err = os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
		return err
	}
	out, err := os.CreateTemp(filepath.Dir(destination), ".mini-download-*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	err = copyLimited(out, in, transferLimit(security))
	if err == nil {
		err = out.Chmod(info.Mode().Perm())
	}
	closeErr := out.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return os.Rename(out.Name(), destination)
}

// Resolve each component explicitly: SFTP servers differ in whether REALPATH
// follows symlinks. An allowlist must never depend on that server-specific detail.
func canonicalRemotePath(client *sftp.Client, name string) (string, error) {
	pending := strings.Split(strings.TrimPrefix(path.Clean(name), "/"), "/")
	current := "/"
	links := 0
	for len(pending) > 0 {
		component := pending[0]
		pending = pending[1:]
		if component == "" || component == "." {
			continue
		}
		if component == ".." {
			current = path.Dir(current)
			continue
		}
		candidate := path.Join(current, component)
		info, err := client.Lstat(candidate)
		if os.IsNotExist(err) {
			return path.Join(append([]string{candidate}, pending...)...), nil
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			links++
			if links > 40 {
				return "", fmt.Errorf("too many remote symbolic links")
			}
			target, err := client.ReadLink(candidate)
			if err != nil {
				return "", err
			}
			if path.IsAbs(target) {
				current = "/"
			}
			pending = append(strings.Split(target, "/"), pending...)
		} else {
			current = candidate
		}
	}
	return current, nil
}
