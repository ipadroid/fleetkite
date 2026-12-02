package util

import (
	"crypto/md5"
	"fmt"
	"io"
	"os"

	"github.com/pkg/sftp"
)

// GetFileHash calculates MD5 hash of a local file
func GetFileHash(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()

	hash := md5.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}

	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

// GetRemoteFileHash calculates MD5 hash of a remote file via SFTP
func GetRemoteFileHash(sftpClient *sftp.Client, remotePath string) (string, error) {
	remoteFile, err := sftpClient.Open(remotePath)
	if err != nil {
		return "", err
	}
	defer remoteFile.Close()

	hash := md5.New()
	if _, err := io.Copy(hash, remoteFile); err != nil {
		return "", err
	}

	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

// GetStringHash calculates MD5 hash of a string
func GetStringHash(content string) string {
	hash := md5.Sum([]byte(content))
	return fmt.Sprintf("%x", hash)
}
