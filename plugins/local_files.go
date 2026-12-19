package plugins

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

func localTaskPath(ctx context.Context, name string) (string, error) {
	local, _ := plugin.LocalFromContext(ctx)
	return util.ResolveLocalPath(name, local.Directory)
}

func localPermissions(args map[string]any, fallback os.FileMode) (os.FileMode, error) {
	attrs := fileAttrs(args)
	if attrs.Owner != "" || attrs.Group != "" {
		return 0, fmt.Errorf("local file operations support mode without owner/group overrides")
	}
	if attrs.Mode == "" {
		return fallback, nil
	}
	mode, err := strconv.ParseUint(attrs.Mode, 8, 32)
	if err != nil || mode > 0777 {
		return 0, fmt.Errorf("invalid local file mode")
	}
	return os.FileMode(mode), nil
}

func localFileInfo(name string) (os.FileInfo, error) {
	info, err := os.Lstat(name)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("refusing local destination symlink: %s", name)
	}
	return info, err
}

func localFileContent(ctx context.Context, name string) ([]byte, os.FileInfo, error) {
	info, err := localFileInfo(name)
	if err != nil || info == nil {
		return nil, info, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("local path is not a regular file: %s", name)
	}
	data, err := readLocalTransferFile(ctx, name)
	return data, info, err
}

func localFileChange(ctx context.Context, name string, args map[string]any, old, next []byte, info os.FileInfo, backup bool) (plugin.Result, error) {
	result, _, err := localFileChangeWithOutcome(ctx, name, args, old, next, info, backup)
	return result, err
}

func localFileChangeWithOutcome(ctx context.Context, name string, args map[string]any, old, next []byte, info os.FileInfo, backup bool) (plugin.Result, plugin.WriteOutcome, error) {
	var writes plugin.WriteOutcome
	mode := os.FileMode(0600)
	if info != nil {
		mode = info.Mode().Perm()
	}
	mode, err := localPermissions(args, mode)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}
	result := plugin.Result{Status: plugin.StatusOk, Msg: "Local file is already up to date"}
	if info != nil && info.Mode().Perm() == mode && bytes.Equal(old, next) {
		return result, writes, nil
	}
	result.Status, result.Msg = plugin.StatusChanged, "Updated local file"
	if plugin.IsDiffMode(ctx) && isDiffText(old) && isDiffText(next) {
		if diff := util.GenerateUnifiedDiff(name, string(old), string(next)); diff != "" {
			result.Data = map[string]any{"diff": diff}
		}
	}
	if plugin.IsCheckMode(ctx) {
		result.Msg = "[check mode] would update local file"
		return result, writes, nil
	}
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}
	if backup && info != nil && !bytes.Equal(old, next) {
		backupName := name + "." + time.Now().UTC().Format("20060102-150405.000000000") + ".bak"
		if err := atomicLocalWrite(ctx, backupName, old, 0600); err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, writes, err
		}
		writes.Applied = true
	}
	if err := atomicLocalWrite(ctx, name, next, mode); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}
	writes.Applied = true
	return result, writes, nil
}

func localTemplate(ctx context.Context, args map[string]any, name string, rendered string) (plugin.Result, error) {
	name, err := localTaskPath(ctx, name)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, err
	}
	old, info, err := localFileContent(ctx, name)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, err
	}
	return localFileChange(ctx, name, args, old, []byte(rendered), info, false)
}

func localFile(ctx context.Context, args map[string]any, name, state string) (plugin.Result, plugin.WriteOutcome, error) {
	var writes plugin.WriteOutcome
	failed := plugin.Result{Status: plugin.StatusFailed}
	name, err := localTaskPath(ctx, name)
	if err != nil {
		return failed, writes, err
	}
	info, err := localFileInfo(name)
	if err != nil {
		return failed, writes, err
	}
	if state == "absent" {
		if info == nil {
			return plugin.Result{Status: plugin.StatusOk}, writes, nil
		}
		real, err := filepath.EvalSymlinks(name)
		if err != nil {
			return failed, writes, err
		}
		volumeRoot := filepath.VolumeName(real) + string(filepath.Separator)
		if real == volumeRoot || isDangerousPath(filepath.ToSlash(real)) {
			return failed, writes, fmt.Errorf("refusing to remove protected local path: %s", name)
		}
		if !plugin.IsCheckMode(ctx) {
			if err := ctx.Err(); err != nil {
				return failed, writes, err
			}
			// Directory removal is deliberately restricted to empty directories.
			if err := os.Remove(name); err != nil {
				return failed, writes, err
			}
			writes.Applied = true
		}
		return plugin.Result{Status: plugin.StatusChanged, Msg: "Local path removal needed"}, writes, nil
	}
	if state != "file" && state != "touch" && state != "directory" {
		return failed, writes, fmt.Errorf("unsupported local file state %q", state)
	}
	if state == "file" && info == nil {
		return failed, writes, fmt.Errorf("local file does not exist")
	}
	if info != nil && ((state == "directory" && !info.IsDir()) || (state != "directory" && !info.Mode().IsRegular())) {
		return failed, writes, fmt.Errorf("local path does not match the requested type")
	}
	mode := os.FileMode(0600)
	if state == "directory" {
		mode = 0700
	}
	if info != nil {
		mode = info.Mode().Perm()
	}
	mode, err = localPermissions(args, mode)
	if err != nil {
		return failed, writes, err
	}
	if info != nil && info.Mode().Perm() == mode {
		return plugin.Result{Status: plugin.StatusOk, Msg: "Local path is already in the requested state"}, writes, nil
	}
	if plugin.IsCheckMode(ctx) {
		return plugin.Result{Status: plugin.StatusChanged, Msg: "[check mode] would update local path"}, writes, nil
	}
	if err := ctx.Err(); err != nil {
		return failed, writes, err
	}
	if info == nil {
		if state == "directory" {
			err = os.MkdirAll(name, mode)
			// MkdirAll may already have created intermediate directories.
			writes.Unconfirmed = err != nil
		} else {
			var file *os.File
			file, err = os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
			if err == nil {
				writes.Applied = true
				err = file.Close()
			}
		}
	} else {
		err = os.Chmod(name, mode)
	}
	if err != nil {
		return failed, writes, err
	}
	writes.Applied = true
	return plugin.Result{Status: plugin.StatusChanged, Msg: "Updated local path"}, writes, nil
}

