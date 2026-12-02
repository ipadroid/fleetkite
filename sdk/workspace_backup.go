package sdk

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"filippo.io/age"
	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/sdk/store"
)

const (
	backupManifestName = "fleetkite-workspace.json"
	maxBackupBytes     = 16 << 30
	maxBackupEntries   = 100000
	backupWorkFactor   = 18
	backupVersion      = 2
	pluginCacheDir     = "plugins/cache"
	pluginTrustFile    = "plugins/trust.json"
)

var workspaceAssets = []string{"roles", "group_vars", "host_vars", "tasks", "templates", "files", "fixtures", "vars"}
var managedWorkspaceDirs = []string{"project-bundles", "project-roles", "executions"}

type backupManifest struct {
	Version        int  `json:"version"`
	ExternalAssets bool `json:"external_assets"`
}

// WriteWorkspaceBackup writes an age-encrypted archive of the database and managed assets.
func (a *FleetKite) WriteWorkspaceBackup(ctx context.Context, destination, password string) error {
	if utf8.RuneCountInString(password) < 12 {
		return fmt.Errorf("use a backup passphrase of at least 12 characters")
	}
	recipient, err := age.NewScryptRecipient(password)
	if err != nil {
		return err
	}
	recipient.SetWorkFactor(backupWorkFactor)
	a.mu.RLock()
	defer a.mu.RUnlock()

	workspace := a.store.DataDir()
	defaults, err := a.store.GetGlobalConfig()
	if err != nil {
		return err
	}
	if defaults.WorkspaceDir != "" {
		workspace = defaults.WorkspaceDir
	}
	dataRoot, err := os.OpenRoot(a.store.DataDir())
	if err != nil {
		return err
	}
	defer dataRoot.Close()
	dataInfo, err := dataRoot.Stat(".")
	if err != nil {
		return err
	}
	workspaceInfo, err := os.Stat(workspace)
	if err != nil {
		return fmt.Errorf("open workspace assets: %w", err)
	}
	manifest := backupManifest{Version: backupVersion, ExternalAssets: !os.SameFile(dataInfo, workspaceInfo)}
	if err := checkBackupDestination(destination, a.store.DataDir(), workspace); err != nil {
		return err
	}

	snapshot, err := os.MkdirTemp("", "fleetkite-backup-db-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(snapshot)
	snapshotDB := filepath.Join(snapshot, "fleetkite.db")
	if _, err := a.store.DB().ExecContext(ctx, "VACUUM INTO ?", snapshotDB); err != nil {
		return fmt.Errorf("snapshot SQLite: %w", err)
	}

	file, err := os.CreateTemp(filepath.Dir(destination), ".fleetkite-backup-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	encrypted, err := age.Encrypt(file, recipient)
	if err != nil {
		return err
	}
	archive := tar.NewWriter(encrypted)
	writer := backupWriter{ctx: ctx, archive: archive, manifest: manifest}
	payload, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	if err := writer.header(backupManifestName, 0600, int64(len(payload))); err != nil {
		return err
	}
	if _, err := archive.Write(payload); err != nil {
		return err
	}
	database, err := os.Open(snapshotDB)
	if err != nil {
		return err
	}
	writeErr := writer.file(database, "fleetkite.db")
	_ = database.Close()
	if writeErr != nil {
		return writeErr
	}
	key, err := dataRoot.Open("credentials.key")
	if err != nil {
		return err
	}
	writeErr = writer.file(key, "credentials.key")
	_ = key.Close()
	if writeErr != nil {
		return writeErr
	}
	if err := writer.directories(dataRoot, managedWorkspaceDirs, ""); err != nil {
		return err
	}
	if err := writer.directories(dataRoot, []string{"terminal-logs", pluginCacheDir}, ""); err != nil {
		return err
	}
	if err := writer.optionalFile(dataRoot, pluginTrustFile); err != nil {
		return err
	}
	assetRoot, prefix := dataRoot, ""
	if manifest.ExternalAssets {
		assetRoot, err = os.OpenRoot(workspace)
		if err != nil {
			return err
		}
		defer assetRoot.Close()
		prefix = "workspace"
	}
	if err := writer.directories(assetRoot, workspaceAssets, prefix); err != nil {
		return err
	}
	if err := writer.directories(assetRoot, []string{"projects"}, prefix); err != nil {
		return err
	}
	if err := archive.Close(); err != nil {
		return err
	}
	if err := encrypted.Close(); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), destination)
}

func checkBackupDestination(destination string, roots ...string) error {
	parent, err := filepath.Abs(filepath.Dir(destination))
	if err != nil {
		return err
	}
	parent, err = filepath.EvalSymlinks(parent)
	if err != nil {
		return err
	}
	for _, source := range roots {
		root, err := filepath.Abs(source)
		if err != nil {
			return err
		}
		root, err = filepath.EvalSymlinks(root)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, parent)
		if err == nil && filepath.IsLocal(rel) {
			return errors.New("save the backup outside the active data and workspace directories")
		}
	}
	return nil
}

