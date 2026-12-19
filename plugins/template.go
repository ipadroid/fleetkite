package plugins

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/executor"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/pkg/sftp"
)

type TemplatePlugin struct{}

func init() {
	plugin.Register(&TemplatePlugin{})
}

func (p *TemplatePlugin) Name() string {
	return "template"
}

func (p *TemplatePlugin) Validate(args map[string]interface{}) error {
	src, _ := config.GetStringArg(args, "src", "")
	if src == "" {
		return fmt.Errorf("src is required for template plugin")
	}
	dest, _ := config.GetStringArg(args, "dest", "")
	if dest == "" {
		return fmt.Errorf("dest is required for template plugin")
	}
	_, _, err := templateOptions(args)
	return err
}

func templateOptions(args map[string]any) (string, []string, error) {
	engine, err := config.GetStringArg(args, "engine", "default")
	if err != nil || (engine != "default" && engine != "gotmpl") {
		return "", nil, fmt.Errorf("template engine must be default or gotmpl")
	}
	if raw, set := args["delimiters"]; set {
		delimiters, err := config.GetStringSliceArg(args, "delimiters")
		if engine != "gotmpl" || raw == nil || err != nil || len(delimiters) != 2 ||
			delimiters[0] == "" || delimiters[1] == "" || delimiters[0] == delimiters[1] {
			return "", nil, fmt.Errorf("delimiters requires gotmpl and two distinct nonempty strings")
		}
		return engine, delimiters, nil
	}
	return engine, nil, nil
}

func (p *TemplatePlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	result, _, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
	return result, err
}