func localStat(ctx context.Context, name string, follow, checksum, md5sum bool) (plugin.Result, error) {
	fail := plugin.Result{Status: plugin.StatusFailed}
	name, err := localTaskPath(ctx, name)
	if err != nil {
		return fail, err
	}
	readInfo := os.Lstat
	if follow {
		readInfo = os.Stat
	}
	info, err := readInfo(name)
	if os.IsNotExist(err) {
		return plugin.Result{Status: plugin.StatusOk, Data: map[string]any{"exists": false, "path": name}}, nil
	}
	if err != nil {
		return fail, err
	}
	mode := info.Mode()
	data := map[string]any{"exists": true, "path": name, "name": info.Name(), "size": info.Size(),
		"perms": mode.String(), "isdir": info.IsDir(), "isreg": mode.IsRegular(), "islnk": mode&os.ModeSymlink != 0,
		"ischr": mode&os.ModeCharDevice != 0, "isblk": mode&os.ModeDevice != 0 && mode&os.ModeCharDevice == 0,
		"isfifo": mode&os.ModeNamedPipe != 0, "issock": mode&os.ModeSocket != 0,
		"mtime": strconv.FormatInt(info.ModTime().Unix(), 10)}
	if mode.IsRegular() && (checksum || md5sum) {
		content, err := readLocalTransferFile(ctx, name)
		if err != nil {
			return fail, err
		}
		if checksum {
			data["checksum"] = fmt.Sprintf("%x", sha256.Sum256(content))
		}
		if md5sum {
			data["md5"] = fmt.Sprintf("%x", md5.Sum(content))
		}
	}
	return plugin.Result{Status: plugin.StatusOk, Msg: "Read local file metadata", Data: data}, nil
}

func localGetURL(ctx context.Context, args map[string]any, raw, dest, checksum string, timeout int, force bool) (plugin.Result, plugin.WriteOutcome, error) {
	var writes plugin.WriteOutcome
	failed := plugin.Result{Status: plugin.StatusFailed}
	localPath, err := localTaskPath(ctx, dest)
	if err != nil {
		return failed, writes, err
	}
	info, err := localFileInfo(localPath)
	if err != nil {
		return failed, writes, err
	}
	if (info != nil && info.IsDir()) || strings.HasSuffix(dest, string(filepath.Separator)) {
		parsed, _ := url.Parse(raw)
		name := path.Base(parsed.Path)
		if name == "." || name == ".." || name == "/" || !filepath.IsLocal(name) || strings.ContainsAny(name, "/\\") {
			name = "download.bin"
		}
		localPath = filepath.Join(localPath, name)
	}
	old, info, err := localFileContent(ctx, localPath)
	if err != nil {
		return failed, writes, err
	}
	if info != nil && !force && (checksum == "" || matchesChecksum(old, checksum)) {
		res, err := localFileChange(ctx, localPath, args, old, old, info, false)
		return localFileOutcome(ctx, res, err)
	}
	if _, err := localPermissions(args, 0600); err != nil {
		return failed, writes, err
	}
	if plugin.IsCheckMode(ctx) {
		return plugin.Result{Status: plugin.StatusChanged, Msg: "[check mode] would download local file"}, writes, nil
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return failed, writes, fmt.Errorf("invalid download URL")
	}
	headers, err := config.GetMapArg(args, "headers")
	if err != nil {
		return failed, writes, err
	}
	for key, value := range headers {
		text, ok := value.(string)
		if !ok {
			return failed, writes, fmt.Errorf("download headers require string values")
		}
		request.Header.Set(key, text)
	}
	client := http.Client{Timeout: time.Duration(timeout) * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return failed, writes, fmt.Errorf("local download failed")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return failed, writes, fmt.Errorf("download returned HTTP %d", response.StatusCode)
	}
	limit := int64(100 << 20)
	if security := transferSecurity(ctx); security != nil && security.MaxFileSize > 0 {
		limit = security.MaxFileSize
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return failed, writes, fmt.Errorf("download exceeds transfer limit or could not be read")
	}
	if checksum != "" && !matchesChecksum(data, checksum) {
		return failed, writes, fmt.Errorf("download checksum mismatch")
	}
	res, err := localFileChange(ctx, localPath, args, old, data, info, false)
	return localFileOutcome(ctx, res, err)
}

func matchesChecksum(data []byte, checksum string) bool {
	algorithm, digest := parseChecksum(checksum)
	var found string
	switch algorithm {
	case "md5":
		found = fmt.Sprintf("%x", md5.Sum(data))
	case "sha1":
		found = fmt.Sprintf("%x", sha1.Sum(data))
	case "sha256":
		found = fmt.Sprintf("%x", sha256.Sum256(data))
	case "sha512":
		found = fmt.Sprintf("%x", sha512.Sum512(data))
	}
	return found != "" && strings.EqualFold(found, digest)
}
