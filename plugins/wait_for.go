package plugins

import (
	"context"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

const (
	defaultWaitForTimeout = 300
	defaultWaitForDelay   = 0
	maxWaitForSeconds     = min(int64(math.MaxInt), int64(math.MaxInt64/time.Second))
)

var _ plugin.RenderedValidator = (*WaitForPlugin)(nil)

// WaitForPlugin implements the wait_for functionality
// Compatible with Ansible's wait_for module
type WaitForPlugin struct{}

type waitForOptions struct {
	port      int
	path      string
	host      string
	timeout   int
	delay     int
	state     string
	searchRE  *regexp.Regexp
	excludeRE *regexp.Regexp
}

func init() {
	plugin.Register(&WaitForPlugin{})
}

func (p *WaitForPlugin) Name() string {
	return "wait_for"
}

func (p *WaitForPlugin) Validate(args map[string]interface{}) error {
	_, err := parseWaitForOptions(args, true)
	return err
}

// ValidateRendered 严格校验模板渲染后的 wait_for 参数，拒绝未渲染模板与非法值。
func (p *WaitForPlugin) ValidateRendered(args map[string]any) error {
	_, err := parseWaitForOptions(args, false)
	return err
}

// parseWaitForOptions 统一解析并校验 wait_for 的全部消费字段；仅在 Validate 阶段允许模板占位。
// 所有错误信息仅描述字段与约束，不回显原始参数值。
func parseWaitForOptions(args map[string]any, allowTemplates bool) (waitForOptions, error) {
	opts := waitForOptions{
		timeout: defaultWaitForTimeout,
		delay:   defaultWaitForDelay,
		state:   "started",
	}
	var err error

	if opts.path, err = config.GetStringArg(args, "path", ""); err != nil {
		return waitForOptions{}, err
	}
	if opts.host, err = config.GetStringArg(args, "host", ""); err != nil {
		return waitForOptions{}, err
	}

	rawPort, portSet := args["port"]
	if portSet {
		if v, ok := rawPort.(string); ok && allowTemplates && strings.Contains(v, "{{") {
			// 静态校验阶段放行模板端口
		} else {
			port, ok := unsignedDecimal(rawPort)
			if !ok || port < 1 || port > 65535 {
				return waitForOptions{}, fmt.Errorf("argument 'port' must be an integer between 1 and 65535")
			}
			opts.port = int(port)
		}
	}

	if !portSet && opts.path == "" && opts.host == "" {
		return waitForOptions{}, fmt.Errorf("wait_for requires at least one of: port, path, or host")
	}

	if opts.timeout, err = parseWaitForSeconds(args, "timeout", defaultWaitForTimeout, allowTemplates); err != nil {
		return waitForOptions{}, err
	}
	if opts.delay, err = parseWaitForSeconds(args, "delay", defaultWaitForDelay, allowTemplates); err != nil {
		return waitForOptions{}, err
	}

	if opts.state, err = config.GetStringArg(args, "state", "started"); err != nil {
		return waitForOptions{}, err
	}
	if !allowTemplates || !strings.Contains(opts.state, "{{") {
		switch opts.state {
		case "started", "stopped", "present", "absent":
		default:
			return waitForOptions{}, fmt.Errorf("argument 'state' must be one of: started, stopped, present, absent")
		}
	}

	if opts.searchRE, err = parseWaitForRegex(args, "search_regex", allowTemplates); err != nil {
		return waitForOptions{}, err
	}
	if opts.excludeRE, err = parseWaitForRegex(args, "exclude_regex", allowTemplates); err != nil {
		return waitForOptions{}, err
	}

	return opts, nil
}

func parseWaitForSeconds(args map[string]any, key string, fallback int, allowTemplates bool) (int, error) {
	raw, exists := args[key]
	if !exists {
		return fallback, nil
	}
	if v, ok := raw.(string); ok && allowTemplates && strings.Contains(v, "{{") {
		return fallback, nil
	}
	seconds, ok := unsignedDecimal(raw)
	if !ok || seconds > uint64(maxWaitForSeconds) {
		return 0, fmt.Errorf("argument '%s' must be a non-negative integer within duration limits", key)
	}
	return int(seconds), nil
}

func parseWaitForRegex(args map[string]any, key string, allowTemplates bool) (*regexp.Regexp, error) {
	pattern, err := config.GetStringArg(args, key, "")
	if err != nil {
		return nil, err
	}
	if pattern == "" || (allowTemplates && strings.Contains(pattern, "{{")) {
		return nil, nil
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		// regexp.Compile 的错误文本会回显原始表达式，此处返回不含原值的错误。
		return nil, fmt.Errorf("argument '%s' is not a valid regular expression", key)
	}
	return re, nil
}

func (p *WaitForPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	opts, err := parseWaitForOptions(args, false)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, err
	}
	if opts.delay > 0 {
		if err = waitForDelay(ctx, time.Duration(opts.delay)*time.Second); err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, err
		}
	}
	if opts.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(opts.timeout)*time.Second)
		defer cancel()
	}
	host := opts.host
	if host == "" {
		host = "127.0.0.1"
	}
	wantAbsent := opts.state == "absent" || opts.state == "stopped"
	for {
		if ctx.Err() != nil {
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("wait_for condition not met: %w", ctx.Err())
		}
		satisfied := false
		if opts.path != "" {
			present, content, err := waitForFile(ctx, conn, opts.path, opts.searchRE != nil || opts.excludeRE != nil)
			if err != nil {
				return plugin.Result{Status: plugin.StatusFailed}, err
			}
			satisfied = (wantAbsent && !present) || (!wantAbsent && present)
			if satisfied && !wantAbsent {
				if opts.searchRE != nil {
					satisfied = opts.searchRE.MatchString(content)
				}
				if opts.excludeRE != nil && opts.excludeRE.MatchString(content) {
					satisfied = false
				}
			}
		} else {
			ports := []int{opts.port}
			if opts.port == 0 {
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
		if opts.timeout == 0 {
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
