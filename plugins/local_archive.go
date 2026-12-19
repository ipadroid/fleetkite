package plugins

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

type archiveEntry struct {
	name string
	mode os.FileMode
	data []byte
}

func localUnarchive(ctx context.Context, args map[string]any, source, dest, creates, extraOpts string) (plugin.Result, plugin.WriteOutcome, error) {
	var writes plugin.WriteOutcome
	failed := plugin.Result{Status: plugin.StatusFailed}
	if extraOpts != "" {
		return failed, writes, fmt.Errorf("extra_opts is supported only by SSH archive extraction")
	}
	source, err := localTaskPath(ctx, source)
	if err != nil {
		return failed, writes, err
	}
	dest, err = localTaskPath(ctx, dest)
	if err != nil {
		return failed, writes, err
	}
	if creates != "" {
		name, err := localTaskPath(ctx, creates)
		if err != nil {
			return failed, writes, err
		}
		if _, err := os.Stat(name); err == nil {
			return plugin.Result{Status: plugin.StatusOk, Msg: "Local creates path already exists"}, writes, nil
		} else if !os.IsNotExist(err) {
			return failed, writes, err
		}
	}
	body, err := readLocalTransferFile(ctx, source)
	if err != nil {
		return failed, writes, err
	}
	limit := int64(100 << 20)
	if security := transferSecurity(ctx); security != nil && security.MaxFileSize > 0 {
		limit = security.MaxFileSize
	}
	entries, err := readLocalArchive(ctx, source, body, limit)
	if err != nil {
		return failed, writes, err
	}
	destInfo, err := localFileInfo(dest)
	if err != nil || destInfo != nil && !destInfo.IsDir() {
		return failed, writes, fmt.Errorf("local archive destination must be a directory without a symlink")
	}
	for i := range entries {
		if entries[i].mode.IsDir() {
			continue
		}
		entries[i].mode, err = localPermissions(args, entries[i].mode.Perm())
		if err != nil {
			return failed, writes, err
		}
	}
	if plugin.IsCheckMode(ctx) {
		return plugin.Result{Status: plugin.StatusChanged, Msg: "[check mode] would extract local archive"}, writes, nil
	}
	if err := ctx.Err(); err != nil {
		return failed, writes, err
	}
	if destInfo == nil {
		if err := os.MkdirAll(dest, 0700); err != nil {
			// MkdirAll can create ancestors before a later step fails.
			writes.Unconfirmed = true
			return failed, writes, err
		}
		writes.Applied = true
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return failed, writes, err
	}
	defer root.Close()
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return failed, writes, err
		}
		if entry.mode.IsDir() {
			if err := ensureRootDir(root, entry.name, &writes); err != nil {
				return failed, writes, err
			}
			continue
		}
		parent := filepath.Dir(entry.name)
		if err := ensureRootDir(root, parent, &writes); err != nil {
			return failed, writes, err
		}
		if err := writeRootFile(root, parent, entry); err != nil {
			return failed, writes, err
		}
		writes.Applied = true
	}
	return plugin.Result{Status: plugin.StatusChanged, Msg: "Extracted local archive"}, writes, nil
}

// ensureRootDir 逐级创建目标目录，每新建一级即累计 Applied 证据。
func ensureRootDir(root *os.Root, dir string, writes *plugin.WriteOutcome) error {
	if dir == "" || dir == "." {
		return nil
	}
	current := ""
	for _, part := range strings.Split(filepath.ToSlash(dir), "/") {
		if part == "" || part == "." {
			continue
		}
		current = filepath.Join(current, part)
		info, err := root.Lstat(current)
		if err == nil {
			if !info.IsDir() {
				return fmt.Errorf("archive destination parent %q must be a directory", current)
			}
			continue
		}
		if !os.IsNotExist(err) {
			return err
		}
		if err := root.Mkdir(current, 0700); err != nil {
			return err
		}
		writes.Applied = true
	}
	return nil
}

func readLocalArchive(ctx context.Context, source string, body []byte, limit int64) ([]archiveEntry, error) {
	var files []archiveEntry
	seen := make(map[string]bool)
	var total int64
	add := func(name string, mode os.FileMode, size int64, reader io.Reader) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		name = strings.TrimPrefix(strings.TrimSuffix(name, "/"), "./")
		if name == "." && mode.IsDir() {
			return nil
		}
		if len(files) >= 4096 || size < 0 || size > limit-total {
			return fmt.Errorf("archive exceeds extraction limits")
		}
		name, err := safeArchiveMember(name)
		if err != nil {
			return err
		}
		if _, exists := seen[name]; exists || (!mode.IsDir() && !mode.IsRegular()) {
			return fmt.Errorf("archive contains a duplicate or nonregular member")
		}
		seen[name] = mode.IsDir()
		file := archiveEntry{name: name, mode: mode}
		if mode.IsRegular() {
			file.data, err = io.ReadAll(io.LimitReader(reader, size+1))
			if err != nil || int64(len(file.data)) != size {
				return fmt.Errorf("archive member size does not match its header")
			}
			total += size
		}
		files = append(files, file)
		return nil
	}
	switch {
	case strings.HasSuffix(source, ".zip"):
		reader, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
		if err != nil {
			return nil, err
		}
		for _, file := range reader.File {
			r, err := file.Open()
			if err != nil {
				return nil, err
			}
			err = add(file.Name, file.Mode(), int64(file.UncompressedSize64), r)
			r.Close()
			if err != nil {
				return nil, err
			}
		}
	default:
		var reader io.Reader = bytes.NewReader(body)
		switch {
		case strings.HasSuffix(source, ".tar.gz") || strings.HasSuffix(source, ".tgz"):
			gz, err := gzip.NewReader(reader)
			if err != nil {
				return nil, err
			}
			defer gz.Close()
			reader = gz
		case strings.HasSuffix(source, ".tar.bz2") || strings.HasSuffix(source, ".tbz2"):
			reader = bzip2.NewReader(reader)
		case !strings.HasSuffix(source, ".tar"):
			return nil, fmt.Errorf("local unarchive supports tar, tar.gz, tar.bz2 and zip")
		}
		tarReader := tar.NewReader(reader)
		for {
			header, err := tarReader.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeDir {
				return nil, fmt.Errorf("archive contains a nonregular member")
			}
			if err := add(header.Name, header.FileInfo().Mode(), header.Size, tarReader); err != nil {
				return nil, err
			}
		}
	}
	for _, file := range files {
		for parent := filepath.Dir(file.name); parent != "."; parent = filepath.Dir(parent) {
			if dir, exists := seen[parent]; exists && !dir {
				return nil, fmt.Errorf("archive member is nested beneath a file")
			}
		}
	}
	slices.SortFunc(files, func(a, b archiveEntry) int { return strings.Compare(a.name, b.name) })
	return files, nil
}

func safeArchiveMember(name string) (string, error) {
	if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, ":\\\x00") || path.Clean(name) != name {
		return "", fmt.Errorf("unsafe archive member path")
	}
	return filepath.Localize(name)
}

func writeRootFile(root *os.Root, parent string, entry archiveEntry) error {
	info, err := root.Lstat(entry.name)
	if err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("archive destination member must be a regular file")
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	tmp := filepath.Join(parent, ".fleetkite-"+rand.Text())
	file, err := root.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	defer file.Close()
	if _, err := file.Write(entry.data); err != nil {
		return err
	}
	if err := file.Chmod(entry.mode.Perm()); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return root.Rename(tmp, entry.name)
}