func (p *TemplatePlugin) ExecuteWithWriteOutcome(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, plugin.WriteOutcome, error) {
	var writes plugin.WriteOutcome
	src, _ := config.GetStringArg(args, "src", "")
	dest, _ := config.GetStringArg(args, "dest", "")
	mode, _ := config.GetStringArg(args, "mode", "")

	// 1. Read local template
	content, err := readLocalTransferFile(ctx, src)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("failed to read source template %s: %w", src, err)
	}

	// 2. Prepare template variables using secure methods
	var vars map[string]interface{}
	if vs, ok := ctx.Value(plugin.ContextKeyVars).(*plugin.VariableStore); ok {
		// Use GetAllForTemplate which masks sensitive values
		vars = vs.GetAllForTemplate()
	} else {
		vars = make(map[string]interface{})
	}
	vars["ip"] = conn.Address()

	// Use secure template rendering with custom resolver for sensitive data
	secureResolver := func(key string) string {
		if vs, ok := ctx.Value(plugin.ContextKeyVars).(*plugin.VariableStore); ok {
			if val, exists := vs.GetSensitive(key); exists {
				return val
			}
		}
		return ""
	}

	// 3. Render content
	engine, delimiters, err := templateOptions(args)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}
	var rendered string
	if engine == "gotmpl" {
		if vs, ok := ctx.Value(plugin.ContextKeyVars).(*plugin.VariableStore); ok {
			vars = vs.GetAllForGoTemplate()
			vars["ip"] = conn.Address()
		}
		rendered, err = util.RenderGoTemplate(string(content), vars, delimiters)
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, writes, err
		}
	} else {
		rendered = util.RenderTemplateSecure(string(content), vars, secureResolver)
	}

	if _, local := plugin.LocalFromContext(ctx); local {
		result, err := localTemplate(ctx, args, dest, rendered)
		return localFileOutcome(ctx, result, err)
	}
	store, err := privilegedStore(ctx, conn, args)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}
	if store != nil {
		attrs := fileAttrs(args)
		prior, err := store.Snapshot(ctx, dest, attrs)
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, writes, err
		}
		return updatePrivilegedFileWithOutcome(ctx, store, dest, prior, attrs, []byte(rendered), false)
	}

	// 4. Check if remote file needs to be updated (idempotency)
	renderedHash := util.GetStringHash(rendered)
	remoteNeedsUpdate, checkErr := p.needsUpdate(conn, dest, renderedHash)
	if checkErr != nil {
		// If we can't check, proceed with update
		remoteNeedsUpdate = true
	}

	needsModeUpdate := false
	if mode != "" {
		currentMode, err := p.getFileMode(conn, dest)
		needsModeUpdate = err != nil || currentMode != strings.TrimLeft(mode, "0")
	}
	if !remoteNeedsUpdate && !needsModeUpdate {
		return plugin.Result{Status: plugin.StatusOk, Msg: fmt.Sprintf("Template %s is already up to date", dest)}, writes, nil
	}

	var diffOutput string
	if plugin.IsDiffMode(ctx) {
		oldContent := ""
		if conn != nil && conn.GetClient() != nil {
			if sftpClient, err := sftp.NewClient(conn.GetClient()); err == nil {
				if remoteFile, err := sftpClient.Open(dest); err == nil {
					if oldBytes, err := io.ReadAll(remoteFile); err == nil {
						oldContent = string(oldBytes)
					}
					remoteFile.Close()
				}
				sftpClient.Close()
			}
		}
		diffOutput = util.GenerateUnifiedDiff(dest, oldContent, rendered)
	}

	if plugin.IsCheckMode(ctx) {
		res := plugin.Result{
			Status: plugin.StatusChanged,
			Msg:    fmt.Sprintf("[check mode] would update template %s", dest),
		}
		if diffOutput != "" {
			res.Data = map[string]interface{}{"diff": diffOutput}
		}
		return res, writes, nil
	}

	// 5. Create a temporary local file with rendered content to use TransferFile
	tmpFile, err := os.CreateTemp("", "fleetkite-tpl-*")
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("failed to create temp file: %w", err)
	}
	defer os.Remove(tmpFile.Name())

	_, writeErr := tmpFile.WriteString(rendered)
	closeErr := tmpFile.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("failed to write to temp file: %w", err)
	}

	// 6. Transfer to remote
	if writes, err = executor.TransferFileWithOutcome(ctx, conn.GetClient(), tmpFile.Name(), dest, transferSecurity(ctx)); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("failed to transfer rendered template: %w", err)
	}

	// 7. Set mode if specified
	if mode != "" {
		session, err := conn.NewSession()
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("failed to create session for chmod: %w", err)
		}
		defer session.Close()
		if err := session.Run(fmt.Sprintf("chmod %s %s", util.ShellEscape(mode), util.ShellEscape(dest))); err != nil {
			writes.Unconfirmed = true
			return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("failed to set mode %s on %s: %w", mode, dest, err)
		}
	}

	res := plugin.Result{
		Status: plugin.StatusChanged,
		Msg:    fmt.Sprintf("Template %s rendered and transferred to %s", src, dest),
	}
	if diffOutput != "" {
		res.Data = map[string]interface{}{"diff": diffOutput}
	}
	return res, writes, nil
}

// needsUpdate checks if the remote file content differs from rendered content
func (p *TemplatePlugin) needsUpdate(conn plugin.ServerConnection, remotePath string, renderedHash string) (bool, error) {
	sftpClient, err := sftp.NewClient(conn.GetClient())
	if err != nil {
		return true, err
	}
	defer sftpClient.Close()

	remoteHash, err := util.GetRemoteFileHash(sftpClient, remotePath)
	if err != nil {
		// Remote file doesn't exist or can't be read, needs update
		return true, nil
	}

	return renderedHash != remoteHash, nil
}

// getFileMode gets the current mode of a remote file
func (p *TemplatePlugin) getFileMode(conn plugin.ServerConnection, remotePath string) (string, error) {
	session, err := conn.NewSession()
	if err != nil {
		return "", err
	}
	defer session.Close()

	output, err := session.CombinedOutput(fmt.Sprintf("stat -c '%%a' -- %s", util.ShellEscape(remotePath)))
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(string(output)), nil
}

func (p *TemplatePlugin) SupportsCheckMode() bool { return true }
func (p *TemplatePlugin) SupportsLocalMode() bool { return true }
