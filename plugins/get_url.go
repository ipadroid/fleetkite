package plugins

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
	"golang.org/x/crypto/ssh"
)

const (
	// 保留退出码用于区分远端阶段，避免与 curl/wget/系统退出码冲突
	getURLPreWriteExitCode = 113 // 写前阶段（mkdir/下载/校验）确定失败，未修改目标文件
	getURLPostMoveExitCode = 114 // mv 已成功替换目标文件，后续 chown/chmod 失败
	getURLMoveFailExitCode = 115 // mv 本身失败，状态无法确认

	defaultGetURLTimeout    = 30
	maxGetURLTimeoutSeconds = int64(math.MaxInt64 / time.Second)
)

var _ plugin.WriteAwarePlugin = (*GetUrlPlugin)(nil)

type GetUrlPlugin struct{}

type getURLOptions struct {
	url      string
	dest     string
	checksum string
	owner    string
	group    string
	mode     string
	timeout  int
	force    bool
	headers  []string
}

func init() {
	plugin.Register(&GetUrlPlugin{})
}

func (p *GetUrlPlugin) Name() string {
	return "get_url"
}

// parseGetURLOptions 校验并解析 get_url 参数；仅在 Validate 阶段允许未渲染的模板值。
// 所有错误信息仅包含字段名，不泄露原始参数值。
func parseGetURLOptions(args map[string]interface{}, allowTemplates bool) (getURLOptions, error) {
	opts := getURLOptions{timeout: defaultGetURLTimeout}
	var err error

	if opts.url, err = config.GetStringArg(args, "url", ""); err != nil {
		return getURLOptions{}, err
	}
	if opts.url == "" {
		return getURLOptions{}, fmt.Errorf("url is required for get_url plugin")
	}
	if !allowTemplates || !strings.Contains(opts.url, "{{") {
		if err := validateDownloadURL(opts.url); err != nil {
			return getURLOptions{}, err
		}
	}

	if opts.dest, err = config.GetStringArg(args, "dest", ""); err != nil {
		return getURLOptions{}, err
	}
	if opts.dest == "" {
		return getURLOptions{}, fmt.Errorf("dest is required for get_url plugin")
	}

	if opts.checksum, err = config.GetStringArg(args, "checksum", ""); err != nil {
		return getURLOptions{}, err
	}
	if opts.checksum != "" && (!allowTemplates || !strings.Contains(opts.checksum, "{{")) {
		if err := validateChecksum(opts.checksum); err != nil {
			return getURLOptions{}, err
		}
	}

	if opts.owner, err = config.GetStringArg(args, "owner", ""); err != nil {
		return getURLOptions{}, err
	}
	if opts.group, err = config.GetStringArg(args, "group", ""); err != nil {
		return getURLOptions{}, err
	}
	if opts.mode, err = config.GetStringArg(args, "mode", ""); err != nil {
		return getURLOptions{}, err
	}

	if opts.force, err = parseBoolOption(args, "force", allowTemplates); err != nil {
		return getURLOptions{}, err
	}

	if opts.timeout, err = parseGetURLTimeout(args, allowTemplates); err != nil {
		return getURLOptions{}, err
	}

	if opts.headers, err = parseGetURLHeaders(args); err != nil {
		return getURLOptions{}, err
	}

	return opts, nil
}

