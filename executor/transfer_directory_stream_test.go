package executor

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDirectoryArchiveContainsOnlyChangedMembers(t *testing.T) {
	entries := []directoryTransferEntry{
		{dir: true, changed: true, remote: "/var/tmp/site"},
		{changed: true, remote: "/var/tmp/site/a b", mode: 0640, data: []byte("changed\n")},
		{remote: "/var/tmp/site/prior", data: []byte("unchanged\n")},
	}
	var packed bytes.Buffer
	if err := writeDirectoryArchive(t.Context(), &packed, entries, false); err != nil {
		t.Fatal(err)
	}
	reader, err := gzip.NewReader(&packed)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	archive := tar.NewReader(reader)
	first, err := archive.Next()
	if err != nil || first.Name != "1" {
		t.Fatalf("first entry %+v, %v", first, err)
	}
	manifest, err := archive.Next()
	data, readErr := io.ReadAll(archive)
	if err != nil || readErr != nil || manifest.Name != "manifest" || bytes.Contains(data, []byte("prior")) ||
		!bytes.Contains(data, []byte("stream\x00/var/tmp/site/a b\x00\x000640\x001\x00")) {
		t.Fatalf("unexpected manifest %q, %v, %v", data, err, readErr)
	}
	if _, err := archive.Next(); err != io.EOF {
		t.Fatalf("unexpected extra archive member: %v", err)
	}
}

func TestDirectoryStreamRejectsTruncatedGzipBeforeApplyingOnLinux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("remote helper targets Linux")
	}
	root := t.TempDir()
	destination := filepath.Join(root, "stream target")
	var packed bytes.Buffer
	if err := writeDirectoryArchive(t.Context(), &packed, []directoryTransferEntry{
		{changed: true, remote: destination, mode: 0640, data: []byte("never partially apply\n")},
	}, false); err != nil {
		t.Fatal(err)
	}
	helper := strings.Replace(directoryStreamHelper, "/tmp/.fleetkite-directory.", filepath.Join(root, ".fleetkite-directory."), 1)
	command := exec.CommandContext(t.Context(), "/bin/bash", "-c", helper, "fleetkite", privilegedFileHelper, "1024")
	command.Stdin = bytes.NewReader(packed.Bytes()[:packed.Len()-4])
	out, err := command.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "unexpected end of file") {
		t.Fatalf("truncated archive returned %v: %s", err, out)
	}
	if _, err := os.Lstat(destination); !os.IsNotExist(err) {
		t.Fatalf("truncated archive modified destination: %v", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("truncated archive left a staging directory: %v %v", entries, err)
	}
}
