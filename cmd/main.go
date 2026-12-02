package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/ipadroid/fleetkite/internal/workflow"
)

const (
	exitFailed    = 1
	exitUsage     = 2
	exitNoTargets = 3
	exitArtifact  = 4
	exitStopped   = 130
)

type cli struct {
	in       io.Reader
	out, err io.Writer
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := (cli{os.Stdin, os.Stdout, os.Stderr}).run(ctx, os.Args[1:])
	stop()
	os.Exit(code)
}

type commandInfo struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Examples    []string `json:"examples"`
}

var commands = []commandInfo{
	{"run", "Execute a playbook; use --format json for a single summary on stdout.", []string{"fleetkite run --config playbook.yml --limit web --format json", "fleetkite run --config - --base-dir . --format json"}},
	{"validate", "Validate playbook structure and visible plugin arguments without SSH.", []string{"fleetkite validate --config playbook.yml --format json", "fleetkite validate --inline --config - --format json"}},
	{"inspect", "Show targets per play, tasks, check-mode behavior and warnings without SSH.", []string{"fleetkite inspect --config playbook.yml --format json"}},
	{"plugins", "List plugins or show the arguments and example for a plugin.", []string{"fleetkite plugins list --format json", "fleetkite plugins show shell --format json"}},
	{"schema", "Show command, option, exit code and playbook-field metadata.", []string{"fleetkite schema --format json"}},
	{"diagnose", "Explain issues from a JSON run summary or the last JSONL history entry.", []string{"fleetkite diagnose --input summary.json --format json"}},
	{"templates", "List, show or render built-in read-only playbook drafts.", []string{"fleetkite templates list", "fleetkite templates render facts --host 192.0.2.10 --user ops"}},
	{"mcp", "Serve plugin information, offline validation, diagnostics and drafts over stdio.", []string{"fleetkite mcp"}},
	{"convert", "Convert a local YAML/JSON playbook to normalized JSON.", []string{"fleetkite convert playbook.yml"}},
	{"vault", "Encrypt or decrypt values with FLEETKITE_VAULT_PASS.", []string{"fleetkite vault encrypt -", "fleetkite vault decrypt -"}},
	{"version", "Show the installed build version.", []string{"fleetkite version --format json"}},
	{"help", "Show help for the CLI or a command.", []string{"fleetkite help run", "fleetkite help plugins", "fleetkite help --format json"}},
}

func findCommand(name string) (commandInfo, bool) {
	for _, command := range commands {
		if command.Name == name {
			return command, true
		}
	}
	return commandInfo{}, false
}

func (c cli) run(ctx context.Context, argv []string) int {
	if len(argv) == 0 || (len(argv) == 1 && isHelp(argv[0])) {
		c.printHelp()
		return 0
	}
	name, args := argv[0], argv[1:]
	switch name {
	case "run", "validate", "inspect":
		return c.execution(ctx, name, args)
	case "plugins":
		return c.plugins(args)
	case "schema":
		return c.schema(args)
	case "diagnose":
		return c.diagnose(args)
	case "templates":
		return c.templates(args)
	case "mcp":
		return c.mcp(ctx, args)
	case "vault":
		return c.vault(args)
	case "convert":
		return c.convert(args)
	case "version", "--version":
		return c.version(args)
	case "help":
		if len(args) == 0 {
			c.printHelp()
			return 0
		}
		if len(args) <= 2 && !strings.HasPrefix(args[0], "-") {
			if _, ok := findCommand(args[0]); ok {
				return c.run(ctx, append(slices.Clone(args), "--help"))
			}
			return c.errorf(exitUsage, "unknown command %q", args[0])
		}
		return c.schema(args)
	default:
		return c.errorf(exitUsage, "unknown command %q; run fleetkite -h", name)
	}
}

func (c cli) printHelp() {
	fmt.Fprintln(c.out, "FleetKite runs YAML or JSON playbooks over SSH or on the controller.")
	fmt.Fprintln(c.out, "\nUsage: fleetkite <command> [options]")
	fmt.Fprintln(c.out, "\nCommands:")
	for _, command := range commands {
		fmt.Fprintf(c.out, "  %-10s %s\n", command.Name, command.Description)
	}
	fmt.Fprintln(c.out, "\nStart with plugins list, plugins show NAME, validate, and inspect. Use fleetkite help <command> for flags and examples.")
}

func (c cli) flags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(c.err)
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: fleetkite %s [options]\n", name)
		if command, ok := findCommand(name); ok {
			fmt.Fprintln(fs.Output(), command.Description)
			if len(command.Examples) != 0 {
				fmt.Fprintln(fs.Output(), "Examples:")
				for _, example := range command.Examples {
					fmt.Fprintln(fs.Output(), "  "+example)
				}
			}
		}
		fs.PrintDefaults()
	}
	return fs
}

func isHelp(arg string) bool { return arg == "-h" || arg == "--help" || arg == "-help" }

func (c cli) parse(fs *flag.FlagSet, args []string) (bool, int) {
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if isHelp(arg) {
			fs.SetOutput(c.out)
			fs.Usage()
			return false, 0
		}
	}
	if err := fs.Parse(args); err != nil {
		return false, exitUsage
	}
	return true, 0
}

func (c cli) errorf(code int, format string, args ...any) int {
	fmt.Fprintf(c.err, format+"\n", args...)
	return code
}

func (c cli) emitJSON(value any) int {
	encoder := json.NewEncoder(c.out)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		return c.errorf(exitArtifact, "write JSON: %v", err)
	}
	return 0
}

func validFormat(value string) bool { return value == "text" || value == "json" }

type optionInfo struct {
	Name        string `json:"name"`
	Default     string `json:"default"`
	Description string `json:"description"`
}

func (c cli) schema(args []string) int {
	fs := c.flags("schema")
	format := fs.String("format", "json", "Output format: text or json.")
	if goOn, code := c.parse(fs, args); !goOn {
		return code
	}
	if fs.NArg() != 0 || !validFormat(*format) {
		return c.errorf(exitUsage, "schema expects --format text or json")
	}
	if *format == "text" {
		c.printHelp()
		fmt.Fprintln(c.out, "\nExit codes:")
		for _, code := range []struct {
			n    int
			text string
		}{
			{0, "success"}, {exitFailed, "execution failed"}, {exitUsage, "invalid input or usage"}, {exitNoTargets, "no matching targets"},
			{exitArtifact, "artifact/output failure"}, {exitStopped, "canceled"},
		} {
			fmt.Fprintf(c.out, "  %d  %s\n", code.n, code.text)
		}
		return 0
	}
	return c.emitJSON(c.commandSchema())
}

func (c cli) commandSchema() any {
	options := map[string][]optionInfo{}
	for _, name := range []string{"run", "validate", "inspect"} {
		flags, _ := c.executionOptions(name)
		flags.VisitAll(func(f *flag.Flag) {
			options[name] = append(options[name], optionInfo{f.Name, f.DefValue, f.Usage})
		})
	}
	return struct {
		Version    int                     `json:"schema_version"`
		Commands   []commandInfo           `json:"commands"`
		Options    map[string][]optionInfo `json:"execution_options"`
		ExitCodes  map[int]string          `json:"exit_codes"`
		TaskFields []workflow.Argument     `json:"task_fields"`
	}{1, commands, options, map[int]string{0: "success", exitFailed: "execution failed", exitUsage: "invalid input or usage",
		exitNoTargets: "no matching targets", exitArtifact: "artifact/output failure", exitStopped: "canceled"}, workflow.TaskFields()}
}