func parseGetURLTimeout(args map[string]interface{}, allowTemplates bool) (int, error) {
	raw, exists := args["timeout"]
	if !exists {
		return defaultGetURLTimeout, nil
	}
	switch v := raw.(type) {
	case int:
		if v <= 0 || int64(v) > maxGetURLTimeoutSeconds {
			return 0, fmt.Errorf("argument 'timeout' must be a positive integer within duration limits")
		}
		return v, nil
	case int64:
		if v <= 0 || v > maxGetURLTimeoutSeconds {
			return 0, fmt.Errorf("argument 'timeout' must be a positive integer within duration limits")
		}
		return int(v), nil
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v || v < 1 || v > float64(maxGetURLTimeoutSeconds) {
			return 0, fmt.Errorf("argument 'timeout' must be a positive integer within duration limits")
		}
		return int(v), nil
	case string:
		if allowTemplates && strings.Contains(v, "{{") {
			return defaultGetURLTimeout, nil
		}
		if v == "" {
			return 0, fmt.Errorf("argument 'timeout' must be a positive integer within duration limits")
		}
		for i := 0; i < len(v); i++ {
			if v[i] < '0' || v[i] > '9' {
				return 0, fmt.Errorf("argument 'timeout' must be a positive integer within duration limits")
			}
		}
		parsed, err := strconv.ParseInt(v, 10, 64)
		if err != nil || parsed <= 0 || parsed > maxGetURLTimeoutSeconds {
			return 0, fmt.Errorf("argument 'timeout' must be a positive integer within duration limits")
		}
		return int(parsed), nil
	default:
		return 0, fmt.Errorf("argument 'timeout' must be a positive integer within duration limits")
	}
}

func parseGetURLHeaders(args map[string]interface{}) ([]string, error) {
	raw, exists := args["headers"]
	if !exists {
		return nil, nil
	}
	switch v := raw.(type) {
	case map[string]interface{}:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		headers := make([]string, 0, len(keys))
		for _, k := range keys {
			if strings.ContainsAny(k, "\r\n") {
				return nil, fmt.Errorf("argument 'headers' must not contain newlines")
			}
			val, ok := v[k].(string)
			if !ok {
				return nil, fmt.Errorf("argument 'headers' values must be strings")
			}
			if strings.ContainsAny(val, "\r\n") {
				return nil, fmt.Errorf("argument 'headers' must not contain newlines")
			}
			headers = append(headers, fmt.Sprintf("%s: %s", k, val))
		}
		return headers, nil
	case string:
		if strings.ContainsAny(v, "\r\n") {
			return nil, fmt.Errorf("argument 'headers' must not contain newlines")
		}
		if v == "" {
			return nil, nil
		}
		return []string{v}, nil
	default:
		return nil, fmt.Errorf("argument 'headers' must be a map or string")
	}
}

func validateChecksum(checksum string) error {
	algo, hash := parseChecksum(checksum)
	sizes := map[string]int{"md5": 32, "sha1": 40, "sha256": 64, "sha512": 128}
	size, ok := sizes[algo]
	_, err := hex.DecodeString(hash)
	if !ok || len(hash) != size || err != nil {
		return fmt.Errorf("invalid checksum")
	}
	return nil
}

func (p *GetUrlPlugin) Validate(args map[string]interface{}) error {
	_, err := parseGetURLOptions(args, true)
	return err
}

func (p *GetUrlPlugin) ValidateRendered(args map[string]any) error {
	_, err := parseGetURLOptions(args, false)
	return err
}

func (p *GetUrlPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	res, _, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
	return res, err
}

