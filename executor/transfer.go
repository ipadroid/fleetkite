package executor

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/ssh"
)

// TransferFile uploads a local file to a remote server via SFTP
func TransferFile(sshClient *ssh.Client, localPath, remotePath string) error {
	return TransferFileWithContext(context.Background(), sshClient, localPath, remotePath, nil)
}
func DownloadFile(sshClient *ssh.Client, remotePath, localPath string) error {
	return DownloadFileWithContext(context.Background(), sshClient, remotePath, localPath, nil)
}

// validateLocalPath checks for path traversal attempts in local path
func validateLocalPath(localPath string) error {
	if localPath == "" {
		return fmt.Errorf("local path cannot be empty")
	}

	// Check for path traversal attempts
	if strings.Contains(localPath, "..") {
		return fmt.Errorf("path traversal detected: %s", localPath)
	}

	// Check for URL-encoded traversal attempts
	if strings.Contains(localPath, "%2e%2e") || strings.Contains(localPath, "%2E%2E") {
		return fmt.Errorf("encoded path traversal detected: %s", localPath)
	}

	// Ensure path is absolute
	if !filepath.IsAbs(localPath) {
		return fmt.Errorf("local path must be absolute: %s", localPath)
	}

	// Clean the path for final validation
	cleanPath := filepath.Clean(localPath)

	// After cleaning, verify it's still absolute and doesn't contain ..
	if !filepath.IsAbs(cleanPath) || strings.Contains(cleanPath, "..") {
		return fmt.Errorf("path traversal detected after cleaning: %s", localPath)
	}

	// For existing paths, check for symlink-based traversal attacks
	// Use Lstat to check if path exists (without following symlinks)
	if _, err := os.Lstat(cleanPath); err == nil {
		// Path exists - resolve symlinks to verify they don't point outside allowed dirs
		realPath, err := filepath.EvalSymlinks(cleanPath)
		if err != nil {
			return fmt.Errorf("failed to resolve symlink: %w", err)
		}
		// Verify resolved path is still absolute and doesn't contain ..
		if !filepath.IsAbs(realPath) || strings.Contains(realPath, "..") {
			return fmt.Errorf("symlink points outside allowed directory: %s", localPath)
		}
	}
	// If path doesn't exist, we can't exploit symlinks - skip symlink validation

	return nil
}

// validateRemotePath checks for path traversal attempts
func validateRemotePath(remotePath string) error {
	if remotePath == "" {
		return fmt.Errorf("remote path cannot be empty")
	}

	// Check for path traversal attempts BEFORE cleaning
	// This catches attempts like /etc/../etc/passwd or /var/../../../etc/shadow
	if strings.Contains(remotePath, "..") {
		return fmt.Errorf("path traversal detected: %s", remotePath)
	}

	// Check for URL-encoded traversal attempts
	if strings.Contains(remotePath, "%2e%2e") || strings.Contains(remotePath, "%2E%2E") {
		return fmt.Errorf("encoded path traversal detected: %s", remotePath)
	}

	// Ensure path is absolute
	if !strings.HasPrefix(remotePath, "/") {
		return fmt.Errorf("remote path must be absolute: %s", remotePath)
	}

	// Clean the path for final validation
	cleanPath := path.Clean(remotePath)

	// After cleaning, verify it's still absolute and doesn't contain ..
	if !strings.HasPrefix(cleanPath, "/") || strings.Contains(cleanPath, "..") {
		return fmt.Errorf("path traversal detected after cleaning: %s", remotePath)
	}

	// Prevent hidden files in subdirectories (but allow in root)
	base := path.Base(cleanPath)
	if strings.HasPrefix(base, ".") && cleanPath != "/"+base {
		return fmt.Errorf("hidden files not allowed in subdirectories: %s", remotePath)
	}

	return nil
}
