package plugins

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

type LineInFilePlugin struct{}

func init() {
	plugin.Register(&LineInFilePlugin{})
}

func (p *LineInFilePlugin) Name() string {
	return "lineinfile"
}

func (p *LineInFilePlugin) Validate(args map[string]interface{}) error {
	path, _ := config.GetStringArg(args, "path", "")
	if path == "" {
		return fmt.Errorf("path is required for lineinfile plugin")
	}

	state, _ := config.GetStringArg(args, "state", "present")
	if state == "present" {
		line, _ := config.GetStringArg(args, "line", "")
		if line == "" {
			return fmt.Errorf("line is required when state is present")
		}
	} else if state != "absent" {
		return fmt.Errorf("invalid state '%s': must be present or absent", state)
	}

	return nil
}

func (p *LineInFilePlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	path, _ := config.GetStringArg(args, "path", "")
	line, _ := config.GetStringArg(args, "line", "")
	regexpStr, _ := config.GetStringArg(args, "regexp", "")
	state, _ := config.GetStringArg(args, "state", "present")
	insertafter, _ := config.GetStringArg(args, "insertafter", "")
	insertbefore, _ := config.GetStringArg(args, "insertbefore", "")
	owner, _ := config.GetStringArg(args, "owner", "")
	group, _ := config.GetStringArg(args, "group", "")
	mode, _ := config.GetStringArg(args, "mode", "")

	create := getBoolFromArgs(args, "create", false)
	backup := getBoolFromArgs(args, "backup", false)

	if _, local := plugin.LocalFromContext(ctx); local {
		localPath, err := localTaskPath(ctx, path)
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, err
		}
		old, info, err := localFileContent(ctx, localPath)
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, err
		}
		if info == nil {
			if !create {
				return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("local file does not exist and create is not enabled")
			}
			if state == "absent" {
				return plugin.Result{Status: plugin.StatusOk, Msg: "Line already absent"}, nil
			}
		}
		content, _, _, err := processLineInFile(string(old), line, regexpStr, insertafter, insertbefore, state)
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, err
		}
		return localFileChange(ctx, localPath, args, old, []byte(content), info, backup)
	}
	store, err := privilegedStore(ctx, conn, args)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, err
	}
	if store != nil {
		attrs := fileAttrs(args)
		prior, err := store.Snapshot(ctx, path, attrs)
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, err
		}
		if !prior.Exists {
			if !create {
				return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("file %s does not exist and create is not enabled", path)
			}
			if state == "absent" {
				return plugin.Result{Status: plugin.StatusOk, Msg: "Line already absent"}, nil
			}
		}
		content, _, _, err := processLineInFile(string(prior.Contents), line, regexpStr, insertafter, insertbefore, state)
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, err
		}
		return updatePrivilegedFile(ctx, store, path, prior, attrs, []byte(content), backup)
	}

	// 1. 检查目标文件是否存在
	checkSession, err := conn.NewSession()
	fileExists := false
	if err == nil {
		fileExists = (checkSession.Run(fmt.Sprintf("[ -f %s ]", util.ShellEscape(path))) == nil)
		checkSession.Close()
	}

	if !fileExists {
		if !create {
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("file %s does not exist and create is not enabled", path)
		}
		if state == "absent" {
			return plugin.Result{
				Status: plugin.StatusOk,
				Msg:    fmt.Sprintf("File %s does not exist, line already absent", path),
			}, nil
		}
	}

	// 2. 读取目标文件当前内容
	oldContent := ""
	if fileExists {
		readSession, err := conn.NewSession()
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to create read session: %w", err)
		}
		out, err := readSession.CombinedOutput(fmt.Sprintf("cat %s", util.ShellEscape(path)))
		readSession.Close()
		if err != nil {
			return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to read file %s: %w", path, err)
		}
		oldContent = string(out)
	}

	// 3. 处理行文本替换/追加/删除
	newContent, changed, msg, err := processLineInFile(oldContent, line, regexpStr, insertafter, insertbefore, state)
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, err
	}

	if !changed {
		return plugin.Result{
			Status: plugin.StatusOk,
			Msg:    msg,
		}, nil
	}

	// 4. 生成统一差异（若启用 diff 模式）
	var diffOutput string
	if plugin.IsDiffMode(ctx) {
		diffOutput = util.GenerateUnifiedDiff(path, oldContent, newContent)
	}

	// 5. 试运行模式检查
	if plugin.IsCheckMode(ctx) {
		res := plugin.Result{
			Status: plugin.StatusChanged,
			Msg:    fmt.Sprintf("[check mode] %s", msg),
		}
		if diffOutput != "" {
			res.Data = map[string]interface{}{"diff": diffOutput}
		}
		return res, nil
	}

	// 6. 备份与写回文件
	var cmds []string
	ePath := util.ShellEscape(path)

	if backup && fileExists {
		bakPath := fmt.Sprintf("%s.%s.bak", path, time.Now().Format("20060102-150405"))
		cmds = append(cmds, fmt.Sprintf("cp -p %s %s", ePath, util.ShellEscape(bakPath)))
	}

	// 确保父目录存在
	parentDir := util.ShellEscape(strings.TrimSuffix(path, "/"+path[strings.LastIndex(path, "/")+1:]))
	if parentDir != "" && parentDir != "''" {
		cmds = append(cmds, fmt.Sprintf("mkdir -p %s", util.ShellEscape(parentDir)))
	}

	// 使用安全临时脚本/文件原子覆盖
	tempRemotePath := fmt.Sprintf("/tmp/fleetkite-lineinfile-%d", time.Now().UnixNano())
	eTemp := util.ShellEscape(tempRemotePath)

	writeSession, err := conn.NewSession()
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to create write session: %w", err)
	}
	defer writeSession.Close()

	stdin, err := writeSession.StdinPipe()
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to get stdin pipe: %w", err)
	}

	startCmd := fmt.Sprintf("cat > %s", eTemp)
	startCmd = plugin.WrapWithBecome(startCmd, plugin.GetBecomeConfigFromArgs(args))

	if err := writeSession.Start(startCmd); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to start temp write: %w", err)
	}

	if _, err := stdin.Write([]byte(newContent)); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to stream content: %w", err)
	}
	stdin.Close()

	if err := writeSession.Wait(); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("temp write failed: %w", err)
	}

	// 原子替换与权限配置
	cmds = append(cmds, fmt.Sprintf("mv -f %s %s", eTemp, ePath))
	if owner != "" || group != "" {
		ownership := owner
		if group != "" {
			ownership = fmt.Sprintf("%s:%s", owner, group)
		}
		cmds = append(cmds, fmt.Sprintf("chown %s %s", util.ShellEscape(ownership), ePath))
	}
	if mode != "" {
		cmds = append(cmds, fmt.Sprintf("chmod %s %s", util.ShellEscape(mode), ePath))
	}

	applyCmd := strings.Join(cmds, " && ")
	applyCmd = plugin.WrapWithBecome(applyCmd, plugin.GetBecomeConfigFromArgs(args))

	applySession, err := conn.NewSession()
	if err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to create apply session: %w", err)
	}
	defer applySession.Close()

	if out, err := applySession.CombinedOutput(applyCmd); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("failed to apply file changes: %w (output: %s)", err, strings.TrimSpace(string(out)))
	}

	res := plugin.Result{
		Status: plugin.StatusChanged,
		Msg:    msg,
	}
	if diffOutput != "" {
		res.Data = map[string]interface{}{"diff": diffOutput}
	}
	return res, nil
}