func (p *GetUrlPlugin) ExecuteWithWriteOutcome(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, plugin.WriteOutcome, error) {
	var writes plugin.WriteOutcome
	opts, err := parseGetURLOptions(args, false)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, err
	}
	if _, local := plugin.LocalFromContext(ctx); local {
		return localGetURL(ctx, args, opts.url, opts.dest, opts.checksum, opts.timeout, opts.force)
	}

	// 解析目标文件名
	targetFile := opts.dest
	urlBase := path.Base(strings.Split(opts.url, "?")[0])
	if urlBase == "" || urlBase == "/" || urlBase == "." {
		urlBase = "download.bin"
	}

	// 探测 dest 是否为受控机上已存在的目录
	checkDestSession, err := conn.NewSession()
	if err == nil {
		isDir := (checkDestSession.Run(fmt.Sprintf("[ -d %s ]", util.ShellEscape(opts.dest))) == nil)
		checkDestSession.Close()
		if isDir || strings.HasSuffix(opts.dest, "/") {
			targetFile = path.Join(opts.dest, urlBase)
		}
	}

	eTarget := util.ShellEscape(targetFile)

	// 1. 幂等性探测：当 force=false 且目标文件已存在时，验证校验和
	if !opts.force {
		fileCheckSession, err := conn.NewSession()
		if err == nil {
			exists := (fileCheckSession.Run(fmt.Sprintf("[ -f %s ]", eTarget)) == nil)
			fileCheckSession.Close()

			if exists {
				if opts.checksum != "" {
					// 验证哈希
					algo, hashVal := parseChecksum(opts.checksum)
					if algo != "" && hashVal != "" {
						hashSession, err := conn.NewSession()
						if err == nil {
							hashCmd := fmt.Sprintf("%ssum %s", algo, eTarget)
							out, errRun := hashSession.CombinedOutput(hashCmd)
							hashSession.Close()
							if errRun == nil && strings.Contains(strings.ToLower(string(out)), strings.ToLower(hashVal)) {
								return plugin.Result{
									Status: plugin.StatusOk,
									Msg:    fmt.Sprintf("File %s already exists with matching %s checksum", targetFile, algo),
								}, writes, nil
							}
						}
					}
				} else {
					// 无指定 checksum，文件已存在直接返回 ok（Ansible 幂等标准行为）
					return plugin.Result{
						Status: plugin.StatusOk,
						Msg:    fmt.Sprintf("File %s already exists, skipping download", targetFile),
					}, writes, nil
				}
			}
		}
	}

	// 2. 试运行模式检查 (Check Mode)
	if plugin.IsCheckMode(ctx) {
		return plugin.Result{
			Status: plugin.StatusChanged,
			Msg:    fmt.Sprintf("[check mode] would download %s to %s", opts.url, targetFile),
		}, writes, nil
	}

	// 3. 构建下载命令链
	parentDir := path.Dir(targetFile)
	tempFile := fmt.Sprintf("%s.tmp.%d", targetFile, time.Now().UnixNano())
	eTemp := util.ShellEscape(tempFile)

	var preCmds []string
	if parentDir != "" && parentDir != "." {
		preCmds = append(preCmds, fmt.Sprintf("mkdir -p %s", util.ShellEscape(parentDir)))
	}

	// 支持 HTTP Headers
	var headerArgs []string
	var wgetHeaders []string
	for _, h := range opts.headers {
		header := util.ShellEscape(h)
		headerArgs = append(headerArgs, "-H "+header)
		wgetHeaders = append(wgetHeaders, "--header="+header)
	}

	headersJoined := strings.Join(headerArgs, " ")
	if headersJoined != "" {
		headersJoined = " " + headersJoined
	}

	// 优先使用 curl，若无则降级 wget
	curlCmd := fmt.Sprintf("curl -fsSL -m %d%s -o %s %s", opts.timeout, headersJoined, eTemp, util.ShellEscape(opts.url))
	wgetCmd := fmt.Sprintf("wget -q -T %d %s -O %s %s", opts.timeout, strings.Join(wgetHeaders, " "), eTemp, util.ShellEscape(opts.url))
	downloadCmd := fmt.Sprintf("if command -v curl >/dev/null 2>&1; then %s; else %s; fi", curlCmd, wgetCmd)

	preCmds = append(preCmds, downloadCmd)

	// 若提供了 checksum，在临时文件下载后立即校验，校验失败则不替换
	if opts.checksum != "" {
		algo, hashVal := parseChecksum(opts.checksum)
		if algo != "" && hashVal != "" {
			checkCmd := fmt.Sprintf(`test "$(%ssum %s | cut -d ' ' -f1)" = %s`, algo, eTemp, util.ShellEscape(strings.ToLower(hashVal)))
			preCmds = append(preCmds, checkCmd)
		}
	}

	// 显式包裹预备、替换和属性设置阶段，避免外部命令返回相同退出码导致误判
	moveCmd := fmt.Sprintf("mv -f %s %s", eTemp, eTarget)
	cmdParts := []string{
		fmt.Sprintf("{ %s; } || exit %d", strings.Join(preCmds, " && "), getURLPreWriteExitCode),
		fmt.Sprintf("%s || exit %d", moveCmd, getURLMoveFailExitCode),
	}

	// 属性设置
	var postMoveCmds []string
	if opts.owner != "" || opts.group != "" {
		ownership := opts.owner
		if opts.group != "" {
			ownership = fmt.Sprintf("%s:%s", opts.owner, opts.group)
		}
		postMoveCmds = append(postMoveCmds, fmt.Sprintf("chown %s %s", util.ShellEscape(ownership), eTarget))
	}
	if opts.mode != "" {
		postMoveCmds = append(postMoveCmds, fmt.Sprintf("chmod %s %s", util.ShellEscape(opts.mode), eTarget))
	}
	if len(postMoveCmds) > 0 {
		cmdParts = append(cmdParts, fmt.Sprintf("{ %s; } || exit %d", strings.Join(postMoveCmds, " && "), getURLPostMoveExitCode))
	}

	fullCmd := strings.Join(cmdParts, "; ")
	fullCmd = plugin.WrapWithBecome(fullCmd, plugin.GetBecomeConfigFromArgs(args))

	execSession, err := conn.NewSession()
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, writes, fmt.Errorf("failed to create exec session: %w", err)
	}
	defer execSession.Close()

	out, err := execSession.CombinedOutput(fullCmd)
	if err != nil {
		writes = classifyGetURLWriteOutcome(err)
		// 清理临时文件
		_ = removeRemoteFile(conn, tempFile)
		return plugin.Result{
			Status: plugin.StatusFailed,
			Msg:    strings.TrimSpace(string(out)),
		}, writes, fmt.Errorf("download or checksum failed: %w (output: %s)", err, strings.TrimSpace(string(out)))
	}

	return plugin.Result{
		Status: plugin.StatusChanged,
		Msg:    fmt.Sprintf("Successfully downloaded %s to %s", opts.url, targetFile),
		Data: map[string]interface{}{
			"url":  opts.url,
			"dest": targetFile,
		},
	}, plugin.WriteOutcome{Applied: true}, nil
}

