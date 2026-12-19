package plugins

import (
	"context"
	"fmt"
	"github.com/ipadroid/fleetkite/pkg/util"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

// StatPlugin implements the stat functionality
// Compatible with Ansible's stat module
type StatPlugin struct{}

func init() {
	plugin.Register(&StatPlugin{})
}

func (p *StatPlugin) Name() string {
	return "stat"
}

func (p *StatPlugin) Validate(args map[string]interface{}) error {
	path, _ := config.GetStringArg(args, "path", "")
	if path == "" {
		return fmt.Errorf("stat requires 'path' parameter")
	}

	// Path should be absolute for remote operations (allow variables)
	if !filepath.IsAbs(path) && !strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "~") && !strings.Contains(path, "{{") && !strings.Contains(path, "${") {
		return fmt.Errorf("path should be absolute, got: %s", path)
	}

	return nil
}

func (p *StatPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	// Get VariableStore from context
	vs, _ := ctx.Value(plugin.ContextKeyVars).(*plugin.VariableStore)

	// Extract parameters
	path, _ := config.GetStringArg(args, "path", "")
	getChecksum, _ := config.GetBoolArg(args, "get_checksum", false)
	getMd5, _ := config.GetBoolArg(args, "get_md5", false)
	follow, _ := config.GetBoolArg(args, "follow", false)

	// Render path with variables
	if vs != nil {
		allVars := vs.GetAll()
		path = plugin.RenderString(path, allVars)
	}

	if _, local := plugin.LocalFromContext(ctx); local {
		return localStat(ctx, path, follow, getChecksum, getMd5)
	}
	displayPath := path
	// Expand ~ to home directory if needed
	if strings.HasPrefix(path, "~") {
		// For remote systems, we'll use the shell to expand
		path = `"$HOME"` + util.ShellEscape(strings.TrimPrefix(path, "~"))
	} else {
		path = util.ShellEscape(path)
	}

	// Create session
	session, err := conn.NewSession()
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to create session: %w", err)
	}
	defer session.Close()

	// Build stat command
	statCmd := "stat"
	if follow {
		statCmd += " -L"
	}

	// Format: %n:name %s:size %A:perms %U:user %G:group %Y:mtime %X:atime %C:charset
	// For checksum, we'll use md5sum or sha256sum separately
	statFormat := "%n|%s|%A|%U|%G|%Y|%X|%F"
	statCmd += fmt.Sprintf(" -c '%s' %s 2>/dev/null", statFormat, path)

	output, err := session.CombinedOutput(statCmd)
	if err != nil {
		// File doesn't exist or error
		return plugin.Result{
			Status: plugin.StatusOk,
			Msg:    fmt.Sprintf("Path %s does not exist or is not accessible", path),
			Data: map[string]interface{}{
				"exists": false,
				"path":   displayPath,
			},
		}, nil
	}

	outputStr := strings.TrimSpace(string(output))
	if outputStr == "" {
		return plugin.Result{
			Status: plugin.StatusOk,
			Msg:    fmt.Sprintf("Path %s does not exist", path),
			Data: map[string]interface{}{
				"exists": false,
				"path":   displayPath,
			},
		}, nil
	}

	// Parse stat output
	parts := strings.Split(outputStr, "|")
	if len(parts) != 8 {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("unexpected stat output format")
	}

	// Extract file info
	name := parts[0]
	sizeStr := parts[1]
	perms := parts[2]
	user := parts[3]
	group := parts[4]
	mtime := parts[5]
	atime := parts[6]
	fileType := parts[7]

	// Parse size as int64
	size, _ := strconv.ParseInt(sizeStr, 10, 64)

	// Parse permissions
	isDir := fileType == "directory"
	isReg := strings.HasPrefix(fileType, "regular")
	isLink := fileType == "symbolic link"

	// Build stat result
	statResult := map[string]interface{}{
		"exists": true,
		"path":   displayPath,
		"name":   name,
		"size":   size,
		"perms":  perms,
		"user":   user,
		"group":  group,
		"mtime":  mtime,
		"atime":  atime,
		"isdir":  isDir,
		"isreg":  isReg,
		"islnk":  isLink,
		"ischr":  fileType == "character special file",
		"isblk":  fileType == "block special file",
		"isfifo": fileType == "fifo",
		"issock": fileType == "socket",
	}

	// Get checksum if requested
	if getChecksum || getMd5 {
		var checksum string
		var checksumErr error

		if getMd5 {
			checksum, checksumErr = p.getRemoteChecksum(conn, path, "md5sum")
			if checksumErr == nil {
				statResult["md5"] = checksum
			}
		}

		if getChecksum {
			checksum, checksumErr = p.getRemoteChecksum(conn, path, "sha256sum")
			if checksumErr == nil {
				statResult["checksum"] = checksum
			}
		}
	}

	return plugin.Result{
		Status: plugin.StatusOk,
		Msg:    fmt.Sprintf("Stat info for %s", displayPath),
		Data:   statResult,
	}, nil
}

// getChecksum calculates checksum of remote file
func (p *StatPlugin) getChecksum(session interface{ CombinedOutput(string) ([]byte, error) }, path string, algo string) (string, error) {
	cmd := fmt.Sprintf("%s %s 2>/dev/null | cut -d' ' -f1", algo, path)
	output, err := session.CombinedOutput(cmd)
	if err != nil {
		return "", fmt.Errorf("failed to calculate %s: %w", algo, err)
	}
	return strings.TrimSpace(string(output)), nil
}

func (p *StatPlugin) SupportsCheckMode() bool { return true }
func (p *StatPlugin) SupportsLocalMode() bool { return true }

func (p *StatPlugin) getRemoteChecksum(conn plugin.ServerConnection, path, algo string) (string, error) {
	session, err := conn.NewSession()
	if err != nil {
		return "", err
	}
	defer session.Close()
	return p.getChecksum(session, path, algo)
}