type backupWriter struct {
	ctx      context.Context
	archive  *tar.Writer
	manifest backupManifest
	entries  int
	size     int64
}

func (w *backupWriter) header(name string, mode int64, size int64) error {
	w.entries++
	if size < 0 || size > maxBackupBytes-w.size || w.entries > maxBackupEntries {
		return errors.New("workspace backup exceeds the supported archive size")
	}
	w.size += size
	return w.archive.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: size, Typeflag: tar.TypeReg})
}

func (w *backupWriter) file(file *os.File, name string) error {
	if !allowedBackupPath(name, w.manifest) {
		return fmt.Errorf("invalid workspace file path: %q", name)
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("unsupported workspace file: %s", name)
	}
	if err := w.header(name, int64(0600|info.Mode().Perm()&0100), info.Size()); err != nil {
		return err
	}
	_, err = io.CopyN(w.archive, backupContextReader{Context: w.ctx, Reader: file}, info.Size())
	return err
}

func (w *backupWriter) optionalFile(root *os.Root, name string) error {
	info, err := root.Lstat(name)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("unsupported workspace file: %s", name)
	}
	file, err := root.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	return w.file(file, name)
}

func isPluginDigest(value string) bool {
	return len(value) == 64 && strings.Trim(value, "0123456789abcdef") == ""
}

func (w *backupWriter) directories(root *os.Root, names []string, prefix string) error {
	for _, name := range names {
		info, err := root.Lstat(name)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("workspace asset directory is not a regular directory: %s", name)
		}
		err = fs.WalkDir(root.FS(), name, func(relative string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := w.ctx.Err(); err != nil {
				return err
			}
			if parent, leaf := path.Split(relative); name == pluginCacheDir && parent == pluginCacheDir+"/" && !isPluginDigest(leaf) {
				if entry.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if entry.IsDir() {
				return nil
			}
			if entry.Type()&os.ModeSymlink != 0 {
				return nil
			}
			if !entry.Type().IsRegular() {
				return fmt.Errorf("unsupported workspace file: %s", relative)
			}
			file, err := root.Open(filepath.FromSlash(relative))
			if err != nil {
				return err
			}
			defer file.Close()
			return w.file(file, path.Join(prefix, relative))
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// RestoreWorkspaceBackup verifies an archive and restores it to a new private directory.
func RestoreWorkspaceBackup(ctx context.Context, source, parent, password string) (string, error) {
	file, err := os.Open(source)
	if err != nil {
		return "", err
	}
	defer file.Close()
	identity, err := age.NewScryptIdentity(password)
	if err != nil {
		return "", err
	}
	identity.SetMaxWorkFactor(backupWorkFactor)
	plain, err := age.Decrypt(backupContextReader{Context: ctx, Reader: file}, identity)
	if err != nil {
		return "", fmt.Errorf("could not unlock backup: check its passphrase and file integrity")
	}
	archive := tar.NewReader(plain)
	header, err := archive.Next()
	if err != nil || header.Name != backupManifestName || header.Typeflag != tar.TypeReg || header.Size > 4096 {
		return "", fmt.Errorf("invalid FleetKite workspace archive")
	}
	var manifest backupManifest
	if err := json.NewDecoder(archive).Decode(&manifest); err != nil || manifest.Version < 1 || manifest.Version > backupVersion {
		return "", fmt.Errorf("unsupported workspace backup version")
	}
	parent, err = filepath.Abs(parent)
	if err != nil {
		return "", err
	}
	destination, err := os.MkdirTemp(parent, "FleetKite-restored-")
	if err != nil {
		return "", err
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(destination)
		}
	}()
	if err := unpackWorkspaceBackup(ctx, destination, archive, manifest); err != nil {
		return "", err
	}
	// Read to the authenticated end of the age stream before publishing anything.
	if remaining, err := io.Copy(io.Discard, plain); err != nil || remaining != 0 {
		return "", fmt.Errorf("backup failed its integrity check")
	}
	if err := prepareRestoredWorkspace(ctx, destination, manifest); err != nil {
		return "", err
	}
	published = true
	return destination, nil
}

func unpackWorkspaceBackup(ctx context.Context, dest string, archive *tar.Reader, manifest backupManifest) error {
	var size int64
	for i := 0; ; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if header.Typeflag != tar.TypeReg || !allowedBackupPath(header.Name, manifest) {
			return fmt.Errorf("invalid path or file type in backup: %q", header.Name)
		}
		if i >= maxBackupEntries-1 || header.Size < 0 || header.Size > maxBackupBytes-size {
			return fmt.Errorf("workspace backup exceeds the supported archive size")
		}
		size += header.Size
		target := filepath.Join(dest, filepath.FromSlash(header.Name))
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		mode := os.FileMode(0600)
		if header.Name != "fleetkite.db" && header.Name != "credentials.key" {
			mode |= os.FileMode(header.Mode) & 0100
		}
		out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, backupContextReader{Context: ctx, Reader: archive})
		if err := errors.Join(copyErr, out.Close()); err != nil {
			return err
		}
	}
}

func allowedBackupPath(name string, manifest backupManifest) bool {
	if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, `\:`) || !filepath.IsLocal(filepath.FromSlash(name)) {
		return false
	}
	if name == "fleetkite.db" || name == "credentials.key" {
		return true
	}
	if manifest.Version >= 2 {
		if name == pluginTrustFile {
			return true
		}
		if cachePath, ok := strings.CutPrefix(name, pluginCacheDir+"/"); ok {
			digest, _, hasMember := strings.Cut(cachePath, "/")
			return hasMember && isPluginDigest(digest)
		}
	}
	first, rest, hasFile := strings.Cut(name, "/")
	if !hasFile || rest == "" {
		return false
	}
	if first == "workspace" && manifest.ExternalAssets {
		root, _, nested := strings.Cut(rest, "/")
		return nested && (slices.Contains(workspaceAssets, root) || manifest.Version >= 2 && root == "projects")
	}
	return slices.Contains(managedWorkspaceDirs, first) ||
		manifest.Version >= 2 && first == "terminal-logs" ||
		!manifest.ExternalAssets && (slices.Contains(workspaceAssets, first) || manifest.Version >= 2 && first == "projects")
}

