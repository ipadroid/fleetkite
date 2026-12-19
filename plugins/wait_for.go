package plugins

import (
	"context"
	"fmt"
	"github.com/ipadroid/fleetkite/pkg/util"
	"io"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

// WaitForPlugin implements the wait_for functionality
// Compatible with Ansible's wait_for module
type WaitForPlugin struct{}

func init() {
	plugin.Register(&WaitForPlugin{})
}

func (p *WaitForPlugin) Name() string {
	return "wait_for"
}

func (p *WaitForPlugin) Validate(args map[string]interface{}) error {
	// At least one of port, path, or host should be specified
	port, _ := config.GetIntArg(args, "port", 0)
	path, _ := config.GetStringArg(args, "path", "")
	host, _ := config.GetStringArg(args, "host", "")

	if port == 0 && path == "" && host == "" {
		return fmt.Errorf("wait_for requires at least one of: port, path, or host")
	}

	// Validate timeout
	timeout, _ := config.GetIntArg(args, "timeout", 300)
	if timeout < 0 {
		return fmt.Errorf("timeout must be non-negative")
	}

	return nil
}

func (p *WaitForPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	if err := p.Validate(args); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, err
	}
	port, _ := config.GetIntArg(args, "port", 0)
	file, _ := config.GetStringArg(args, "path", "")
	host, _ := config.GetStringArg(args, "host", "")
	seconds, _ := config.GetIntArg(args, "timeout", 300)
	delay, _ := config.GetIntArg(args, "delay", 0)
	state, _ := config.GetStringArg(args, "state", "started")
	search, _ := config.GetStringArg(args, "search_regex", "")
	exclude, _ := config.GetStringArg(args, "exclude_regex", "")
	if state != "started" && state != "stopped" && state != "present" && state != "absent" {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("invalid wait_for state %q", state)
	}
	if port < 0 || port > 65535 {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("invalid port")
	}
	var searchRE, excludeRE *regexp.Regexp
	var err error
	if search != "" {
		searchRE, err = regexp.Compile(search)
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, err
		}
	}
	if exclude != "" {
		excludeRE, err = regexp.Compile(exclude)
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, err
		}
	}
	if err = waitForDelay(ctx, time.Duration(delay)*time.Second); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, err
	}
	if seconds > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
		defer cancel()
	}
	if host == "" {
		host = "127.0.0.1"
	}
	wantAbsent := state == "absent" || state == "stopped"
	for {
		if ctx.Err() != nil {
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("wait_for condition not met: %w", ctx.Err())
		}
		satisfied := false
		if file != "" {
			present, content, err := waitForFile(ctx, conn, file, searchRE != nil || excludeRE != nil)
			if err != nil {
				return plugin.Result{Status: plugin.StatusFailed}, err
			}
			satisfied = (wantAbsent && !present) || (!wantAbsent && present)
			if satisfied && !wantAbsent {
				if searchRE != nil {
					satisfied = searchRE.MatchString(content)
				}
				if excludeRE != nil && excludeRE.MatchString(content) {
					satisfied = false
				}
			}
		} else {
			ports := []int{port}
			if port == 0 {
				ports = []int{22, 80, 443}
			}
			reachable := false
			for _, candidate := range ports {
				probeCtx, cancel := context.WithTimeout(ctx, time.Second)
				// SSH direct-tcpip makes localhost and private addresses relative to the
				// managed host rather than the controller's network namespace.
				endpoint := net.JoinHostPort(host, strconv.Itoa(candidate))
				dial := (&net.Dialer{}).DialContext
				if _, local := plugin.LocalFromContext(ctx); !local {
					dial = conn.GetClient().DialContext
				}
				socket, err := dial(probeCtx, "tcp", endpoint)
				cancel()
				if err == nil {
					socket.Close()
					reachable = true
					break
				}
			}
			satisfied = reachable != wantAbsent
		}
		if satisfied {
			return plugin.Result{Status: plugin.StatusOk, Msg: "wait_for condition satisfied"}, nil
		}
		if seconds == 0 {
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("wait_for condition not met")
		}
		if err := waitForDelay(ctx, 250*time.Millisecond); err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("wait_for condition not met: %w", err)
		}
	}
}
func waitForFile(ctx context.Context, conn plugin.ServerConnection, file string, read bool) (bool, string, error) {
	if _, local := plugin.LocalFromContext(ctx); local {
		name, err := localTaskPath(ctx, file)
		if err != nil {
			return false, "", err
		}
		info, err := os.Stat(name)
		if os.IsNotExist(err) {
			return false, "", nil
		}
		if err != nil || !read {
			return err == nil, "", err
		}
		if !info.Mode().IsRegular() {
			return true, "", fmt.Errorf("content matching requires a regular file")
		}
		open, err := os.Open(name)
		if err != nil {
			return true, "", err
		}
		defer open.Close()
		body, err := io.ReadAll(io.LimitReader(open, 65536))
		return true, string(body), err
	}
	session, err := conn.NewSession()
	if err != nil {
		return false, "", err
	}
	defer session.Close()
	command := fmt.Sprintf("if test -e %s; then printf 'PRESENT\n'; head -c 65536 -- %s; else printf 'ABSENT\n'; fi", util.ShellEscape(file), util.ShellEscape(file))
	output, err := session.CombinedOutput(command)
	return strings.HasPrefix(string(output), "PRESENT\n"), strings.TrimPrefix(string(output), "PRESENT\n"), err
}

func waitForDelay(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
func (p *WaitForPlugin) SupportsCheckMode() bool { return true }
func (p *WaitForPlugin) SupportsLocalMode() bool { return true }