// classifyGetURLWriteOutcome 根据保留退出码判定远端执行失败时的写入状态。
// 无法从退出码确认的失败一律视为 Unconfirmed，防止误重放。
func classifyGetURLWriteOutcome(err error) plugin.WriteOutcome {
	var exitErr *ssh.ExitError
	if errors.As(err, &exitErr) && exitErr.Signal() == "" {
		switch exitErr.ExitStatus() {
		case getURLPreWriteExitCode:
			return plugin.WriteOutcome{}
		case getURLPostMoveExitCode:
			return plugin.WriteOutcome{Applied: true}
		}
	}
	return plugin.WriteOutcome{Unconfirmed: true}
}

// parseChecksum 解析 "sha256:xxxx" 或 "md5:xxxx"，若无前缀默认 sha256
func parseChecksum(s string) (algo string, hashVal string) {
	s = strings.TrimSpace(s)
	if strings.Contains(s, ":") {
		parts := strings.SplitN(s, ":", 2)
		return strings.ToLower(parts[0]), strings.TrimSpace(parts[1])
	}
	// 默认 64 位为 sha256，32 位为 md5
	if len(s) == 32 {
		return "md5", s
	}
	return "sha256", s
}

func (p *GetUrlPlugin) SupportsCheckMode() bool { return true }
func (p *GetUrlPlugin) SupportsLocalMode() bool { return true }

func validateDownloadURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("get_url requires an HTTP(S) URL")
	}
	return nil
}
