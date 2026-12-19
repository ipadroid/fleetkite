package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/executor"
	"github.com/ipadroid/fleetkite/internal/workflow"
	"github.com/ipadroid/fleetkite/logger"
)

type executionFlags struct {
	path, base                 string
	format, limit              string
	log, level, tags, skipTags string
	variables                  []variableInput
	jsonSummary, history, html string
	timeout, taskTimeout       time.Duration
	concurrency                int
	inline, strict             bool
	check, diff                bool
}

func (c cli) executionOptions(name string) (*flag.FlagSet, *executionFlags) {
	f := &executionFlags{}
	fs := c.flags(name)
	fs.StringVar(&f.path, "config", "config.yml", "Playbook YAML/JSON file. Use - for stdin.")
	fs.StringVar(&f.base, "base-dir", "", "Base directory for local dependencies. Defaults to the config directory, or cwd for stdin.")
	fs.StringVar(&f.format, "format", "text", "Output format: text or json.")
	fs.StringVar(&f.limit, "limit", "", "Restrict hosts using a FleetKite host/group selector.")
	fs.BoolVar(&f.strict, "strict", false, "Treat unknown documented plugin arguments as errors during inspection or validation.")
	fs.StringVar(&f.tags, "tags", "", "Comma-separated task tags to select.")
	fs.StringVar(&f.skipTags, "skip-tags", "", "Comma-separated task tags to exclude.")
	for _, option := range []string{"extra-vars", "e"} {
		fs.Func(option, "Set variables using key=value, a JSON object or @file (repeatable).", func(value string) error {
			f.addVariableInput(value, false)
			return nil
		})
	}
	fs.Func("var-file", "Load variables from a YAML or JSON mapping file (repeatable).", func(value string) error {
		f.addVariableInput(value, true)
		return nil
	})
	if name == "run" {
		fs.StringVar(&f.log, "log", "", "Log file, or stdout for console only (stderr in the run command and JSON mode).")
		fs.StringVar(&f.level, "level", "", "Log level: debug, info, warn, error.")
		fs.DurationVar(&f.timeout, "timeout", 30*time.Second, "SSH connection and task timeout.")
		fs.DurationVar(&f.taskTimeout, "task-timeout", 0, "Default task action timeout. Zero uses --timeout.")
		fs.IntVar(&f.concurrency, "concurrency", 0, "Maximum concurrent hosts. Zero uses the playbook value.")
		fs.StringVar(&f.jsonSummary, "json-summary", "", "Write a JSON summary to a file, or - for stdout.")
		fs.StringVar(&f.history, "history", "", "Append a JSONL execution history entry.")
		fs.StringVar(&f.html, "report-html", "", "Write a standalone HTML report.")
		fs.BoolVar(&f.check, "check", false, "Preview changes where supported. May connect via SSH and skips unsupported tasks.")
		fs.BoolVar(&f.diff, "diff", false, "Show supported file diffs.")
	} else {
		fs.BoolVar(&f.inline, "inline", false, "Validate visible tasks only; resolve no local dependencies or inventory.")
	}
	return fs, f
}

