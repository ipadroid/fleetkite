package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/pkg/sftp"
)

type terminalTransferFile interface {
	io.ReadWriter
	Stat() (fs.FileInfo, error)
	Close() error
}

type terminalTransferFS struct {
	stat   func(string) (fs.FileInfo, error)
	read   func(string) ([]fs.FileInfo, error)
	open   func(string, int) (terminalTransferFile, error)
	mkdir  func(string) error
	rename func(string, string) error
}

// terminalTransferProgress 描述单次传输过程中的实时进度快照。
type terminalTransferProgress struct {
	Phase            string
	TransferredBytes int64
	TotalBytes       int64
	FilesDone        int
	FilesTotal       int
}

type terminalTransferProgressFunc func(terminalTransferProgress)

var localTerminalFS = terminalTransferFS{
	stat: os.Lstat,
	read: func(dir string) ([]fs.FileInfo, error) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		result := make([]fs.FileInfo, 0, len(entries))
		for _, entry := range entries {
			info, err := entry.Info()
			if err != nil {
				return nil, err
			}
			result = append(result, info)
		}
		return result, nil
	},
	open:   func(name string, flags int) (terminalTransferFile, error) { return os.OpenFile(name, flags, 0600) },
	mkdir:  func(dir string) error { return os.Mkdir(dir, 0700) },
	rename: os.Rename,
}

func remoteTerminalFS(client *sftp.Client) terminalTransferFS {
	return terminalTransferFS{stat: client.Lstat, read: client.ReadDir, rename: client.Rename, mkdir: client.Mkdir,
		open: func(name string, flags int) (terminalTransferFile, error) {
			file, err := client.OpenFile(name, flags)
			if err != nil {
				return nil, err
			}
			if flags&os.O_EXCL != 0 {
				if err := file.Chmod(0600); err != nil {
					_ = file.Close()
					return nil, err
				}
			}
			return file, nil
		},
	}
}

var terminalTransferReservations sync.Map

type terminalTransferEntry struct {
	relative string
	info     fs.FileInfo
}

