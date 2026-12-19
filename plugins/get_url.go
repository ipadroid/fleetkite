package plugins

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

type GetUrlPlugin struct{}

func init() {
	plugin.Register(&GetUrlPlugin{})
}

func (p *GetUrlPlugin) Name() string {
	return "get_url"
}

func (p *GetUrlPlugin) Validate(args map[string]interface{}) error {
	rawURL, _ := config.GetStringArg(args, "url", "")
	url := rawURL
	if url == "" {
		return fmt.Errorf("url is required for get_url plugin")
	}

	dest, _ := config.GetStringArg(args, "dest", "")
	if dest == "" {
		return fmt.Errorf("dest is required for get_url plugin")
	}

	return nil
}

func (p *GetUrlPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	url, _ := config.GetStringArg(args, "url", "")
	dest, _ := config.GetStringArg(args, "dest", "")
	checksum, _ := config.GetStringArg(args, "checksum", "")
	owner, _ := config.GetStringArg(args, "owner", "")
	group, _ := config.GetStringArg(args, "group", "")
	mode, _ := config.GetStringArg(args, "mode", "")
	timeout := 30
	if t, exists := args["timeout"]; exists {
		if tInt, ok := t.(int); ok && tInt > 0 {
			timeout = tInt
		}
	}

	if err := validateDownloadURL(url); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, err
	}
	if checksum != "" {
		algo, hash := parseChecksum(checksum)
		sizes := map[string]int{"md5": 32, "sha1": 40, "sha256": 64, "sha512": 128}
		size, ok := sizes[algo]
		_, err := hex.DecodeString(hash)
		if !ok || len(hash) != size || err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("invalid checksum")
		}
	}
	force := getBoolFromArgs(args, "force", false)
	if _, local := plugin.LocalFromContext(ctx); local {
		return localGetURL(ctx, args, url, dest, checksum, timeout, force)
	}

	// 解析目标文件名
	targetFile := dest
	urlBase := path.Base(strings.Split(url, "?")[0])
	if urlBase == "" || urlBase == "/" || urlBase == "." {
		urlBase = "download.bin"
	}

	// 探测 dest 是否为受控机上已存在的目录
	checkDestSession, err := conn.NewSession()
	if err == nil {
		isDir := (checkDestSession.Run(fmt.Sprintf("[ -d %s ]", util.ShellEscape(dest))) == nil)
		checkDestSession.Close()
		if isDir || strings.HasSuffix(dest, "/") {
			targetFile = path.Join(dest, urlBase)
		}
	}

	eTarget := util.ShellEscape(targetFile)

	// 1. 幂等性探测：当 force=false 且目标文件已存在时，验证校验和
	if !force {
		fileCheckSession, err := conn.NewSession()
		if err == nil {
			exists := (fileCheckSession.Run(fmt.Sprintf("[ -f %s ]", eTarget)) == nil)
			fileCheckSession.Close()

			if exists {
				if checksum != "" {
					// 验证哈希
					algo, hashVal := parseChecksum(checksum)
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
								}, nil
							}
						}
					}
				} else {
					// 无指定 checksum，文件已存在直接返回 ok（Ansible 幂等标准行为）
					return plugin.Result{
						Status: plugin.StatusOk,
						Msg:    fmt.Sprintf("File %s already exists, skipping download", targetFile),
					}, nil
				}
			}
		}
	}

	// 2. 试运行模式检查 (Check Mode)
	if plugin.IsCheckMode(ctx) {
		return plugin.Result{
			Status: plugin.StatusChanged,
			Msg:    fmt.Sprintf("[check mode] would download %s to %s", url, targetFile),
		}, nil
	}

	// 3. 构建下载命令链
	parentDir := path.Dir(targetFile)
	tempFile := fmt.Sprintf("%s.tmp.%d", targetFile, time.Now().UnixNano())
	eTemp := util.ShellEscape(tempFile)

	var cmds []string
	if parentDir != "" && parentDir != "." {
		cmds = append(cmds, fmt.Sprintf("mkdir -p %s", util.ShellEscape(parentDir)))
	}

	// 支持 HTTP Headers
	var headerArgs []string
	var wgetHeaders []string
	if h, exists := args["headers"]; exists {
		if hMap, ok := h.(map[string]interface{}); ok {
			for k, v := range hMap {
				header := util.ShellEscape(fmt.Sprintf("%s: %v", k, v))
				headerArgs = append(headerArgs, "-H "+header)
				wgetHeaders = append(wgetHeaders, "--header="+header)
			}
		} else if hStr, ok := h.(string); ok && hStr != "" {
			headerArgs = append(headerArgs, fmt.Sprintf("-H %s", util.ShellEscape(hStr)))
			wgetHeaders = append(wgetHeaders, "--header="+util.ShellEscape(hStr))
		}
	}

	headersJoined := strings.Join(headerArgs, " ")
	if headersJoined != "" {
		headersJoined = " " + headersJoined
	}

	// 优先使用 curl，若无则降级 wget
	curlCmd := fmt.Sprintf("curl -fsSL -m %d%s -o %s %s", timeout, headersJoined, eTemp, util.ShellEscape(url))
	wgetCmd := fmt.Sprintf("wget -q -T %d %s -O %s %s", timeout, strings.Join(wgetHeaders, " "), eTemp, util.ShellEscape(url))
	downloadCmd := fmt.Sprintf("if command -v curl >/dev/null 2>&1; then %s; else %s; fi", curlCmd, wgetCmd)

	cmds = append(cmds, downloadCmd)

	// 若提供了 checksum，在临时文件下载后立即校验，校验失败则不替换
	if checksum != "" {
		algo, hashVal := parseChecksum(checksum)
		if algo != "" && hashVal != "" {
			checkCmd := fmt.Sprintf(`test "$(%ssum %s | cut -d ' ' -f1)" = %s`, algo, eTemp, util.ShellEscape(strings.ToLower(hashVal)))
			cmds = append(cmds, checkCmd)
		}
	}

	// 原子替换
	cmds = append(cmds, fmt.Sprintf("mv -f %s %s", eTemp, eTarget))

	// 属性设置
	if owner != "" || group != "" {
		ownership := owner
		if group != "" {
			ownership = fmt.Sprintf("%s:%s", owner, group)
		}
		cmds = append(cmds, fmt.Sprintf("chown %s %s", util.ShellEscape(ownership), eTarget))
	}
	if mode != "" {
		cmds = append(cmds, fmt.Sprintf("chmod %s %s", util.ShellEscape(mode), eTarget))
	}

	fullCmd := strings.Join(cmds, " && ")
	fullCmd = plugin.WrapWithBecome(fullCmd, plugin.GetBecomeConfigFromArgs(args))

	execSession, err := conn.NewSession()
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to create exec session: %w", err)
	}
	defer execSession.Close()

	out, err := execSession.CombinedOutput(fullCmd)
	if err != nil {
		// 清理临时文件
		_ = removeRemoteFile(conn, tempFile)
		return plugin.Result{
			Status: plugin.StatusFailed,
			Msg:    strings.TrimSpace(string(out)),
		}, fmt.Errorf("download or checksum failed: %w (output: %s)", err, strings.TrimSpace(string(out)))
	}

	return plugin.Result{
		Status: plugin.StatusChanged,
		Msg:    fmt.Sprintf("Successfully downloaded %s to %s", url, targetFile),
		Data: map[string]interface{}{
			"url":  url,
			"dest": targetFile,
		},
	}, nil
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