func readLimited(input io.Reader, n int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(input, n+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > n {
		return nil, fmt.Errorf("input exceeds %d bytes", n)
	}
	return body, nil
}

func (c cli) readInput(path string, n int64) ([]byte, error) {
	if path == "-" {
		return readLimited(c.in, n)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return readLimited(file, n)
}

func (c cli) execution(ctx context.Context, name string, args []string) int {
	fs, f := c.executionOptions(name)
	if goOn, code := c.parse(fs, args); !goOn {
		return code
	}
	if fs.NArg() == 1 {
		configFlag := false
		fs.Visit(func(flag *flag.Flag) { configFlag = configFlag || flag.Name == "config" })
		if configFlag {
			return c.errorf(exitUsage, "use either --config or a positional playbook")
		}
		f.path = fs.Arg(0)
	} else if fs.NArg() != 0 {
		return c.errorf(exitUsage, "unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if f.jsonSummary == "-" {
		f.format, f.jsonSummary = "json", ""
	}
	if !validFormat(f.format) || f.timeout < 0 || f.taskTimeout < 0 || f.concurrency < 0 {
		return c.errorf(exitUsage, "invalid format, timeout or concurrency")
	}
	if name == "run" && f.timeout == 0 {
		return c.errorf(exitUsage, "timeout must be positive")
	}
	inputErr := func(err error) int {
		if f.format == "json" {
			if code := c.emitJSON(map[string]any{"schema_version": 1, "status": "invalid_input", "error": err.Error()}); code != 0 {
				return code
			}
		}
		return c.errorf(exitUsage, "%v", err)
	}
	document, err := c.readInput(f.path, 16<<20)
	if err != nil {
		return inputErr(fmt.Errorf("read config: %w", err))
	}

	filter := config.TaskTags{Include: config.ParseTags(f.tags), Skip: config.ParseTags(f.skipTags)}
	if f.inline {
		if f.limit != "" {
			return inputErr(fmt.Errorf("--limit requires resolved inventory"))
		}
		if len(f.variables) != 0 {
			return inputErr(fmt.Errorf("variable overrides require resolved configuration"))
		}
		inspection, err := workflow.ValidateInlineWithTags(string(document), filter)
		if err != nil {
			return inputErr(err)
		}
		return c.writeInspection(inspection, f.format)
	}
	if err := workflow.CheckStructure(string(document)); err != nil {
		return inputErr(err)
	}
	base := f.base
	if base == "" && f.path != "-" {
		base = filepath.Dir(f.path)
	}
	cfg, err := config.LoadConfigWithBase(string(document), base)
	if err != nil {
		return inputErr(fmt.Errorf("load config: %w", err))
	}

	cfg.ExtraVars, err = c.readExtraVars(f.variables)
	if err != nil {
		return inputErr(err)
	}
	if err := cfg.Validate(); err != nil {
		return inputErr(err)
	}
	if f.limit != "" {
		cfg.ExecutionLimit = f.limit
	}
	if name != "run" || f.strict {
		resolved, err := workflow.InspectWithTags(cfg, true, f.strict, filter)
		if err != nil {
			return inputErr(err)
		}
		if name != "run" {
			return c.writeInspection(resolved, f.format)
		}
	}
	if f.concurrency > 0 {
		cfg.Concurrency = f.concurrency
	}
	if err := distinctArtifacts(f, cfg); err != nil {
		return inputErr(err)
	}
	return c.runPlaybook(ctx, cfg, f)
}

func (c cli) writeInspection(result workflow.Inspection, format string) int {
	if format == "json" {
		return c.emitJSON(result)
	}
	fmt.Fprintf(c.out, "Syntax OK (%s)\n", result.Scope)
	for _, play := range result.Plays {
		fmt.Fprintf(c.out, "PLAY %s (%s)\n", play.Name, play.Hosts)
		for _, target := range play.Targets {
			fmt.Fprintf(c.out, "  HOST %s:%d (user: %s)\n", target.IP, target.Port, target.User)
		}
		for _, step := range play.Steps {
			fmt.Fprintf(c.out, "  %s: %s (%s, check: %s)\n", step.Section, step.Name, step.Type, step.CheckMode)
		}
	}
	for _, warning := range result.Warnings {
		fmt.Fprintf(c.out, "Warning: %s\n", warning)
	}
	return 0
}

func distinctArtifacts(f *executionFlags, cfg *config.Config) error {
	if f.history == "-" || f.html == "-" {
		return fmt.Errorf("--history and --report-html require file paths")
	}
	used := map[string]string{}
	fileInfo := map[string]os.FileInfo{}
	isReadOption := func(name string) bool { return name == "config" || name == "var-file" }
	readPaths := []struct{ path, name string }{{f.path, "config"}}
	for _, variable := range f.variables {
		if variable.isFile {
			readPaths = append(readPaths, struct{ path, name string }{variable.value, "var-file"})
		}
	}
	for _, entry := range append(readPaths, []struct{ path, name string }{
		{f.jsonSummary, "json-summary"}, {f.history, "history"},
		{f.html, "report-html"}, {logPath(f, cfg), "log"},
	}...) {
		if entry.path == "" || entry.path == "-" {
			continue
		}
		absolute, err := filepath.Abs(entry.path)
		if err != nil {
			return err
		}
		if dir, err := filepath.EvalSymlinks(filepath.Dir(absolute)); err == nil {
			absolute = filepath.Join(dir, filepath.Base(absolute))
		}
		if original, ok := used[absolute]; ok && (!isReadOption(entry.name) || !isReadOption(original)) {
			return fmt.Errorf("--%s and --%s refer to the same file", entry.name, original)
		}
		used[absolute] = entry.name
		if info, err := os.Stat(absolute); err == nil {
			for path, existing := range fileInfo {
				name := used[path]
				if os.SameFile(info, existing) && (!isReadOption(entry.name) || !isReadOption(name)) {
					return fmt.Errorf("--%s and --%s refer to the same file", entry.name, name)
				}
			}
			fileInfo[absolute] = info
		}
	}
	return nil
}

func logPath(f *executionFlags, cfg *config.Config) string {
	if f.log == "stdout" {
		return ""
	}
	if f.log != "" {
		return f.log
	}
	return cfg.Global.LogFile
}

func (c cli) runPlaybook(ctx context.Context, cfg *config.Config, f *executionFlags) int {
	logConfig := &logger.LogConfig{
		Console: true, ConsoleOutput: c.err, NoColor: f.format == "json",
		OutputPath: logPath(f, cfg), Level: cfg.Global.LogLevel,
		MaxSize: 100, MaxBackups: 10, MaxAge: 30, Compress: true,
	}
	if cfg.Global.MaxLogSize > 0 {
		logConfig.MaxSize = int(cfg.Global.MaxLogSize)
	}
	if cfg.Global.MaxLogFiles > 0 {
		logConfig.MaxBackups = cfg.Global.MaxLogFiles
	}
	if f.level != "" {
		logConfig.Level = f.level
	}
	log := logger.NewLogger(logConfig)
	defer log.Close()
	runner := executor.NewTaskRunner(cfg, f.timeout, log, cfg.Concurrency, config.ParseTags(f.tags))
	defer runner.ReleaseSecretScope()
	runner.SetTaskTimeout(f.taskTimeout)
	runner.SetSkipTags(config.ParseTags(f.skipTags))
	runner.SetJSONSummaryPath(f.jsonSummary)
	runner.SetHistoryFile(f.history)
	runner.SetHTMLReportPath(f.html)
	runner.SetCheckMode(f.check)
	runner.SetDiffMode(f.diff)
	err := runner.RunWithContext(ctx)
	summary := runner.Summary()
	if f.format == "json" {
		if code := c.emitJSON(summary); code != 0 {
			return code
		}
	}
	if err == nil {
		return 0
	}
	code := exitFailed
	switch summary.Status {
	case "stopped":
		code = exitStopped
	case "no_targets":
		code = exitNoTargets
	case "success":
		code = exitArtifact
	}
	return c.errorf(code, "Execution failed: %s", runner.Redact(err.Error()))
}
