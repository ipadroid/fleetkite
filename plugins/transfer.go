package plugins

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/executor"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/pkg/sftp"
)

type TransferPlugin struct{}

func init() {
	plugin.Register(&TransferPlugin{})
}

func (p *TransferPlugin) Name() string {
	return "transfer_file"
}

type transferOptions struct {
	localPath  string
	remotePath string
	direction  string
	recursive  bool
	compressed bool
	excludes   []string
}

// parseTransferOptions 解析并校验 transfer_file 参数；仅在 Validate 阶段允许未渲染的枚举/布尔模板。
func parseTransferOptions(args map[string]any, allowTemplates bool) (transferOptions, error) {
	var opts transferOptions
	var err error

	if opts.localPath, err = config.GetStringArg(args, "local_path", ""); err != nil {
		return transferOptions{}, err
	}
	if opts.localPath == "" {
		return transferOptions{}, fmt.Errorf("local_path is required")
	}

	if opts.remotePath, err = config.GetStringArg(args, "remote_path", ""); err != nil {
		return transferOptions{}, err
	}
	if opts.remotePath == "" {
		return transferOptions{}, fmt.Errorf("remote_path is required")
	}

	directionTemplated := false
	if value, ok := args["direction"].(string); ok && allowTemplates && strings.Contains(value, "{{") {
		directionTemplated = true
	} else {
		opts.direction, err = config.GetStringArg(args, "direction", "upload")
		if err != nil {
			return transferOptions{}, err
		}
		if opts.direction != "upload" && opts.direction != "download" {
			return transferOptions{}, fmt.Errorf("direction must be either 'upload' or 'download'")
		}
	}

	recursiveTemplated := false
	if value, ok := args["recursive"].(string); ok && allowTemplates && strings.Contains(value, "{{") {
		recursiveTemplated = true
	} else {
		opts.recursive, err = config.GetBoolArg(args, "recursive", false)
		if err != nil {
			return transferOptions{}, err
		}
	}

	_, hasExclude := args["exclude"]
	if hasExclude {
		opts.excludes, err = config.GetStringSliceArg(args, "exclude")
		if err != nil {
			return transferOptions{}, err
		}
	}

	compressionTemplated := false
	if value, ok := args["compression"].(string); ok && allowTemplates && strings.Contains(value, "{{") {
		compressionTemplated = true
	} else {
		compression, err := config.GetStringArg(args, "compression", "none")
		if err != nil || (compression != "none" && compression != "gzip") {
			return transferOptions{}, fmt.Errorf("compression must be none or gzip")
		}
		opts.compressed = compression == "gzip"
	}

	if !recursiveTemplated {
		if !directionTemplated && opts.recursive && opts.direction != "upload" {
			return transferOptions{}, fmt.Errorf("recursive transfer supports upload")
		}
		if hasExclude && !opts.recursive {
			return transferOptions{}, fmt.Errorf("exclude requires recursive upload")
		}
		if !compressionTemplated && opts.compressed && !opts.recursive {
			return transferOptions{}, fmt.Errorf("gzip compression requires recursive upload")
		}
	}

	return opts, nil
}

func (p *TransferPlugin) Validate(args map[string]interface{}) error {
	_, err := parseTransferOptions(args, true)
	return err
}

func (p *TransferPlugin) ValidateRendered(args map[string]any) error {
	_, err := parseTransferOptions(args, false)
	return err
}

func (p *TransferPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	result, _, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
	return result, err
}

