package plugins

import (
	"context"
	"fmt"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

type GitPlugin struct{}

var _ plugin.WriteAwarePlugin = (*GitPlugin)(nil)

func init() {
	plugin.Register(&GitPlugin{})
}

func (p *GitPlugin) Name() string {
	return "git"
}

type gitOptions struct {
	repo    string
	dest    string
	version string
	force   bool
}

// parseGitOptions 校验并解析 git 插件参数；仅在 Validate 阶段允许未渲染的布尔模板。
func parseGitOptions(args map[string]any, allowTemplates bool) (gitOptions, error) {
	var opts gitOptions
	var err error

	if opts.repo, err = config.GetStringArg(args, "repo", ""); err != nil {
		return gitOptions{}, err
	}
	if opts.repo == "" {
		return gitOptions{}, fmt.Errorf("repo is required")
	}
	if opts.dest, err = config.GetStringArg(args, "dest", ""); err != nil {
		return gitOptions{}, err
	}
	if opts.dest == "" {
		return gitOptions{}, fmt.Errorf("dest is required")
	}
	if opts.version, err = config.GetStringArg(args, "version", "HEAD"); err != nil {
		return gitOptions{}, err
	}
	if opts.force, err = parseBoolOption(args, "force", allowTemplates); err != nil {
		return gitOptions{}, err
	}
	return opts, nil
}

func (p *GitPlugin) Validate(args map[string]interface{}) error {
	_, err := parseGitOptions(args, true)
	return err
}

// ValidateRendered 严格校验模板渲染后的 git 插件参数，拒绝未解析的布尔模板。
func (p *GitPlugin) ValidateRendered(args map[string]any) error {
	_, err := parseGitOptions(args, false)
	return err
}

func (p *GitPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	result, _, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
	return result, err
}

func (p *GitPlugin) ExecuteWithWriteOutcome(ctx context.Context, conn plugin.ServerConnection, args map[string]any) (plugin.Result, plugin.WriteOutcome, error) {
	var writes plugin.WriteOutcome
	if plugin.IsCheckMode(ctx) {
		return plugin.Result{Status: plugin.StatusSkipped, Msg: "[check mode] git mutation skipped"}, writes, nil
	}
	opts, err := parseGitOptions(args, false)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}
	repo, dest, version, force := opts.repo, opts.dest, opts.version, opts.force
	prefix := "cd " + util.ShellEscape(dest) + " && "
	exists, err := queryRemote(conn, "test -d "+util.ShellEscape(dest+"/.git")+" && echo exists")
	cloned := hasRemoteExitStatus(err, 1) && exists == ""
	if err != nil && !cloned {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("git destination probe: %w", err)
	}
	if err == nil && exists != "exists" {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("unexpected git destination probe output")
	}
	if cloned {
		if _, err := runRemoteCommand(ctx, conn, "git clone -- "+util.ShellEscape(repo)+" "+util.ShellEscape(dest), &writes); err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("git clone: %w", err)
		}
	} else {
		currentURL, err := queryRemote(conn, prefix+"git remote get-url origin")
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("git origin query: %w", err)
		}
		if currentURL != repo {
			return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("destination points to a different repository")
		}
		if _, err := runRemoteCommand(ctx, conn, prefix+"git fetch --tags origin", &writes); err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("git fetch: %w", err)
		}
	}
	ref := version
	if version == "HEAD" {
		branch, err := queryRemote(conn, prefix+"git symbolic-ref --quiet --short HEAD")
		if err == nil {
			ref = "refs/remotes/origin/" + branch
		} else if hasRemoteExitStatus(err, 1) && branch == "" {
			ref = "refs/remotes/origin/HEAD"
		} else {
			return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("git symbolic-ref: %w", err)
		}
	} else {
		remoteRef := "refs/remotes/origin/" + version
		if out, err := queryRemote(conn, prefix+"git show-ref --verify --quiet "+util.ShellEscape(remoteRef)); err == nil {
			ref = remoteRef
		} else if !hasRemoteExitStatus(err, 1) || out != "" {
			return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("git show-ref: %w", err)
		}
	}
	target, err := queryRemote(conn, prefix+"git rev-parse --verify --end-of-options "+util.ShellEscape(ref+"^{commit}"))
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("git target revision: %w", err)
	}
	current, err := queryRemote(conn, prefix+"git rev-parse HEAD")
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}
	if current == target {
		status := plugin.StatusOk
		if cloned {
			status = plugin.StatusChanged
		}
		return plugin.Result{Status: status, Msg: "repository at target revision"}, writes, nil
	}
	if !force {
		changes, err := queryRemote(conn, prefix+"git status --porcelain")
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, writes, err
		}
		if changes != "" {
			return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("local modifications exist; set force to overwrite")
		}
	}
	flag := ""
	if force {
		flag = " --force"
	}
	if _, err := runRemoteCommand(ctx, conn, prefix+"git checkout"+flag+" --detach "+util.ShellEscape(target), &writes); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}
	return plugin.Result{Status: plugin.StatusChanged, Msg: "repository updated to " + target}, writes, nil
}