func prepareRestoredWorkspace(ctx context.Context, dest string, manifest backupManifest) error {
	for _, name := range []string{"fleetkite.db", "credentials.key"} {
		if info, err := os.Stat(filepath.Join(dest, name)); err != nil || info.Size() == 0 {
			return fmt.Errorf("backup is missing %s", name)
		}
	}
	db, err := store.New(dest)
	if err != nil {
		return err
	}
	defer db.Close()
	var integrity string
	if err := db.DB().QueryRowContext(ctx, "PRAGMA quick_check").Scan(&integrity); err != nil || integrity != "ok" {
		return errors.New("restored SQLite database failed its integrity check")
	}
	assets := dest
	workspace := ""
	if manifest.ExternalAssets {
		workspace = filepath.Join(dest, "workspace")
		assets = workspace
		if err := os.MkdirAll(workspace, 0700); err != nil {
			return err
		}
	}
	roles, err := db.ListRoles()
	if err != nil {
		return err
	}
	tx, err := db.DB().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE global_config SET workspace_dir=?,log_file=''", workspace); err != nil {
		return err
	}
	for _, role := range roles {
		tasks, vars := "", ""
		if config.ValidRoleName(role.Name) {
			rolesDir := filepath.Join(assets, "roles")
			tasks = restoredRoleEntry(rolesDir, role.Name, "tasks", role.TasksPath)
			vars = restoredRoleEntry(rolesDir, role.Name, "vars", role.VarsPath)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE roles SET tasks_path=?, vars_path=? WHERE id=?", tasks, vars, role.ID); err != nil {
			return err
		}
	}
	type logEntry struct {
		id   int64
		path string
	}
	var logs []logEntry
	rows, err := tx.QueryContext(ctx, "SELECT id,log_path FROM executions WHERE log_path IS NOT NULL AND log_path<>''")
	if err != nil {
		return err
	}
	for rows.Next() {
		var entry logEntry
		if err := rows.Scan(&entry.id, &entry.path); err != nil {
			rows.Close()
			return err
		}
		logs = append(logs, entry)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, log := range logs {
		leaf := path.Base(strings.ReplaceAll(log.path, `\`, "/"))
		target := ""
		if leaf != "." && leaf != ".." && filepath.IsLocal(leaf) && !strings.Contains(leaf, ":") {
			rebased := filepath.Join(dest, "executions", leaf)
			if info, err := os.Stat(rebased); err == nil && info.Mode().IsRegular() {
				target = rebased
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE executions SET log_path=? WHERE id=?", target, log.id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE executions SET status='interrupted' WHERE status='running'"); err != nil {
		return err
	}
	return tx.Commit()
}

func restoredRoleEntry(rolesDir, roleName, section, previous string) string {
	oldSection, leaf := path.Split(strings.ReplaceAll(previous, `\`, "/"))
	oldRole := path.Dir(path.Clean(oldSection))
	names := []string{roleName}
	if directory := path.Base(oldRole); path.Base(path.Dir(oldRole)) == "roles" &&
		path.Base(oldSection) == section && config.ValidRoleName(directory) && directory != roleName {
		names = []string{directory, roleName}
	}
	for _, directory := range names {
		for _, name := range []string{leaf, "main.yml", "main.yaml"} {
			if !fs.ValidPath(name) || !filepath.IsLocal(name) || strings.Contains(name, ":") || !hasYAMLFileExt(name) {
				continue
			}
			target := filepath.Join(rolesDir, directory, section, name)
			if info, err := os.Lstat(target); err == nil && info.Mode().IsRegular() {
				return target
			}
		}
	}
	return ""
}

type backupContextReader struct {
	context.Context
	io.Reader
}

func (r backupContextReader) Read(p []byte) (int, error) {
	if err := r.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}
