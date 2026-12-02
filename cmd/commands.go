package main

import (
	"fmt"
	"runtime/debug"
	"strings"

	"github.com/ipadroid/fleetkite"
	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/internal/workflow"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/util"
	"gopkg.in/yaml.v3"
)

// namedArguments also accepts filters written after the action's positional name.
func namedArguments(args []string) []string {
	if len(args) > 0 && args[0] != "-" && !strings.HasPrefix(args[0], "-") {
		rest := append([]string(nil), args[1:]...)
		return append(rest, "--", args[0])
	}
	return args
}

func (c cli) plugins(args []string) int {
	action := "list"
	if len(args) != 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	fs := c.flags("plugins")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: fleetkite plugins list [--format text|json]\n       fleetkite plugins show NAME [--format text|json]")
		fmt.Fprintln(fs.Output(), "       fleetkite plugins install SOURCE [--format text|json]")
		fmt.Fprintln(fs.Output(), "       fleetkite plugins verify SOURCE [--format text|json]")
		fmt.Fprintln(fs.Output(), "       fleetkite plugins keygen --out KEY_FILE [--pub-out PUB_FILE] [--format text|json]")
		fmt.Fprintln(fs.Output(), "       fleetkite plugins sign SOURCE --key KEY_FILE [--output OUT.zip] [--format text|json]")
		fmt.Fprintln(fs.Output(), "       fleetkite plugins lock ID --project DIR [--version VERSION|--sha256 DIGEST]")
		fmt.Fprintln(fs.Output(), "       fleetkite plugins trust ID [--version VERSION|--sha256 DIGEST] [--roots FILE|--scopes FILE] [--yes]")
		fmt.Fprintln(fs.Output(), "       fleetkite plugins revoke ID [--version VERSION|--sha256 DIGEST]")
		fmt.Fprintln(fs.Output(), "Use show to see arguments, defaults, check mode, and a valid YAML task example.")
		fs.PrintDefaults()
	}
	format := fs.String("format", "text", "Output format: text or json.")
	project := fs.String("project", "", "Project directory containing plugins.lock.json (lock defaults to the current directory).")
	version := fs.String("version", "", "Select an exact installed plugin version.")
	digest := fs.String("sha256", "", "Select an exact installed package digest.")
	rootsFile := fs.String("roots", "", "JSON array of approved remote text roots.")
	scopesFile := fs.String("scopes", "", "JSON object of approved textRoots, httpEndpoints and commandProfiles.")
	yes := fs.Bool("yes", false, "Explicitly approve the displayed digest, capabilities and scopes without prompting.")
	keyFile := fs.String("key", "", "Path to a PKCS#8 Ed25519 private key PEM file for plugins sign.")
	outputPath := fs.String("output", "", "Output ZIP path for plugins sign (defaults to signing the source in place).")
	outKey := fs.String("out", "", "Output private key PEM path for plugins keygen.")
	pubOut := fs.String("pub-out", "", "Optional public key PEM path for plugins keygen.")
	if goOn, code := c.parse(fs, namedArguments(args)); !goOn {
		return code
	}
	if !validFormat(*format) {
		return c.errorf(exitUsage, "invalid --format %q", *format)
	}
	if (*rootsFile != "" && *scopesFile != "") || (action != "trust" && (*rootsFile != "" || *scopesFile != "")) {
		return c.errorf(exitUsage, "use either --roots or --scopes with plugins trust")
	}
	if action != "sign" && (*keyFile != "" || *outputPath != "") {
		return c.errorf(exitUsage, "--key and --output are only valid with plugins sign")
	}
	if action != "keygen" && (*outKey != "" || *pubOut != "") {
		return c.errorf(exitUsage, "--out and --pub-out are only valid with plugins keygen")
	}
	store := extension.DefaultStore()
	switch action {
	case "keygen":
		if fs.NArg() != 0 || *outKey == "" {
			return c.errorf(exitUsage, "plugins keygen requires --out KEY_FILE")
		}
		return c.keygenPlugin(*outKey, *pubOut, *format)
	case "sign":
		if fs.NArg() != 1 || *keyFile == "" {
			return c.errorf(exitUsage, "plugins sign requires SOURCE and --key KEY_FILE")
		}
		return c.signPlugin(fs.Arg(0), *keyFile, *outputPath, *format)
	case "verify":
		if fs.NArg() != 1 {
			return c.errorf(exitUsage, "plugins verify requires one argument")
		}
		return c.verifyPlugin(fs.Arg(0), *format)
	case "install", "lock", "trust", "revoke":
		if fs.NArg() != 1 {
			return c.errorf(exitUsage, "plugins %s requires one argument", action)
		}
		return c.managePlugin(store, action, fs.Arg(0), *format, *project, *version, *digest, *rootsFile, *scopesFile, *yes)
	case "list":
		if fs.NArg() > 0 {
			return c.errorf(exitUsage, "plugins list takes no positional arguments")
		}
		list, err := workflow.PluginCatalogue(store, *project)
		if err != nil {
			return c.errorf(exitUsage, "%v", err)
		}
		if *format == "json" {
			return c.emitJSON(workflow.PluginList(list))
		}
		for _, p := range list {
			if p.Manifest == nil {
				fmt.Fprintf(c.out, "%-15s %-22s %s\n", p.Name, p.CheckMode, p.Description)
			} else if p.Publisher != "" {
				fmt.Fprintf(c.out, "%s@%s  %s  publisher:%s  %s\n", p.Name, p.Version, p.SHA256, p.Publisher, p.Description)
			} else {
				fmt.Fprintf(c.out, "%s@%s  %s  %s\n", p.Name, p.Version, p.SHA256, p.Description)
			}
		}
		return 0
	case "show":
		if fs.NArg() != 1 {
			return c.errorf(exitUsage, "use fleetkite plugins show NAME")
		}
		name := fs.Arg(0)
		p, ok := workflow.DescribePlugin(name)
		if extension.ValidID(name) {
			if *project != "" {
				lock, err := extension.ReadLock(*project)
				if err != nil {
					return c.errorf(exitUsage, "%v", err)
				}
				pin, exists := lock.Plugins[name]
				if !exists {
					return c.errorf(exitUsage, "plugin %s is not pinned in the project", name)
				}
				*version, *digest = pin.Version, pin.Digest
			}
			bundle, err := store.Select(name, *version, *digest)
			if err != nil {
				return c.errorf(exitUsage, "%v", err)
			}
			p, ok = workflow.ExternalPluginInfo(bundle), true
		}
		if !ok {
			return c.errorf(exitUsage, "unknown plugin %q; use fleetkite plugins list", name)
		}
		if *format == "json" {
			return c.emitJSON(p)
		}
		if p.Manifest != nil {
			publisher := p.Publisher
			if publisher == "" {
				publisher = "unsigned"
			}
			fmt.Fprintf(c.out, "Version: %s\nHost API: %s\nSHA-256: %s\nPublisher: %s\nPermissions: %s\n", p.Version, p.Manifest.APIVersion, p.SHA256, publisher, strings.Join(p.Manifest.Permissions, ", "))
		}
		fmt.Fprintf(c.out, "%s — %s\nCheck mode: %s · Diff: %t\n", p.Name, p.Description, p.CheckMode, p.Diff)
		if len(p.Arguments) == 0 {
			fmt.Fprintln(c.out, "No plugin-specific arguments.")
		}
		for _, arg := range p.Arguments {
			extra := ""
			if arg.Required {
				extra += ", required"
			}
			if arg.Default != nil {
				extra += fmt.Sprintf(", default %v", arg.Default)
			}
			fmt.Fprintf(c.out, "  %s (%s%s) — %s\n", arg.Name, arg.Type, extra, arg.Description)
			if len(arg.Values) > 0 {
				fmt.Fprintln(c.out, "    Values:", strings.Join(arg.Values, ", "))
			}
		}
		if p.Notes != "" {
			fmt.Fprintln(c.out, p.Notes)
		}
		body, err := yaml.Marshal([]any{p.Example})
		if err != nil {
			return c.errorf(exitArtifact, "render example: %v", err)
		}
		fmt.Fprintf(c.out, "\nYAML task example:\n%s", body)
		return 0
	default:
		return c.errorf(exitUsage, "unknown plugins action %q; use fleetkite plugins -h", action)
	}
}

