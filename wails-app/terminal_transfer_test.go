package main

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type interruptingTerminalWriter struct{ terminalTransferFile }

func (w interruptingTerminalWriter) Write(p []byte) (int, error) {
	n, err := w.terminalTransferFile.Write(p[:min(4, len(p))])
	return n, errors.Join(err, fs.ErrClosed)
}

func TestTerminalTransferResumesDirectory(t *testing.T) {
	source := filepath.Join(t.TempDir(), "source")
	if err := os.MkdirAll(filepath.Join(source, "nested", "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	payload := bytes.Repeat([]byte("fleetkite"), 40000)
	if err := os.WriteFile(filepath.Join(source, "nested", "payload"), payload, 0600); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(t.TempDir(), "copy")
	interrupted := localTerminalFS
	interrupted.open = func(name string, flags int) (terminalTransferFile, error) {
		f, err := localTerminalFS.open(name, flags)
		return interruptingTerminalWriter{f}, err
	}
	err := transferTerminalPath(t.Context(), localTerminalFS, interrupted, filepath.ToSlash(source), filepath.ToSlash(destination), "test", false)
	if !errors.Is(err, fs.ErrClosed) {
		t.Fatalf("expected interrupted transfer, got %v", err)
	}
	if _, err := os.Stat(destination); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("partial directory was published: %v", err)
	}
	staging, err := filepath.Glob(filepath.Join(filepath.Dir(destination), ".fleetkite-part-*", "nested", "payload"))
	if err != nil || len(staging) != 1 {
		t.Fatalf("staging files: %v %v", staging, err)
	}
	partial, err := os.ReadFile(staging[0])
	if err != nil || !bytes.Equal(partial, payload[:4]) {
		t.Fatalf("invalid partial: %q %v", partial, err)
	}
	if err := os.WriteFile(staging[0], []byte("wrong"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := transferTerminalPath(t.Context(), localTerminalFS, localTerminalFS, filepath.ToSlash(source), filepath.ToSlash(destination), "test", false); err == nil || !strings.Contains(err.Error(), "partial data differs") {
		t.Fatalf("modified partial was accepted: %v", err)
	}
	if err := os.WriteFile(staging[0], partial, 0600); err != nil {
		t.Fatal(err)
	}
	var phases []string
	var maxBytes int64
	if err := transferTerminalPathWithProgress(
		t.Context(),
		localTerminalFS,
		localTerminalFS,
		filepath.ToSlash(source),
		filepath.ToSlash(destination),
		"test",
		false,
		func(p terminalTransferProgress) {
			phases = append(phases, p.Phase)
			if p.TransferredBytes > maxBytes {
				maxBytes = p.TransferredBytes
			}
		},
	); err != nil {
		t.Fatal(err)
	}
	if maxBytes != int64(len(payload)) {
		t.Fatalf("expected progress max bytes %d, got %d", len(payload), maxBytes)
	}
	hasVerifying := false
	for _, phase := range phases {
		if phase == "verifying" {
			hasVerifying = true
			break
		}
	}
	if !hasVerifying {
		t.Fatalf("expected verifying phase during resume, got %v", phases)
	}
	data, err := os.ReadFile(filepath.Join(destination, "nested", "payload"))
	if err != nil || !bytes.Equal(data, payload) {
		t.Fatalf("completed file differs: %v", err)
	}
	if info, err := os.Stat(filepath.Join(destination, "nested", "empty")); err != nil || !info.IsDir() {
		t.Fatalf("missing empty directory: %v", err)
	}
}

func TestTerminalTransferProgressCancelAndManager(t *testing.T) {
	source := filepath.Join(t.TempDir(), "big.bin")
	payload := bytes.Repeat([]byte("0123456789abcdef"), 65536) // 1 MiB
	if err := os.WriteFile(source, payload, 0600); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(t.TempDir(), "big-copy.bin")

	ctx, cancel := context.WithCancel(t.Context())
	var updates []terminalTransferProgress
	err := transferTerminalPathWithProgress(
		ctx,
		localTerminalFS,
		localTerminalFS,
		filepath.ToSlash(source),
		filepath.ToSlash(destination),
		"cancel-test",
		true,
		func(p terminalTransferProgress) {
			updates = append(updates, p)
			if p.Phase == "transferring" && p.TransferredBytes > 0 {
				cancel()
			}
		},
	)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if _, statErr := os.Stat(destination); !errors.Is(statErr, fs.ErrNotExist) {
		t.Fatalf("cancelled transfer should not publish destination: %v", statErr)
	}

	var (
		mu      sync.Mutex
		emitted []TerminalTransfer
	)
	mgr := newTerminalTransferManager(func(tr TerminalTransfer) {
		mu.Lock()
		emitted = append(emitted, tr)
		mu.Unlock()
	})
	_, taskCancel := context.WithCancel(context.Background())
	cancelled := false
	task := mgr.create("tok-1", "download", "big.bin", "/tmp/big.bin", destination, int64(len(payload)), func() {
		cancelled = true
		taskCancel()
	})
	if err := mgr.dismiss(task.ID); err == nil {
		t.Fatal("active transfer should not be dismissible")
	}
	mgr.updateProgress(task.ID, terminalTransferProgress{
		Phase:            "transferring",
		TransferredBytes: 512 * 1024,
		TotalBytes:       int64(len(payload)),
		FilesDone:        0,
		FilesTotal:       1,
	})
	if err := mgr.cancel(task.ID); err != nil || !cancelled {
		t.Fatalf("cancel failed: err=%v cancelled=%v", err, cancelled)
	}
	mgr.finish(task.ID, "cancelled", nil)
	if items := mgr.list("tok-1"); len(items) != 1 || items[0].Phase != "cancelled" {
		t.Fatalf("unexpected listed transfers: %+v", items)
	}
	if err := mgr.dismiss(task.ID); err != nil {
		t.Fatalf("dismiss failed: %v", err)
	}
	if items := mgr.list("tok-1"); len(items) != 0 {
		t.Fatalf("expected empty list after dismiss, got %+v", items)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(emitted) < 3 {
		t.Fatalf("expected emitted lifecycle snapshots, got %d", len(emitted))
	}
}
