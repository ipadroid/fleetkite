package plugins

import (
	"context"
	"fmt"
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

type GitPlugin struct{}

func init() {
	plugin.Register(&GitPlugin{})
}

func (p *GitPlugin) Name() string {
	return "git"
}

func (p *GitPlugin) Validate(args map[string]interface{}) error {
	if value, err := config.GetStringArg(args, "repo", ""); err != nil || value == "" {
		return fmt.Errorf("repo is required")
	}
	if value, err := config.GetStringArg(args, "dest", ""); err != nil || value == "" {
		return fmt.Errorf("dest is required")
	}
	return nil
}

func (p *GitPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	if plugin.IsCheckMode(ctx) {
		return plugin.Result{Status: plugin.StatusSkipped, Msg: "[check mode] git mutation skipped"}, nil
	}
	repo, _ := config.GetStringArg(args, "repo", "")
	dest, _ := config.GetStringArg(args, "dest", "")
	if repo == "" || dest == "" {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("repo and dest are required")
	}
	version, _ := config.GetStringArg(args, "version", "HEAD")
	force, _ := config.GetBoolArg(args, "force", false)
	prefix := "cd " + util.ShellEscape(dest) + " && "
	exists, err := p.runCommand(conn, "test -d "+util.ShellEscape(dest+"/.git")+" && echo exists")
	cloned := false
	if err != nil || strings.TrimSpace(exists) != "exists" {
		if _, err := p.runCommand(conn, "git clone -- "+util.ShellEscape(repo)+" "+util.ShellEscape(dest)); err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("git clone: %w", err)
		}
		cloned = true
	} else {
		currentURL, err := p.runCommand(conn, prefix+"git remote get-url origin")
		if err != nil || strings.TrimSpace(currentURL) != repo {
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("destination points to a different repository")
		}
		if _, err := p.runCommand(conn, prefix+"git fetch --tags origin"); err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("git fetch: %w", err)
		}
	}
	ref := version
	if version == "HEAD" {
		branch, err := p.runCommand(conn, prefix+"git symbolic-ref --quiet --short HEAD")
		if err == nil {
			ref = "refs/remotes/origin/" + strings.TrimSpace(branch)
		} else {
			ref = "refs/remotes/origin/HEAD"
		}
	} else {
		remoteRef := "refs/remotes/origin/" + version
		if _, err := p.runCommand(conn, prefix+"git show-ref --verify --quiet "+util.ShellEscape(remoteRef)); err == nil {
			ref = remoteRef
		}
	}
	target, err := p.runCommand(conn, prefix+"git rev-parse --verify --end-of-options "+util.ShellEscape(ref+"^{commit}"))
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("git target revision: %w", err)
	}
	target = strings.TrimSpace(target)
	current, err := p.runCommand(conn, prefix+"git rev-parse HEAD")
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, err
	}
	if strings.TrimSpace(current) == target {
		status := plugin.StatusOk
		if cloned {
			status = plugin.StatusChanged
		}
		return plugin.Result{Status: status, Msg: "repository at target revision"}, nil
	}
	if !force {
		changes, err := p.runCommand(conn, prefix+"git status --porcelain")
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, err
		}
		if strings.TrimSpace(changes) != "" {
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("local modifications exist; set force to overwrite")
		}
	}
	flag := ""
	if force {
		flag = " --force"
	}
	if _, err := p.runCommand(conn, prefix+"git checkout"+flag+" --detach "+util.ShellEscape(target)); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, err
	}
	return plugin.Result{Status: plugin.StatusChanged, Msg: "repository updated to " + target}, nil
}

func (p *GitPlugin) runCommand(conn plugin.ServerConnection, cmd string) (string, error) {
	session, err := conn.NewSession()
	if err != nil {
		return "", err
	}
	defer session.Close()

	output, err := session.CombinedOutput(cmd)
	return string(output), err
}
