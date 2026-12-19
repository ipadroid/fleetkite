package plugins

import (
	"context"
	"crypto/rand"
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

// lineInFileOptions 保存经校验的 lineinfile 参数。
type lineInFileOptions struct {
	path         string
	line         string
	regexp       string
	state        string
	insertafter  string
	insertbefore string
	owner        string
	group        string
	mode         string
	create       bool
	backup       bool
}

// parseLineInFileArgs 统一校验参数；静态校验时允许未解析模板，执行时拒绝。
func parseLineInFileArgs(args map[string]interface{}, allowTemplates bool) (lineInFileOptions, error) {
	var opts lineInFileOptions
	var err error

	if opts.path, err = config.GetStringArg(args, "path", ""); err != nil {
		return lineInFileOptions{}, err
	}
	if opts.path == "" {
		return lineInFileOptions{}, fmt.Errorf("path is required for lineinfile plugin")
	}
	if opts.line, err = config.GetStringArg(args, "line", ""); err != nil {
		return lineInFileOptions{}, err
	}
	if opts.regexp, err = config.GetStringArg(args, "regexp", ""); err != nil {
		return lineInFileOptions{}, err
	}
	if opts.state, err = config.GetStringArg(args, "state", "present"); err != nil {
		return lineInFileOptions{}, err
	}
	if opts.state == "present" {
		if opts.line == "" {
			return lineInFileOptions{}, fmt.Errorf("line is required when state is present")
		}
	} else if opts.state != "absent" && !(allowTemplates && strings.Contains(opts.state, "{{")) {
		return lineInFileOptions{}, fmt.Errorf("invalid state: must be present or absent")
	}
	if opts.insertafter, err = config.GetStringArg(args, "insertafter", ""); err != nil {
		return lineInFileOptions{}, err
	}
	if opts.insertbefore, err = config.GetStringArg(args, "insertbefore", ""); err != nil {
		return lineInFileOptions{}, err
	}
	if opts.owner, err = config.GetStringArg(args, "owner", ""); err != nil {
		return lineInFileOptions{}, err
	}
	if opts.group, err = config.GetStringArg(args, "group", ""); err != nil {
		return lineInFileOptions{}, err
	}
	if opts.mode, err = config.GetStringArg(args, "mode", ""); err != nil {
		return lineInFileOptions{}, err
	}
	if opts.create, err = parseBoolOption(args, "create", allowTemplates); err != nil {
		return lineInFileOptions{}, err
	}
	if opts.backup, err = parseBoolOption(args, "backup", allowTemplates); err != nil {
		return lineInFileOptions{}, err
	}
	return opts, nil
}

func (p *LineInFilePlugin) Validate(args map[string]interface{}) error {
	_, err := parseLineInFileArgs(args, true)
	return err
}

var _ plugin.WriteAwarePlugin = (*LineInFilePlugin)(nil)

func (p *LineInFilePlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	result, _, err := p.ExecuteWithWriteOutcome(ctx, conn, args)
	return result, err
}

func (p *LineInFilePlugin) ExecuteWithWriteOutcome(ctx context.Context, conn plugin.ServerConnection, args map[string]any) (plugin.Result, plugin.WriteOutcome, error) {
	var writes plugin.WriteOutcome
	failed := plugin.Result{Status: plugin.StatusFailed}
	opts, err := parseLineInFileArgs(args, false)
	if err != nil {
		return failed, writes, err
	}
	if err := ctx.Err(); err != nil {
		return failed, writes, err
	}
	path := opts.path
	line := opts.line
	regexpStr := opts.regexp
	state := opts.state
	insertafter := opts.insertafter
	insertbefore := opts.insertbefore
	owner := opts.owner
	group := opts.group
	mode := opts.mode
	create := opts.create
	backup := opts.backup

	if _, local := plugin.LocalFromContext(ctx); local {
		localPath, err := localTaskPath(ctx, path)
		if err != nil {
			return failed, writes, err
		}
		old, info, err := localFileContent(ctx, localPath)
		if err != nil {
			return failed, writes, err
		}
		if info == nil {
			if !create {
				return failed, writes, fmt.Errorf("local file does not exist and create is not enabled")
			}
			if state == "absent" {
				return plugin.Result{Status: plugin.StatusOk, Msg: "Line already absent"}, writes, nil
			}
		}
		content, _, _, err := processLineInFile(string(old), line, regexpStr, insertafter, insertbefore, state)
		if err != nil {
			return failed, writes, err
		}
		return localFileChangeWithOutcome(ctx, localPath, args, old, []byte(content), info, backup)
	}
	store, err := privilegedStore(ctx, conn, args)
	if err != nil {
		return failed, writes, err
	}
	if store != nil {
		attrs := fileAttrs(args)
		prior, err := store.Snapshot(ctx, path, attrs)
		if err != nil {
			return failed, writes, err
		}
		if !prior.Exists {
			if !create {
				return failed, writes, fmt.Errorf("file %s does not exist and create is not enabled", path)
			}
			if state == "absent" {
				return plugin.Result{Status: plugin.StatusOk, Msg: "Line already absent"}, writes, nil
			}
		}
		content, _, _, err := processLineInFile(string(prior.Contents), line, regexpStr, insertafter, insertbefore, state)
		if err != nil {
			return failed, writes, err
		}
		return updatePrivilegedFileWithOutcome(ctx, store, path, prior, attrs, []byte(content), backup)
	}

	// 1. 检查目标文件是否存在（仅接受明确退出码 0/1 且无多余输出）
	fileExists, err := probeRemotePath(ctx, conn, "-f", util.ShellEscape(path))
	if err != nil {
		return failed, writes, err
	}

	if !fileExists {
		if !create {
			return failed, writes, fmt.Errorf("file %s does not exist and create is not enabled", path)
		}
		if state == "absent" {
			return plugin.Result{
				Status: plugin.StatusOk,
				Msg:    fmt.Sprintf("File %s does not exist, line already absent", path),
			}, writes, nil
		}
	}

	// 2. 读取目标文件当前内容（仅读取 stdout，避免 stderr 混入正文）
	oldContent := ""
	if fileExists {
		if err := ctx.Err(); err != nil {
			return failed, writes, err
		}
		readSession, err := conn.NewSession()
		if err != nil {
			return failed, writes, fmt.Errorf("failed to create read session: %w", err)
		}
		raw, err := readSession.Output(fmt.Sprintf("cat %s", util.ShellEscape(path)))
		readSession.Close()
		if err != nil {
			return failed, writes, fmt.Errorf("failed to read file %s: %w", path, err)
		}
		oldContent = string(raw)
	}

	// 3. 处理行文本替换/追加/删除
	newContent, changed, msg, err := processLineInFile(oldContent, line, regexpStr, insertafter, insertbefore, state)
	if err != nil {
		return failed, writes, err
	}

	if !changed {
		return plugin.Result{
			Status: plugin.StatusOk,
			Msg:    msg,
		}, writes, nil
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
		return res, writes, nil
	}

	// 6. 备份与写回文件
	var cmds []string
	ePath := util.ShellEscape(path)

	if backup && fileExists {
		bakPath := fmt.Sprintf("%s.%s.bak", path, time.Now().Format("20060102-150405"))
		cmds = append(cmds, fmt.Sprintf("cp -p %s %s", ePath, util.ShellEscape(bakPath)))
	}

	// 确保父目录存在
	if slash := strings.LastIndex(path, "/"); slash > 0 {
		cmds = append(cmds, fmt.Sprintf("mkdir -p %s", util.ShellEscape(path[:slash])))
	}

	// Only the apply command below can modify the destination or its backup.
	tempRemotePath := "/tmp/fleetkite-lineinfile-" + rand.Text()
	eTemp := util.ShellEscape(tempRemotePath)
	startCmd := plugin.WrapWithBecome("set -C; cat > "+eTemp, plugin.GetBecomeConfigFromArgs(args))
	if err := runRemoteInput(ctx, conn, startCmd, newContent, nil); err != nil {
		if ctx.Err() == nil {
			_ = removeRemoteFile(conn, tempRemotePath)
		}
		return failed, writes, fmt.Errorf("temp write failed: %w", err)
	}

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

	if out, err := runRemoteCommand(ctx, conn, applyCmd, &writes); err != nil {
		if ctx.Err() == nil {
			_ = removeRemoteFile(conn, tempRemotePath)
		}
		return failed, writes, fmt.Errorf("failed to apply file changes: %w (output: %s)", err, strings.TrimSpace(out))
	}

	res := plugin.Result{
		Status: plugin.StatusChanged,
		Msg:    msg,
	}
	if diffOutput != "" {
		res.Data = map[string]interface{}{"diff": diffOutput}
	}
	return res, writes, nil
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
