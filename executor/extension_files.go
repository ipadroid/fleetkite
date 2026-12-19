package executor

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func (h *extensionHost) fileScope(ctx context.Context, rootAlias, relative string, limit int64) (*PrivilegedFileStore, string, error) {
	root, allowed := h.roots[rootAlias]
	if !allowed {
		return nil, "", fmt.Errorf("file root alias is not approved for this SSH identity")
	}
	if relative == "." || len(relative) > 1024 || !fs.ValidPath(relative) || strings.ContainsAny(relative, "\\\x00\r\n") {
		return nil, "", fmt.Errorf("file path must be a relative path without traversal")
	}
	remote := path.Join(root, relative)
	if h.security == nil {
		return nil, "", fmt.Errorf("file capabilities require transfer_security.allowed_directories")
	}
	security := *h.security
	security.MaxFileSize = min(transferLimit(h.security), limit)
	store := &PrivilegedFileStore{conn: h.conn, privateRoot: root, security: &security}
	if h.become.Enabled {
		if !slices.Contains(h.grants, extension.FSBecome) {
			return nil, "", fmt.Errorf("elevated file operations require fs.become")
		}
		elevated, err := newPrivilegedFileStore(ctx, h.conn, h.become, &security)
		if err != nil {
			return nil, "", err
		}
		if elevated == nil {
			return nil, "", fmt.Errorf("expected a distinct effective identity")
		}
		elevated.privateRoot = root
		store = elevated
	}
	if err := store.validate(remote, FileAttributes{}); err != nil {
		return nil, "", err
	}
	return store, remote, nil
}

func (h *extensionHost) ReadFile(ctx context.Context, method string, req extension.FileRequest) (extension.FileStatus, error) {
	if err := h.countCapabilityCall(); err != nil {
		return extension.FileStatus{}, err
	}
	if req.Content != nil || req.Target != "" || req.Validate != "" {
		return extension.FileStatus{}, fmt.Errorf("file read only accepts a root and path")
	}
	store, remote, err := h.fileScope(ctx, req.Root, req.Path, maxText)
	if err != nil {
		return extension.FileStatus{}, err
	}
	if value, exists := h.planned[remote]; exists {
		result := extension.FileStatus{Exists: true, Kind: "file", Size: int64(len(value))}
		if method == "readText" {
			result.Content = &value
		}
		return result, nil
	}
	if kind, known := h.plannedFile(remote); known {
		if method == "readText" && kind != "" {
			return extension.FileStatus{}, fmt.Errorf("planned path is not a regular text file")
		}
		return extension.FileStatus{Exists: kind != "", Kind: kind}, nil
	}
	if method == "stat" {
		return statExtensionFile(ctx, store, remote)
	}
	snapshot, err := store.Snapshot(ctx, remote, FileAttributes{})
	if err != nil || !snapshot.Exists {
		return extension.FileStatus{}, err
	}
	if !validExtensionText(string(snapshot.Contents)) {
		return extension.FileStatus{}, fmt.Errorf("fs.readText requires a UTF-8 text file")
	}
	content := string(snapshot.Contents)
	return extension.FileStatus{Exists: true, Kind: "file", Size: int64(len(snapshot.Contents)), Content: &content}, nil
}

func statExtensionFile(ctx context.Context, store *PrivilegedFileStore, remote string) (extension.FileStatus, error) {
	output, _, err := store.run(ctx, "stat", remote, "", FileAttributes{}, nil)
	if err != nil {
		return extension.FileStatus{}, err
	}
	fields := strings.Fields(string(output))
	if len(fields) == 2 {
		if fields[0] == "missing" {
			return extension.FileStatus{}, nil
		}
		size, err := strconv.ParseInt(fields[1], 10, 64)
		if err == nil {
			return extension.FileStatus{Exists: true, Kind: fields[0], Size: size}, nil
		}
	}
	return extension.FileStatus{}, fmt.Errorf("invalid remote file status")
}