func (p *TransferPlugin) ExecuteWithWriteOutcome(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, plugin.WriteOutcome, error) {
	var writes plugin.WriteOutcome
	opts, err := parseTransferOptions(args, false)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}
	localPath := opts.localPath
	remotePath := opts.remotePath
	direction := opts.direction
	recursive := opts.recursive
	compressed := opts.compressed
	excludes := opts.excludes

	// Prepare template variables using secure methods
	var templateData map[string]interface{}
	if vs, ok := ctx.Value(plugin.ContextKeyVars).(*plugin.VariableStore); ok {
		// Use GetAllForTemplate which masks sensitive values
		templateData = vs.GetAllForTemplate()
	} else {
		templateData = make(map[string]interface{})
		// Fallback: only add non-sensitive data
		templateData["ip"] = conn.Address()
	}

	// Use secure template rendering with custom resolver for sensitive data
	secureResolver := func(key string) string {
		if vs, ok := ctx.Value(plugin.ContextKeyVars).(*plugin.VariableStore); ok {
			if val, exists := vs.GetSensitive(key); exists {
				return val
			}
		}
		return ""
	}

	// Apply template rendering to both paths
	localPath = util.RenderTemplateSecure(localPath, templateData, secureResolver)
	remotePath = util.RenderTemplateSecure(remotePath, templateData, secureResolver)

	store, err := privilegedStore(ctx, conn, args)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}
	if recursive {
		workspace, _ := ctx.Value(plugin.ContextKeyWorkspace).(string)
		count, writes, err := executor.TransferDirectoryWithOutcome(ctx, conn, store, workspace, localPath, remotePath, excludes, transferSecurity(ctx), compressed)
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, writes, err
		}
		if count == 0 {
			return plugin.Result{Status: plugin.StatusOk, Msg: "Remote directory is up to date"}, writes, nil
		}
		if plugin.IsCheckMode(ctx) {
			return plugin.Result{Status: plugin.StatusChanged, Msg: fmt.Sprintf("[check mode] would upload %d directory entries", count)}, writes, nil
		}
		return plugin.Result{Status: plugin.StatusChanged, Msg: fmt.Sprintf("Uploaded %d directory entries", count)}, writes, nil
	}

	if store != nil {
		if direction == "download" {
			result, err := privilegedDownload(ctx, store, remotePath, localPath)
			return localFileOutcome(ctx, result, err)
		}
		attrs := fileAttrs(args)
		prior, err := store.Snapshot(ctx, remotePath, attrs)
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, writes, err
		}
		data, err := readLocalTransferFile(ctx, localPath)
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, writes, err
		}
		return updatePrivilegedFileWithOutcome(ctx, store, remotePath, prior, attrs, data, false)
	}

	var msg string
	var status string

	switch direction {
	case "upload":
		// Check if file needs to be uploaded (idempotency)
		needsUpload, checkErr := p.needsUpload(conn, localPath, remotePath)
		if checkErr != nil {
			// If we can't check, proceed with upload
			needsUpload = true
		}

		if !needsUpload {
			return plugin.Result{
				Status: plugin.StatusOk,
				Msg:    fmt.Sprintf("File %s is already up to date", remotePath),
			}, writes, nil
		}

		var diffOutput string
		if plugin.IsDiffMode(ctx) {
			oldContent := ""
			if conn != nil && conn.GetClient() != nil {
				if sftpClient, err := sftp.NewClient(conn.GetClient()); err == nil {
					if remoteFile, err := sftpClient.Open(remotePath); err == nil {
						if oldBytes, err := io.ReadAll(remoteFile); err == nil {
							if !strings.Contains(string(oldBytes), "\x00") {
								oldContent = string(oldBytes)
							}
						}
						remoteFile.Close()
					}
					sftpClient.Close()
				}
			}
			if newBytes, err := os.ReadFile(localPath); err == nil {
				if !strings.Contains(string(newBytes), "\x00") {
					diffOutput = util.GenerateUnifiedDiff(remotePath, oldContent, string(newBytes))
				}
			}
		}

		if plugin.IsCheckMode(ctx) {
			res := plugin.Result{
				Status: plugin.StatusChanged,
				Msg:    fmt.Sprintf("[check mode] would upload file %s to %s", localPath, remotePath),
			}
			if diffOutput != "" {
				res.Data = map[string]interface{}{"diff": diffOutput}
			}
			return res, writes, nil
		}

		// Local -> Remote
		writes, err = executor.TransferFileWithOutcome(ctx, conn.GetClient(), localPath, remotePath, transferSecurity(ctx))
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, writes, err
		}
		res := plugin.Result{
			Status: plugin.StatusChanged,
			Msg:    fmt.Sprintf("File uploaded from %s to %s", localPath, remotePath),
		}
		if diffOutput != "" {
			res.Data = map[string]interface{}{"diff": diffOutput}
		}
		return res, writes, nil

	case "download":
		// Check if file needs to be downloaded (idempotency)
		needsDownload, checkErr := p.needsDownload(conn, remotePath, localPath)
		if checkErr != nil {
			// If we can't check, proceed with download
			needsDownload = true
		}

		if !needsDownload {
			return plugin.Result{
				Status: plugin.StatusOk,
				Msg:    fmt.Sprintf("File %s is already up to date", localPath),
			}, writes, nil
		}

		if plugin.IsCheckMode(ctx) {
			return plugin.Result{
				Status: plugin.StatusChanged,
				Msg:    fmt.Sprintf("[check mode] would download file %s to %s", remotePath, localPath),
			}, writes, nil
		}

		// Remote -> Local
		writes, err = executor.DownloadFileWithOutcome(ctx, conn.GetClient(), remotePath, localPath, transferSecurity(ctx))
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, writes, err
		}
		status = plugin.StatusChanged
		msg = fmt.Sprintf("File downloaded from %s to %s", remotePath, localPath)

	default:
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("invalid direction: %s", direction)
	}

	return plugin.Result{
		Status: status,
		Msg:    msg,
	}, writes, nil
}

