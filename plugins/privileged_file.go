package plugins

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/executor"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

func privilegedStore(ctx context.Context, conn plugin.ServerConnection, args map[string]any) (*executor.PrivilegedFileStore, error) {
	return executor.NewPrivilegedFileStore(ctx, conn, args, transferSecurity(ctx))
}

func fileAttrs(args map[string]any) executor.FileAttributes {
	mode, _ := config.GetStringArg(args, "mode", "")
	owner, _ := config.GetStringArg(args, "owner", "")
	group, _ := config.GetStringArg(args, "group", "")
	return executor.FileAttributes{Mode: mode, Owner: owner, Group: group}
}

func updatePrivilegedFile(ctx context.Context, store *executor.PrivilegedFileStore, dest string,
	prior executor.FileSnapshot, attrs executor.FileAttributes, data []byte, backup bool) (plugin.Result, error) {
	result, _, err := updatePrivilegedFileWithOutcome(ctx, store, dest, prior, attrs, data, backup)
	return result, err
}

func updatePrivilegedFileWithOutcome(ctx context.Context, store *executor.PrivilegedFileStore, dest string,
	prior executor.FileSnapshot, attrs executor.FileAttributes, data []byte, backup bool) (plugin.Result, plugin.WriteOutcome, error) {
	var writes plugin.WriteOutcome
	if prior.Exists && prior.MatchesAttributes && bytes.Equal(prior.Contents, data) {
		return plugin.Result{Status: plugin.StatusOk, Msg: "Privileged file is already up to date"}, writes, nil
	}
	result := plugin.Result{Status: plugin.StatusChanged, Msg: fmt.Sprintf("Updated privileged file %s", dest)}
	if plugin.IsDiffMode(ctx) && isDiffText(prior.Contents) && isDiffText(data) {
		diff := util.GenerateUnifiedDiff(dest, string(prior.Contents), string(data))
		if diff != "" {
			result.Data = map[string]any{"diff": diff}
		}
	}
	if plugin.IsCheckMode(ctx) {
		result.Msg = fmt.Sprintf("[check mode] would update privileged file %s", dest)
		return result, writes, nil
	}
	if backup && prior.Exists && !bytes.Equal(prior.Contents, data) {
		name := dest + "." + time.Now().UTC().Format("20060102-150405.000000000") + ".bak"
		var err error
		writes, err = store.WriteWithOutcome(ctx, name, executor.FileSnapshot{Identity: "missing"}, executor.FileAttributes{Mode: "0600"}, prior.Contents)
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, writes, err
		}
	}
	target, err := store.WriteWithOutcome(ctx, dest, prior, attrs, data)
	writes.Merge(target)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}
	return result, writes, nil
}

func isDiffText(data []byte) bool {
	return len(data) <= 1<<20 && utf8.Valid(data) && bytes.IndexByte(data, 0) < 0
}

func atomicLocalWrite(ctx context.Context, dest string, data []byte, mode os.FileMode) error {
	parent := filepath.Dir(dest)
	file, err := os.CreateTemp(parent, ".fleetkite-write-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Chmod(mode); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(file.Name(), dest)
}

// localFileOutcome is for single atomic replacements without a backup or
// post-rename steps. Only a completed rename can change the target.
func localFileOutcome(ctx context.Context, result plugin.Result, err error) (plugin.Result, plugin.WriteOutcome, error) {
	applied := !plugin.IsCheckMode(ctx) && err == nil && result.Status == plugin.StatusChanged
	return result, plugin.WriteOutcome{Applied: applied}, err
}