func (h *extensionHost) ManageFile(ctx context.Context, method string, req extension.FileRequest) (extension.OperationOutcome, error) {
	var empty extension.OperationOutcome
	if err := h.countCapabilityCall(); err != nil {
		return empty, err
	}
	store, remote, err := h.fileScope(ctx, req.Root, req.Path, maxText)
	if err != nil {
		return empty, err
	}
	if method == "write" {
		return h.writeExtensionText(ctx, store, remote, req)
	}
	if method == "absent" && protectedPluginPath(remote) {
		return empty, fmt.Errorf("refusing to remove a protected system path")
	}
	if req.Content != nil || req.Validate != "" || (method != "symlink" && req.Target != "") {
		return empty, fmt.Errorf("unexpected field for fs.%s", method)
	}
	var target string
	if method == "symlink" {
		_, target, err = h.fileScope(ctx, req.Root, req.Target, maxText)
		if err != nil || remote == target {
			return empty, fmt.Errorf("invalid approved link target")
		}
	}
	var changed bool
	var writes plugin.WriteOutcome
	if h.check {
		if !plugin.IsCheckMode(ctx) {
			ctx = context.WithValue(ctx, plugin.ContextKeyCheckMode, true)
		}
		if kind, known := h.plannedFile(remote); known {
			return h.previewPlannedFile(method, req, remote, kind)
		}
	}
	switch method {
	case "mkdir":
		changed, writes, err = store.ManageWithOutcome(ctx, remote, "directory", FileAttributes{Mode: "0700"})
	case "absent":
		changed, writes, err = store.ManageWithOutcome(ctx, remote, "absent", FileAttributes{})
	case "symlink":
		if _, planned := h.planned[target]; h.check && planned {
			destination, statErr := statExtensionFile(ctx, store, remote)
			if statErr != nil {
				return empty, statErr
			}
			if destination.Exists {
				return h.operation("fs.symlink", extension.OperationSkipped, "link target is only planned and destination already exists"), nil
			}
			h.setPlannedKind(remote, "symlink")
			return h.recordChange("fs.symlink", true), nil
		}
		targetStatus, targetErr := statExtensionFile(ctx, store, target)
		if targetErr != nil {
			return empty, targetErr
		}
		if !targetStatus.Exists || targetStatus.Kind != "file" {
			return empty, fmt.Errorf("symlink target must be an existing scoped regular file")
		}
		operation := "link"
		if h.check {
			operation = "preview-link"
		}
		out, dispatched, linkErr := store.run(ctx, operation, remote, target, FileAttributes{}, nil)
		changed, writes, err = fileChangeReceipt(out, dispatched && !h.check, linkErr)
	default:
		return empty, fmt.Errorf("unsupported file operation")
	}
	h.writes.Merge(writes)
	if err != nil {
		return empty, err
	}
	if h.check && changed {
		switch method {
		case "absent":
			h.setPlannedKind(remote, "")
		case "mkdir":
			current, err := statExtensionFile(ctx, store, remote)
			if err != nil {
				return empty, err
			}
			if !current.Exists {
				h.setPlannedKind(remote, "directory")
			}
		case "symlink":
			h.setPlannedKind(remote, "symlink")
		}
	}
	return h.recordChange("fs."+method, changed), nil
}

// A site validator accepts one data-only server fragment. Includes, module
// loads, log paths and dynamic directives would exceed a file-scoped grant.
var nginxSite = regexp.MustCompile(`^\s*server\s*\{\s*listen[ \t]+127\.0\.0\.1:([0-9]{1,5});\s*server_name[ \t]+[A-Za-z0-9][A-Za-z0-9.-]{0,252};\s*location[ \t]+/\s*\{\s*return[ \t]+20[04];\s*\}\s*\}\s*$`)