func processLineInFile(content, line, regexpStr, insertafter, insertbefore, state string) (string, bool, string, error) {
	var re *regexp.Regexp
	var err error
	if regexpStr != "" {
		re, err = regexp.Compile(regexpStr)
		if err != nil {
			return "", false, "", fmt.Errorf("invalid regexp '%s': %w", regexpStr, err)
		}
	}

	lines := strings.Split(content, "\n")
	// 剔除末尾由 \n 产生的多余单空串以统一处理
	hasTrailingNewline := strings.HasSuffix(content, "\n") || len(content) == 0
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}

	if state == "absent" {
		var newLines []string
		removedCount := 0
		for _, l := range lines {
			match := false
			if re != nil {
				match = re.MatchString(l)
			} else {
				match = (l == line)
			}

			if match {
				removedCount++
			} else {
				newLines = append(newLines, l)
			}
		}

		if removedCount == 0 {
			return content, false, "Line already absent", nil
		}

		result := strings.Join(newLines, "\n")
		if len(newLines) > 0 && hasTrailingNewline {
			result += "\n"
		}
		return result, true, fmt.Sprintf("Removed %d matching line(s)", removedCount), nil
	}

	// state == "present"
	// 1. 幂等预检：某一行是否已经完全等于 line（且若有 regexp 也能匹配）
	for _, l := range lines {
		if l == line {
			if re == nil || re.MatchString(l) {
				return content, false, "Line is already present and up to date", nil
			}
		}
	}

	// 2. 正则匹配替换：Ansible 规则：替换最后一个匹配 regexp 的行
	if re != nil {
		lastMatchIdx := -1
		for i, l := range lines {
			if re.MatchString(l) {
				lastMatchIdx = i
			}
		}

		if lastMatchIdx != -1 {
			lines[lastMatchIdx] = line
			result := strings.Join(lines, "\n") + "\n"
			return result, true, fmt.Sprintf("Replaced line matching '%s'", regexpStr), nil
		}
	}

	// 3. 插入到指定位置
	if insertbefore != "" {
		if insertbefore == "BOF" {
			lines = append([]string{line}, lines...)
			return strings.Join(lines, "\n") + "\n", true, "Inserted line at BOF", nil
		}
		reBefore, err := regexp.Compile(insertbefore)
		if err == nil {
			for i, l := range lines {
				if reBefore.MatchString(l) {
					newLines := append(lines[:i], append([]string{line}, lines[i:]...)...)
					return strings.Join(newLines, "\n") + "\n", true, fmt.Sprintf("Inserted line before '%s'", insertbefore), nil
				}
			}
		}
	}

	if insertafter != "" && insertafter != "EOF" {
		reAfter, err := regexp.Compile(insertafter)
		if err == nil {
			lastAfterIdx := -1
			for i, l := range lines {
				if reAfter.MatchString(l) {
					lastAfterIdx = i
				}
			}
			if lastAfterIdx != -1 {
				newLines := append(lines[:lastAfterIdx+1], append([]string{line}, lines[lastAfterIdx+1:]...)...)
				return strings.Join(newLines, "\n") + "\n", true, fmt.Sprintf("Inserted line after '%s'", insertafter), nil
			}
		}
	}

	// 4. 默认追加到末尾
	lines = append(lines, line)
	result := strings.Join(lines, "\n") + "\n"
	return result, true, "Appended line to end of file", nil
}

func getBoolFromArgs(args map[string]interface{}, key string, def bool) bool {
	if v, exists := args[key]; exists {
		switch val := v.(type) {
		case bool:
			return val
		case string:
			lower := strings.ToLower(val)
			return (lower == "yes" || lower == "true" || lower == "1")
		}
	}
	return def
}

func (p *LineInFilePlugin) SupportsCheckMode() bool { return true }
func (p *LineInFilePlugin) SupportsLocalMode() bool { return true }
