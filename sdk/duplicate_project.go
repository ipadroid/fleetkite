package sdk

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/ipadroid/fleetkite/sdk/store"
)

// DuplicateProject 复制一个已保存的普通项目（不含 audit_plan、定时任务、触发器和执行历史）。
// english 为 false 时使用「副本」后缀递增命名，为 true 时使用「Copy」后缀递增命名。
// 会安全复制项目私有目录（roles/tasks/plugins.lock.json）或 bundle 目录内的全部常规文件，
// 拒绝符号链接、非常规文件与越界路径；任意步骤失败时自动回滚数据库与已创建的目录。
func (a *FleetKite) DuplicateProject(projectID int64, english bool) (int64, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	project, err := a.store.GetProject(projectID)
	if err != nil {
		return 0, err
	}
	if project.BundleDirectory != "" {
		return a.duplicateBundleProjectLocked(project, english)
	}
	return a.duplicatePrivateProjectLocked(project, english)
}

func (a *FleetKite) duplicateBundleProjectLocked(project *store.Project, english bool) (int64, error) {
	dataRoot, err := os.OpenRoot(a.store.DataDir())
	if err != nil {
		return 0, err
	}
	defer dataRoot.Close()

	bundlesRoot, err := openRoleSubdir(dataRoot, "project-bundles")
	if err != nil {
		return 0, fmt.Errorf("open project bundle storage: %w", err)
	}
	defer bundlesRoot.Close()

	srcBase := filepath.Base(project.BundleDirectory)
	srcRoot, err := openRoleSubdir(bundlesRoot, srcBase)
	if err != nil {
		return 0, fmt.Errorf("open source project bundle: %w", err)
	}
	defer srcRoot.Close()

	newBundleDir, err := os.MkdirTemp(a.store.ProjectBundlesDir(), "bundle-")
	if err != nil {
		return 0, err
	}
	newBundleBase := filepath.Base(newBundleDir)
	committed := false
	defer func() {
		if !committed {
			_ = bundlesRoot.RemoveAll(newBundleBase)
		}
	}()

	dstRoot, err := openRoleSubdir(bundlesRoot, newBundleBase)
	if err != nil {
		return 0, err
	}
	copyErr := copyRootTree(srcRoot, dstRoot)
	closeErr := dstRoot.Close()
	if err := errors.Join(copyErr, closeErr); err != nil {
		return 0, err
	}

	newID, err := a.store.DuplicateProject(project.ID, english, newBundleBase, nil)
	if err != nil {
		return 0, err
	}
	committed = true
	return newID, nil
}

func (a *FleetKite) duplicatePrivateProjectLocked(project *store.Project, english bool) (int64, error) {
	dataRoot, err := os.OpenRoot(a.store.DataDir())
	if err != nil {
		return 0, err
	}
	defer dataRoot.Close()

	rolesParentRoot, err := openRoleSubdir(dataRoot, "project-roles")
	if errors.Is(err, fs.ErrNotExist) {
		return a.store.DuplicateProject(project.ID, english, "", nil)
	}
	if err != nil {
		return 0, fmt.Errorf("open project roles storage: %w", err)
	}
	defer rolesParentRoot.Close()

	srcName := strconv.FormatInt(project.ID, 10)
	srcRoot, err := openRoleSubdir(rolesParentRoot, srcName)
	if errors.Is(err, fs.ErrNotExist) {
		return a.store.DuplicateProject(project.ID, english, "", nil)
	}
	if err != nil {
		return 0, fmt.Errorf("open source project private directory: %w", err)
	}

	stagingDir, err := os.MkdirTemp(filepath.Join(a.store.DataDir(), "project-roles"), ".duplicate-*")
	if err != nil {
		_ = srcRoot.Close()
		return 0, err
	}
	stagingBase := filepath.Base(stagingDir)
	renamed := false
	defer func() {
		if !renamed {
			_ = rolesParentRoot.RemoveAll(stagingBase)
		}
	}()

	dstRoot, err := openRoleSubdir(rolesParentRoot, stagingBase)
	if err != nil {
		_ = srcRoot.Close()
		return 0, err
	}
	copyErr := copyRootTree(srcRoot, dstRoot)
	srcCloseErr := srcRoot.Close()
	dstCloseErr := dstRoot.Close()
	if err := errors.Join(copyErr, srcCloseErr, dstCloseErr); err != nil {
		return 0, err
	}

	return a.store.DuplicateProject(project.ID, english, "", func(newID int64) (func(), error) {
		targetName := strconv.FormatInt(newID, 10)
		if _, err := rolesParentRoot.Lstat(targetName); err == nil {
			return nil, fmt.Errorf("target project private directory already exists: %s", targetName)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if err := rolesParentRoot.Rename(stagingBase, targetName); err != nil {
			return nil, err
		}
		renamed = true
		return func() {
			_ = rolesParentRoot.RemoveAll(targetName)
		}, nil
	})
}

// copyRootTree 在两个受限的 os.Root 之间安全复制全部目录与常规文件，拒绝符号链接和非常规文件。
func copyRootTree(src, dst *os.Root) error {
	return fs.WalkDir(src.FS(), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if name == "." {
			return nil
		}
		rel := filepath.FromSlash(name)
		if !filepath.IsLocal(rel) {
			return fmt.Errorf("invalid relative path %q", name)
		}
		info, err := src.Lstat(rel)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink is not allowed: %s", name)
		}
		if info.IsDir() {
			return dst.MkdirAll(rel, 0700)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported non-regular file: %s", name)
		}
		if err := dst.MkdirAll(filepath.Dir(rel), 0700); err != nil {
			return err
		}
		return copyRegularFile(src, dst, rel)
	})
}

func copyRegularFile(src, dst *os.Root, rel string) error {
	in, err := src.Open(rel)
	if err != nil {
		return err
	}
	defer in.Close()

	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("unsupported non-regular file: %s", filepath.ToSlash(rel))
	}

	out, err := dst.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	return errors.Join(copyErr, closeErr)
}