func readLocalTransferFile(ctx context.Context, name string) ([]byte, error) {
	limit := int64(100 << 20)
	if security := transferSecurity(ctx); security != nil && security.MaxFileSize > 0 {
		limit = security.MaxFileSize
	}
	info, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("local source must be a regular file within the transfer size limit")
	}
	file, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = fmt.Errorf("local source exceeds transfer size limit")
	}
	return data, err
}

func privilegedDownload(ctx context.Context, store *executor.PrivilegedFileStore, source, dest string) (plugin.Result, error) {
	failed := plugin.Result{Status: plugin.StatusFailed}
	snapshot, err := store.Snapshot(ctx, source, executor.FileAttributes{})
	if err != nil {
		return failed, err
	}
	if !snapshot.Exists {
		return failed, fmt.Errorf("remote source does not exist")
	}
	local, err := readLocalTransferFile(ctx, dest)
	if err != nil && !os.IsNotExist(err) {
		return failed, err
	}
	if err == nil && bytes.Equal(local, snapshot.Contents) {
		return plugin.Result{Status: plugin.StatusOk, Msg: "Local file is already up to date"}, nil
	}
	if plugin.IsCheckMode(ctx) {
		return plugin.Result{Status: plugin.StatusChanged, Msg: "[check mode] would download privileged file"}, nil
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return failed, err
	}
	if err := atomicLocalWrite(ctx, dest, snapshot.Contents, 0600); err != nil {
		return failed, err
	}
	return plugin.Result{Status: plugin.StatusChanged, Msg: "Downloaded privileged file"}, nil
}

// needsUpload checks if local file differs from remote file.
func (p *TransferPlugin) needsUpload(conn plugin.ServerConnection, localPath, remotePath string) (bool, error) {
	// Get local file hash
	localHash, err := util.GetFileHash(localPath)
	if err != nil {
		return true, err
	}

	// Get remote file hash
	sftpClient, err := sftp.NewClient(conn.GetClient())
	if err != nil {
		return true, err
	}
	defer sftpClient.Close()

	remoteHash, err := util.GetRemoteFileHash(sftpClient, remotePath)
	if err != nil {
		// Remote file doesn't exist or can't be read, needs upload
		return true, nil
	}

	// Compare hashes
	return localHash != remoteHash, nil
}

// needsDownload checks if remote file differs from local file
func (p *TransferPlugin) needsDownload(conn plugin.ServerConnection, remotePath, localPath string) (bool, error) {
	// Get remote file hash
	sftpClient, err := sftp.NewClient(conn.GetClient())
	if err != nil {
		return true, err
	}
	defer sftpClient.Close()

	remoteHash, err := util.GetRemoteFileHash(sftpClient, remotePath)
	if err != nil {
		return true, err
	}

	// Get local file hash
	localHash, err := util.GetFileHash(localPath)
	if err != nil {
		// Local file doesn't exist or can't be read, needs download
		return true, nil
	}

	// Compare hashes
	return localHash != remoteHash, nil
}

func (p *TransferPlugin) SupportsCheckMode() bool { return true }