func captureTerminalTree(ctx context.Context, source terminalTransferFS, root string) ([]terminalTransferEntry, string, error) {
	var items []terminalTransferEntry
	hash := sha256.New()
	var visit func(string, int) error
	visit = func(rel string, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(items) >= 10000 || depth >= 64 {
			return errors.New("directory exceeds the supported transfer size or depth")
		}
		name := path.Join(root, rel)
		info, err := source.stat(name)
		if err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("only regular files and directories can be transferred: %q", rel)
		}
		items = append(items, terminalTransferEntry{rel, info})
		fmt.Fprintf(hash, "%q:%d:%d:%t\n", rel, info.Size(), info.ModTime().UnixNano(), info.IsDir())
		if !info.IsDir() {
			return nil
		}
		children, err := source.read(name)
		if err != nil {
			return err
		}
		sort.Slice(children, func(i, j int) bool { return children[i].Name() < children[j].Name() })
		for _, child := range children {
			name := child.Name()
			if !validRemoteName(name) || strings.Contains(name, "\\") || !filepath.IsLocal(name) || filepath.Base(name) != name {
				return fmt.Errorf("unsupported file name %q", name)
			}
			if err := visit(path.Join(rel, name), depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	err := visit("", 0)
	return items, fmt.Sprintf("%x", hash.Sum(nil)), err
}

// Staging stays beside the destination so the completed file or directory can be renamed in place.
func transferTerminalPath(ctx context.Context, source, dest terminalTransferFS, sourcePath, destPath, scope string, replaceFile bool) error {
	return transferTerminalPathWithProgress(ctx, source, dest, sourcePath, destPath, scope, replaceFile, nil)
}

func transferTerminalPathWithProgress(
	ctx context.Context,
	source, dest terminalTransferFS,
	sourcePath, destPath, scope string,
	replaceFile bool,
	onProgress terminalTransferProgressFunc,
) error {
	report := func(p terminalTransferProgress) {
		if onProgress != nil {
			onProgress(p)
		}
	}
	key := scope + "\x00" + destPath
	if _, busy := terminalTransferReservations.LoadOrStore(key, struct{}{}); busy {
		return errors.New("another transfer is using this destination")
	}
	defer terminalTransferReservations.Delete(key)

	report(terminalTransferProgress{Phase: "scanning"})
	items, fingerprint, err := captureTerminalTree(ctx, source, sourcePath)
	if err != nil {
		return err
	}

	var totalBytes int64
	filesTotal := 0
	for _, item := range items {
		if !item.info.IsDir() {
			totalBytes += item.info.Size()
			filesTotal++
		}
	}

	isDirectory := items[0].info.IsDir()
	checkDestination := func() error {
		info, err := dest.stat(destPath)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if replaceFile && !isDirectory && info.Mode().IsRegular() {
			return nil
		}
		return fmt.Errorf("destination already exists: %q", path.Base(destPath))
	}
	if err := checkDestination(); err != nil {
		return err
	}
	identity := sha256.Sum256([]byte(scope + "\x00" + sourcePath + "\x00" + destPath + "\x00" + fingerprint))
	staging := path.Join(path.Dir(destPath), fmt.Sprintf(".fleetkite-part-%x", identity[:16]))

	var completedBytes int64
	filesDone := 0
	report(terminalTransferProgress{
		Phase:            "transferring",
		TransferredBytes: 0,
		TotalBytes:       totalBytes,
		FilesDone:        0,
		FilesTotal:       filesTotal,
	})

	for _, item := range items {
		target := path.Join(staging, item.relative)
		if item.info.IsDir() {
			info, err := dest.stat(target)
			if errors.Is(err, fs.ErrNotExist) {
				if err := dest.mkdir(target); err != nil {
					return err
				}
			} else if err != nil {
				return err
			} else if !info.IsDir() {
				return fmt.Errorf("invalid partial directory: %q", target)
			}
			continue
		}
		baseBytes := completedBytes
		fileProgress := func(phase string, fileBytes int64) {
			report(terminalTransferProgress{
				Phase:            phase,
				TransferredBytes: baseBytes + fileBytes,
				TotalBytes:       totalBytes,
				FilesDone:        filesDone,
				FilesTotal:       filesTotal,
			})
		}
		if err := stageTerminalFile(ctx, source, dest, path.Join(sourcePath, item.relative), target, item.info, fileProgress); err != nil {
			return err
		}
		completedBytes += item.info.Size()
		filesDone++
		report(terminalTransferProgress{
			Phase:            "transferring",
			TransferredBytes: completedBytes,
			TotalBytes:       totalBytes,
			FilesDone:        filesDone,
			FilesTotal:       filesTotal,
		})
	}
	_, current, err := captureTerminalTree(ctx, source, sourcePath)
	if err != nil {
		return err
	}
	if current != fingerprint {
		return errors.New("source changed during transfer; select it again to start a new transfer")
	}
	// A partially completed directory may contain only entries present in the source.
	stagedItems, _, err := captureTerminalTree(ctx, dest, staging)
	if err != nil {
		return err
	}
	if len(stagedItems) != len(items) {
		return errors.New("unexpected files in the partial transfer")
	}
	for i, staged := range stagedItems {
		if staged.relative != items[i].relative || staged.info.IsDir() != items[i].info.IsDir() ||
			!staged.info.IsDir() && staged.info.Size() != items[i].info.Size() {
			return errors.New("partial transfer does not match the source")
		}
	}
	if err := checkDestination(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return dest.rename(staging, destPath)
}

func stageTerminalFile(
	ctx context.Context,
	src, dst terminalTransferFS,
	source, target string,
	expected fs.FileInfo,
	onFileProgress func(phase string, fileBytes int64),
) error {
	before, err := src.stat(source)
	if err != nil {
		return err
	}
	if !before.Mode().IsRegular() || before.Size() != expected.Size() || !before.ModTime().Equal(expected.ModTime()) {
		return errors.New("source file changed during transfer")
	}
	reader, err := src.open(source, os.O_RDONLY)
	if err != nil {
		return err
	}
	defer reader.Close()
	info, err := dst.stat(target)
	flags := os.O_RDWR
	if errors.Is(err, fs.ErrNotExist) {
		flags |= os.O_CREATE | os.O_EXCL
	} else if err != nil {
		return err
	} else if !info.Mode().IsRegular() || info.Size() > expected.Size() {
		return fmt.Errorf("invalid partial file: %q", target)
	}
	writer, err := dst.open(target, flags)
	if err != nil {
		return err
	}
	opened, err := writer.Stat()
	if err != nil {
		return errors.Join(err, writer.Close())
	}
	if !opened.Mode().IsRegular() {
		return errors.Join(errors.New("partial transfer is not a regular file"), writer.Close())
	}
	copyErr := copyTerminalRemainder(ctx, reader, writer, opened.Size(), expected.Size(), onFileProgress)
	return errors.Join(copyErr, writer.Close(), ctx.Err())
}

// transferProgressWriter 包装目标 Writer，在保留 sftp.File.WriteTo 并发读取的同时记录进度与取消检查。
type transferProgressWriter struct {
	ctx        context.Context
	dest       io.Writer
	remaining  int64
	written    int64
	baseOffset int64
	onProgress func(phase string, fileBytes int64)
}

func (w *transferProgressWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if w.remaining <= 0 {
		return 0, errors.New("source file grew during transfer")
	}
	chunk := p
	truncated := false
	if int64(len(chunk)) > w.remaining {
		chunk = chunk[:w.remaining]
		truncated = true
	}
	n, err := w.dest.Write(chunk)
	if n > 0 {
		w.written += int64(n)
		w.remaining -= int64(n)
		if w.onProgress != nil {
			w.onProgress("transferring", w.baseOffset+w.written)
		}
	}
	if err != nil {
		return n, err
	}
	if truncated {
		return n, errors.New("source file grew during transfer")
	}
	return n, nil
}

// transferProgressReader 包装源 Reader，在保留 sftp.File.ReadFrom 并发写入的同时记录进度与取消检查。
type transferProgressReader struct {
	ctx        context.Context
	source     io.Reader
	remaining  int64
	read       int64
	baseOffset int64
	onProgress func(phase string, fileBytes int64)
}

func (r *transferProgressReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	buf := p
	if int64(len(buf)) > r.remaining {
		buf = buf[:r.remaining]
	}
	n, err := r.source.Read(buf)
	if n > 0 {
		r.read += int64(n)
		r.remaining -= int64(n)
		if r.onProgress != nil {
			r.onProgress("transferring", r.baseOffset+r.read)
		}
	}
	return n, err
}

func copyTerminalRemainder(
	ctx context.Context,
	source io.Reader,
	dest io.ReadWriter,
	offset, size int64,
	onFileProgress func(phase string, fileBytes int64),
) error {
	if offset < 0 || offset > size {
		return errors.New("partial transfer is longer than the source")
	}
	if offset > 0 {
		const verifyChunk = 256 << 10
		a, b := make([]byte, verifyChunk), make([]byte, verifyChunk)
		var verified int64
		for n := offset; n > 0; {
			if err := ctx.Err(); err != nil {
				return err
			}
			count := min(n, int64(len(a)))
			_, errA := io.ReadFull(source, a[:count])
			_, errB := io.ReadFull(dest, b[:count])
			if err := errors.Join(errA, errB); err != nil {
				return err
			}
			if !bytes.Equal(a[:count], b[:count]) {
				return errors.New("partial data differs from the source; remove the hidden partial file to restart")
			}
			n -= count
			verified += count
			if onFileProgress != nil {
				onFileProgress("verifying", verified)
			}
		}
	}
	remaining := size - offset
	if remaining == 0 {
		if onFileProgress != nil {
			onFileProgress("transferring", size)
		}
		return nil
	}

	// 下载方向（source 实现 io.WriterTo，如 *sftp.File）保留 WriteTo 并发预取管道；
	// 上传方向（dest 实现 io.ReaderFrom，如 *sftp.File）保留 ReadFrom 并发写入管道。
	if _, isWriterTo := source.(io.WriterTo); isWriterTo {
		pw := &transferProgressWriter{
			ctx:        ctx,
			dest:       dest,
			remaining:  remaining,
			baseOffset: offset,
			onProgress: onFileProgress,
		}
		written, err := io.Copy(pw, source)
		if err != nil {
			return err
		}
		if written != remaining {
			return io.ErrUnexpectedEOF
		}
		return nil
	}

	pr := &transferProgressReader{
		ctx:        ctx,
		source:     source,
		remaining:  remaining,
		baseOffset: offset,
		onProgress: onFileProgress,
	}
	var (
		copied int64
		err    error
	)
	if _, isReaderFrom := dest.(io.ReaderFrom); isReaderFrom {
		copied, err = io.Copy(dest, pr)
	} else {
		buf := make([]byte, 256<<10)
		copied, err = io.CopyBuffer(dest, pr, buf)
	}
	if err != nil {
		return err
	}
	if copied != remaining {
		return io.ErrUnexpectedEOF
	}
	return nil
}