func (c cli) diagnose(args []string) int {
	fs := c.flags("diagnose")
	path := fs.String("input", "-", "JSON run summary or JSONL history path. Use - for stdin.")
	format := fs.String("format", "text", "Output format: text or json.")
	if goOn, code := c.parse(fs, namedArguments(args)); !goOn {
		return code
	}
	if fs.NArg() == 1 && *path == "-" {
		*path = fs.Arg(0)
	} else if fs.NArg() != 0 || !validFormat(*format) {
		return c.errorf(exitUsage, "use fleetkite diagnose --input PATH --format text|json")
	}
	if !validFormat(*format) {
		return c.errorf(exitUsage, "invalid --format %q", *format)
	}
	input, err := c.readInput(*path, 32<<20)
	if err != nil {
		return c.errorf(exitUsage, "read summary: %v", err)
	}
	summary, err := workflow.ReadSummary(strings.NewReader(string(input)))
	if err != nil {
		return c.errorf(exitUsage, "%v", err)
	}
	diagnosis := workflow.Diagnose(summary)
	if *format == "json" {
		return c.emitJSON(diagnosis)
	}
	fmt.Fprintln(c.out, "Execution status:", diagnosis.Status)
	for _, item := range diagnosis.Findings {
		fmt.Fprintf(c.out, "%s %s %s — %s\n  %s\n", item.Code, item.Host, item.Play, item.Detail, item.Action)
	}
	if len(diagnosis.Findings) == 0 {
		fmt.Fprintln(c.out, "No failures were recorded in the supplied summary.")
	}
	return 0
}