func (h *extensionHost) writeExtensionText(ctx context.Context, store *PrivilegedFileStore, remote string, req extension.FileRequest) (extension.OperationOutcome, error) {
	if req.Content == nil || req.Target != "" || !validExtensionText(*req.Content) {
		return extension.OperationOutcome{}, fmt.Errorf("fs.write requires UTF-8 text within 256 KiB")
	}
	validator := ""
	switch req.Validate {
	case "":
	case "json":
		if !json.Valid([]byte(*req.Content)) {
			return extension.OperationOutcome{}, fmt.Errorf("candidate is not valid JSON")
		}
	case "yaml":
		if err := extension.ValidateYAMLDocument(*req.Content); err != nil {
			return extension.OperationOutcome{}, err
		}
	case extension.NginxSiteProfile:
		if !slices.Contains(h.commands, extension.NginxSiteProfile) {
			return extension.OperationOutcome{}, fmt.Errorf("nginx-site validator is not approved")
		}
		match := nginxSite.FindStringSubmatch(*req.Content)
		if match == nil {
			return extension.OperationOutcome{}, fmt.Errorf("nginx-site requires one supported loopback server fragment")
		}
		port, _ := strconv.Atoi(match[1])
		if port < 1024 || port > 65535 {
			return extension.OperationOutcome{}, fmt.Errorf("nginx-site requires a port from 1024 to 65535")
		}
		validator = extension.NginxSiteProfile
	default:
		return extension.OperationOutcome{}, fmt.Errorf("unknown file validation profile")
	}
	prior := FileSnapshot{}
	var err error
	if kind, known := h.plannedFile(remote); known {
		if kind != "" && kind != "file" {
			return extension.OperationOutcome{}, fmt.Errorf("planned target is not a regular file")
		}
	} else {
		prior, err = store.Snapshot(ctx, remote, FileAttributes{})
	}
	if err != nil {
		return extension.OperationOutcome{}, err
	}
	if !validExtensionText(string(prior.Contents)) {
		return extension.OperationOutcome{}, fmt.Errorf("existing file is not UTF-8 text")
	}
	if int64(len(*req.Content)) > transferLimit(store.security) {
		return extension.OperationOutcome{}, fmt.Errorf("file exceeds project size limit")
	}
	result, err := h.finishText("fs.write", remote, extension.TextRequest{Path: req.Path, Content: *req.Content}, string(prior.Contents), prior.Exists, func() (plugin.WriteOutcome, error) {
		return store.write(ctx, remote, prior, FileAttributes{}, []byte(*req.Content), validator)
	})
	if err != nil {
		return extension.OperationOutcome{}, err
	}
	status := extension.OperationUnchanged
	if result.Action != "unchanged" {
		if h.check && validator != "" {
			h.operation("fs.write.validate", extension.OperationSkipped, "target syntax validation requires a staged file")
		}
		status = extension.OperationWouldChange
		if result.Applied {
			status = extension.OperationApplied
		} else if h.plannedKinds != nil {
			h.plannedKinds[remote] = "file"
		}
	}
	return extension.OperationOutcome{Capability: "fs.write", Status: status}, nil
}

func validExtensionText(value string) bool {
	return len(value) <= maxText && utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

func (h *extensionHost) recordChange(capability string, changed bool) extension.OperationOutcome {
	status := extension.OperationUnchanged
	if changed {
		status = extension.OperationApplied
		if h.check {
			status = extension.OperationWouldChange
		}
	}
	return h.operation(capability, status, "")
}

func (h *extensionHost) plannedFile(remote string) (string, bool) {
	if kind, ok := h.plannedKinds[remote]; ok {
		return kind, true
	}
	if _, ok := h.planned[remote]; ok {
		return "file", true
	}
	if parent, ok := h.plannedKinds[path.Dir(remote)]; ok && parent == "directory" {
		return "", true
	}
	return "", false
}

func (h *extensionHost) setPlannedKind(remote, kind string) {
	if h.plannedKinds == nil {
		h.plannedKinds = make(map[string]string)
	}
	h.plannedKinds[remote] = kind
	if kind != "file" {
		delete(h.planned, remote)
	}
}

func (h *extensionHost) previewPlannedFile(method string, req extension.FileRequest, remote, kind string) (extension.OperationOutcome, error) {
	switch method {
	case "absent":
		for child, childKind := range h.plannedKinds {
			if childKind != "" && strings.HasPrefix(child, remote+"/") {
				return extension.OperationOutcome{}, fmt.Errorf("planned directory removal requires an empty directory")
			}
		}
		h.setPlannedKind(remote, "")
		return h.recordChange("fs.absent", kind != ""), nil
	case "mkdir":
		if kind != "" && kind != "directory" {
			return extension.OperationOutcome{}, fmt.Errorf("planned path is not a directory")
		}
		h.setPlannedKind(remote, "directory")
		return h.recordChange("fs.mkdir", kind == ""), nil
	case "symlink":
		if req.Target == "" || req.Path == req.Target {
			return extension.OperationOutcome{}, fmt.Errorf("invalid approved link target")
		}
		return h.operation("fs.symlink", extension.OperationSkipped, "link destination depends on a planned operation"), nil
	}
	return extension.OperationOutcome{}, fmt.Errorf("unsupported file operation")
}

func protectedPluginPath(name string) bool {
	for _, protected := range []string{"/etc/passwd", "/etc/shadow", "/etc/group", "/etc/gshadow", "/etc/hosts", "/etc/sudoers", "/etc/sudoers.d",
		"/etc/ssh", "/proc", "/sys", "/dev", "/boot", "/bin", "/sbin", "/lib", "/lib64", "/usr"} {
		if name == protected || strings.HasPrefix(name, protected+"/") {
			return true
		}
	}
	return slices.Contains([]string{"/etc", "/root", "/home", "/var", "/srv", "/opt", "/run", "/tmp", "/var/tmp"}, name)
}