func (c cli) templates(args []string) int {
	action := "list"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	fs := c.flags("templates")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: fleetkite templates list [--format text|json]\n       fleetkite templates show NAME [--format text|json]\n       fleetkite templates render NAME --host IP --user USER [--port PORT] [--path PATH] [--format yaml|json]")
		fmt.Fprintln(fs.Output(), "Rendering produces a playbook draft with no credentials and performs no SSH operations.")
	}
	format := fs.String("format", "text", "Output format.")
	var input workflow.TemplateInput
	if action == "render" {
		*format = "yaml"
		fs.StringVar(&input.Host, "host", "", "Explicit target IP.")
		fs.StringVar(&input.User, "user", "", "SSH user.")
		fs.IntVar(&input.Port, "port", 22, "SSH port.")
		fs.StringVar(&input.Path, "path", "", "Absolute remote file path for file-stat.")
	}
	if goOn, code := c.parse(fs, namedArguments(args)); !goOn {
		return code
	}
	list := workflow.Templates()
	switch action {
	case "render":
		if fs.NArg() != 1 || (*format != "yaml" && *format != "json") {
			return c.errorf(exitUsage, "templates render requires NAME and --format yaml or json")
		}
		draft, err := workflow.DraftTemplate(fs.Arg(0), input)
		if err != nil {
			return c.errorf(exitUsage, "%v", err)
		}
		if *format == "json" {
			return c.emitJSON(draft)
		}
		fmt.Fprint(c.out, draft.YAML)
		return 0
	case "show":
		if fs.NArg() != 1 || !validFormat(*format) {
			return c.errorf(exitUsage, "templates show requires NAME")
		}
		for _, item := range list {
			if item.Name != fs.Arg(0) {
				continue
			}
			if *format == "json" {
				return c.emitJSON(item)
			}
			fmt.Fprintf(c.out, "%s — %s\nInputs: %s\n", item.Name, item.Description, strings.Join(item.Inputs, ", "))
			return 0
		}
		return c.errorf(exitUsage, "unknown template %q", fs.Arg(0))
	case "list":
		if fs.NArg() != 0 || !validFormat(*format) {
			return c.errorf(exitUsage, "use fleetkite templates list --format text|json")
		}
		if *format == "json" {
			return c.emitJSON(list)
		}
		for _, item := range list {
			fmt.Fprintf(c.out, "%s — %s\n", item.Name, item.Description)
		}
		return 0
	default:
		return c.errorf(exitUsage, "unknown templates action %q; use fleetkite templates -h", action)
	}
}

func (c cli) convert(args []string) int {
	fs := c.flags("convert")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: fleetkite convert FILE\nConverts a local playbook to JSON and may include credentials from the input.")
	}
	if goOn, code := c.parse(fs, args); !goOn {
		return code
	}
	if fs.NArg() != 1 || fs.Arg(0) == "-" {
		return c.errorf(exitUsage, "use fleetkite convert FILE")
	}
	cfg, err := config.LoadConfig(fs.Arg(0))
	if err != nil {
		return c.errorf(exitFailed, "load config: %v", err)
	}
	return c.emitJSON(cfg)
}

func (c cli) vault(args []string) int {
	const usage = "Usage: fleetkite vault encrypt|decrypt VALUE|-\nUse - to read the value from stdin. Set FLEETKITE_VAULT_PASS in the environment."
	if len(args) > 0 && (isHelp(args[0]) || (len(args) == 2 && isHelp(args[1]))) {
		fmt.Fprintln(c.out, usage)
		return 0
	}
	if len(args) != 2 || (args[0] != "encrypt" && args[0] != "decrypt") {
		return c.errorf(exitUsage, usage)
	}
	text := args[1]
	if text == "-" {
		body, err := c.readInput("-", 1<<20)
		if err != nil {
			return c.errorf(exitUsage, "read vault input: %v", err)
		}
		text = string(body)
	}
	password := util.VaultPassword()
	if password == "" {
		return c.errorf(exitFailed, "set %s in the environment", util.VaultPassEnv)
	}
	action := util.Encrypt
	if args[0] == "decrypt" {
		action = util.Decrypt
	}
	result, err := action(text, password)
	if err != nil {
		return c.errorf(exitFailed, "vault %s: %v", args[0], err)
	}
	fmt.Fprintln(c.out, result)
	return 0
}

type buildVersion struct {
	Version  string `json:"version"`
	Revision string `json:"revision,omitempty"`
}

// Set to "true" by the release build after validating its tag.
var releaseBuild string

func currentVersion() buildVersion {
	result := buildVersion{Version: fleetkite.Version()}
	if releaseBuild != "true" {
		result.Version += "-dev"
	}
	if release, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range release.Settings {
			if setting.Key == "vcs.revision" {
				result.Revision = setting.Value
			}
		}
	}
	return result
}

func (c cli) version(args []string) int {
	fs := c.flags("version")
	format := fs.String("format", "text", "Output format: text or json.")
	if goOn, code := c.parse(fs, args); !goOn {
		return code
	}
	if !validFormat(*format) || fs.NArg() > 0 {
		return c.errorf(exitUsage, "use fleetkite version --format text|json")
	}
	version := currentVersion()
	if *format == "json" {
		return c.emitJSON(version)
	}
	fmt.Fprintln(c.out, "FleetKite", version.Version, version.Revision)
	return 0
}
