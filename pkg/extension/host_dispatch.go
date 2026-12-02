package extension

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/ipadroid/fleetkite/plugin-sdk/fkplugin"
)

type hostDispatcher map[string]func(context.Context, json.RawMessage) (any, error)

func (h hostDispatcher) names() []string { return slices.Sorted(maps.Keys(h)) }

func (h hostDispatcher) call(ctx context.Context, name string, params json.RawMessage) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	method, ok := h[name]
	if !ok {
		return nil, fmt.Errorf("Host method %q is not approved", name)
	}
	return method(ctx, params)
}

func (h hostDispatcher) callValue(ctx context.Context, name string, params any) (any, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	return h.call(ctx, name, raw)
}

func addHostMethod[A, R any](h hostDispatcher, name string, fn func(context.Context, A) (R, error)) {
	h[name] = func(ctx context.Context, raw json.RawMessage) (any, error) {
		var args A
		if err := readJSON(bytes.NewReader(raw), &args); err != nil || len(bytes.TrimSpace(raw)) == 0 || bytes.TrimSpace(raw)[0] != '{' {
			return nil, fmt.Errorf("invalid parameters for %s", name)
		}
		return fn(ctx, args)
	}
}

type aliasParam struct {
	Alias string `json:"alias"`
}
type pathParam struct {
	Path string `json:"path"`
}
type nameParam struct {
	Name string `json:"name"`
}
type hostCommandParams struct {
	Profile string          `json:"profile"`
	Options *CommandOptions `json:"options,omitempty"`
}
type hostLogParams struct {
	Level   string `json:"level"`
	Message string `json:"message"`
}
type hostSleepParams struct {
	MS *int64 `json:"ms"`
}
type hostTextParams struct {
	Root    string  `json:"root"`
	Path    string  `json:"path"`
	Content *string `json:"content"`
}

func newHostDispatcher(selected Selected, host HostAPI) (hostDispatcher, error) {
	dispatch := make(hostDispatcher)
	addHostMethod(dispatch, "host.bundle.readAsset", func(_ context.Context, args pathParam) (map[string]string, error) {
		content, err := selected.Bundle.readAsset(args.Path)
		if err != nil {
			return nil, err
		}
		return map[string]string{"content": content}, nil
	})
	addHostMethod(dispatch, "host.log", func(ctx context.Context, args hostLogParams) (any, error) {
		if !slices.Contains([]string{"debug", "info", "warn"}, args.Level) || len(args.Message) > 4096 {
			return nil, fmt.Errorf("invalid plugin log message")
		}
		if logger, ok := host.(hostLog); ok {
			logger.PluginLog(ctx, args.Level, args.Message)
		}
		return nil, nil
	})
	addHostMethod(dispatch, "host.sleep", func(ctx context.Context, fields map[string]json.RawMessage) (any, error) {
		rawMS, ok := fields["ms"]
		if !ok || len(fields) != 1 {
			return nil, fmt.Errorf("host.sleep requires integer milliseconds from 0 to 30000")
		}
		var ms *int64
		if err := readJSON(bytes.NewReader(rawMS), &ms); err != nil || ms == nil || *ms < 0 || *ms > 30000 {
			return nil, fmt.Errorf("host.sleep requires integer milliseconds from 0 to 30000")
		}
		return nil, sleepWithContext(ctx, *ms)
	})
	registerHostStdMethods(dispatch, &stdService{})
	resources, hasResources := host.(ResourceHost)
	if hasResourceCapabilities(selected.Approval.Grants) && !hasResources {
		return nil, fmt.Errorf("plugin resource capabilities are unavailable")
	}
	for _, permission := range selected.Approval.Grants {
		switch permission {
		case FactsRead:
			addHostMethod(dispatch, "host.facts", func(ctx context.Context, _ struct{}) (HostFacts, error) { return host.Facts(ctx) })
		case ServiceStatusPermission:
			addHostMethod(dispatch, "host.service.status", func(ctx context.Context, args ServiceRequest) (ServiceStatus, error) {
				if args.Action != "" {
					return ServiceStatus{}, fmt.Errorf("service.status accepts only unit")
				}
				return host.ServiceStatus(ctx, args.Unit)
			})
		case TextEnsure:
			addHostMethod(dispatch, "host.text.ensure", func(ctx context.Context, args hostTextParams) (TextOutcome, error) {
				if args.Content == nil {
					return TextOutcome{}, fmt.Errorf("text.ensure requires content")
				}
				return host.EnsureText(ctx, TextRequest{Root: args.Root, Path: args.Path, Content: *args.Content})
			})
		case FSRead:
			for _, method := range []string{"stat", "readText"} {
				addHostMethod(dispatch, "host.fs."+method, func(ctx context.Context, args FileRequest) (FileStatus, error) {
					return resources.ReadFile(ctx, method, args)
				})
			}
		case FSManage:
			for _, method := range []string{"mkdir", "absent", "symlink", "write"} {
				addHostMethod(dispatch, "host.fs."+method, func(ctx context.Context, args FileRequest) (OperationOutcome, error) {
					return resources.ManageFile(ctx, method, args)
				})
			}
		case ServiceEnsure:
			addHostMethod(dispatch, "host.service.ensure", resources.EnsureService)
		case NetProbe:
			addHostMethod(dispatch, "host.net.probe", func(ctx context.Context, args aliasParam) (ProbeOutcome, error) {
				return resources.ProbeNetwork(ctx, args.Alias)
			})
		case PackageQuery:
			addHostMethod(dispatch, "host.pkg.query", func(ctx context.Context, args nameParam) (PackageStatus, error) {
				return resources.QueryPackage(ctx, args.Name)
			})
		case PackageEnsure:
			addHostMethod(dispatch, "host.pkg.ensure", func(ctx context.Context, args nameParam) (OperationOutcome, error) {
				return resources.EnsurePackage(ctx, args.Name)
			})
		case ArtifactFetch:
			addHostMethod(dispatch, "host.artifact.fetch", func(ctx context.Context, args aliasParam) (ArtifactOutcome, error) {
				return resources.FetchArtifact(ctx, args.Alias)
			})
		case ArchiveExtract:
			addHostMethod(dispatch, "host.archive.extract", resources.ExtractArtifact)
		case CommandQuery, CommandChange:
			base, ok := host.(HostAPI15)
			if !ok {
				return nil, fmt.Errorf("command capabilities are unavailable")
			}
			addHostMethod(dispatch, "host."+permission, func(ctx context.Context, args hostCommandParams) (CommandOutcome, error) {
				if args.Options == nil {
					return base.RunCommand(ctx, permission, args.Profile)
				}
				if typed, ok := host.(TypedCommandHost); ok {
					return typed.RunTypedCommand(ctx, permission, args.Profile, *args.Options)
				}
				return CommandOutcome{}, fmt.Errorf("typed command capability is unavailable")
			})
		case HTTPRequest:
			base, ok := host.(HostAPI15)
			if !ok {
				return nil, fmt.Errorf("HTTP capability is unavailable")
			}
			addHostMethod(dispatch, "host.http.request", func(ctx context.Context, args fkplugin.HTTPRequest) (HTTPOutcome, error) {
				endpoint, ok := selected.Approval.HTTPEndpoints[args.Alias]
				if !ok || (args.ExpectedMethod != "" && endpoint.Method != args.ExpectedMethod) {
					return HTTPOutcome{}, fmt.Errorf("HTTP alias or requested method does not match approval")
				}
				if args.Options == nil {
					return base.RequestHTTP(ctx, args.Alias, args.Body)
				}
				if scoped, ok := host.(ScopedHTTPHost); ok {
					return scoped.RequestScopedHTTP(ctx, args.Alias, args.Body, HTTPRequestOptions(*args.Options))
				}
				return HTTPOutcome{}, fmt.Errorf("scoped HTTP options unavailable")
			})
		}
	}
	return dispatch, nil
}

// sleepWithContext 按毫秒等待并遵守上下文取消；0 毫秒立即返回。
func sleepWithContext(ctx context.Context, ms int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if ms == 0 {
		return nil
	}
	timer := time.NewTimer(time.Duration(ms) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ctx.Err()
	}
}

func registerHostStdMethods(dispatch hostDispatcher, std *stdService) {
	wrap := func(value any, err error) (any, error) {
		if err != nil {
			return nil, err
		}
		return map[string]any{"value": value}, nil
	}
	addStd := func(pathName string, required []string, optional []string, fn func(map[string]json.RawMessage) (any, error)) {
		addHostMethod(dispatch, "host.std."+pathName, func(_ context.Context, fields map[string]json.RawMessage) (any, error) {
			if err := validateExactFields(fields, required, optional); err != nil {
				return nil, fmt.Errorf("invalid parameters for host.std.%s: %w", pathName, err)
			}
			return wrap(fn(fields))
		})
	}
	addStd1 := func(pathName, key string, fn func(string) (any, error)) {
		addStd(pathName, []string{key}, nil, func(fields map[string]json.RawMessage) (any, error) {
			arg, err := decodeRequiredString(fields[key])
			if err != nil {
				return nil, err
			}
			return fn(arg)
		})
	}
	addStd2 := func(pathName, key1, key2 string, fn func(string, string) (any, error)) {
		addStd(pathName, []string{key1, key2}, nil, func(fields map[string]json.RawMessage) (any, error) {
			arg1, err := decodeRequiredString(fields[key1])
			if err != nil {
				return nil, err
			}
			arg2, err := decodeRequiredString(fields[key2])
			if err != nil {
				return nil, err
			}
			return fn(arg1, arg2)
		})
	}

	addStd1("codec.yaml.parse", "source", std.yamlParse)
	addStd("codec.yaml.stringify", []string{"value"}, nil, func(fields map[string]json.RawMessage) (any, error) {
		var data any
		if err := decodeBoundedJSONValue(fields["value"], false, &data); err != nil {
			return nil, err
		}
		return std.yamlStringify(data)
	})
	addStd1("codec.toml.parse", "source", std.tomlParse)
	addStd("codec.toml.stringify", []string{"data"}, nil, func(fields map[string]json.RawMessage) (any, error) {
		var data map[string]any
		if err := decodeBoundedJSONValue(fields["data"], true, &data); err != nil || data == nil {
			return nil, fmt.Errorf("toml.stringify requires one JSON object")
		}
		return std.tomlStringify(data)
	})
	addStd1("codec.ini.parse", "source", func(s string) (any, error) { return std.iniParse(s) })
	addStd("codec.ini.stringify", []string{"data"}, nil, func(fields map[string]json.RawMessage) (any, error) {
		data, err := decodeINIObject(fields["data"])
		if err != nil {
			return nil, err
		}
		return std.iniStringify(data)
	})
	addStd1("codec.base64.encode", "value", func(v string) (any, error) { return std.base64Encode(v) })
	addStd1("codec.base64.decode", "value", func(v string) (any, error) { return std.base64Decode(v) })

	addStd1("crypto.bcrypt", "password", func(p string) (any, error) { return std.bcrypt(p) })
	addStd1("crypto.sha256", "value", func(v string) (any, error) { return std.sha256Hex(v) })
	addStd2("crypto.hmacSha256", "key", "message", func(k, m string) (any, error) { return std.hmacSHA256Hex(k, m) })

	addStd2("ops.semver.satisfies", "version", "constraint", func(v, c string) (any, error) { return std.semverSatisfies(v, c) })
	addStd2("ops.semver.compare", "a", "b", func(a, b string) (any, error) { return std.semverCompare(a, b) })
	addStd1("ops.net.parseCIDR", "cidr", func(c string) (any, error) { return std.netParseCIDR(c) })
	addStd2("ops.net.contains", "cidr", "target", func(c, t string) (any, error) { return std.netContains(c, t) })
	addStd1("ops.path.clean", "path", func(p string) (any, error) { return std.pathClean(p) })
	addStd("ops.path.join", []string{"parts"}, nil, func(fields map[string]json.RawMessage) (any, error) {
		parts, err := decodeRequiredStrings(fields["parts"])
		if err != nil {
			return nil, err
		}
		return std.pathJoin(parts)
	})

	addStd("template.render", []string{"source", "data"}, []string{"options"}, func(fields map[string]json.RawMessage) (any, error) {
		source, err := decodeRequiredString(fields["source"])
		if err != nil {
			return nil, err
		}
		var data map[string]any
		if err := decodeBoundedJSONValue(fields["data"], true, &data); err != nil || data == nil {
			return nil, fmt.Errorf("template data must be a JSON object within 64 KiB")
		}
		var opts templateOptions
		if rawOpts, ok := fields["options"]; ok && string(bytes.TrimSpace(rawOpts)) != "null" {
			opts, err = decodeTemplateOptions(rawOpts)
			if err != nil {
				return nil, err
			}
		}
		return std.templateRender(source, data, opts)
	})
}

func validateExactFields(fields map[string]json.RawMessage, required, optional []string) error {
	for key := range fields {
		if !slices.Contains(required, key) && !slices.Contains(optional, key) {
			return fmt.Errorf("unknown field %q", key)
		}
	}
	for _, key := range required {
		if _, ok := fields[key]; !ok {
			return fmt.Errorf("missing required field %q", key)
		}
	}
	return nil
}

func decodeRequiredString(raw json.RawMessage) (string, error) {
	var value *string
	if err := readJSON(bytes.NewReader(raw), &value); err != nil || value == nil {
		return "", fmt.Errorf("expected string")
	}
	return *value, nil
}

func decodeRequiredStrings(raw json.RawMessage) ([]string, error) {
	var items []*string
	if err := readJSON(bytes.NewReader(raw), &items); err != nil || items == nil {
		return nil, fmt.Errorf("expected string array")
	}
	out := make([]string, len(items))
	for i, item := range items {
		if item == nil {
			return nil, fmt.Errorf("expected string array")
		}
		out[i] = *item
	}
	return out, nil
}

func decodeBoundedJSONValue(raw json.RawMessage, requireObject bool, out any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || len(trimmed) > stdLimit {
		return fmt.Errorf("std input exceeds 64 KiB")
	}
	if requireObject && trimmed[0] != '{' {
		return fmt.Errorf("expected JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var checked any
	if err := dec.Decode(&checked); err != nil {
		return err
	}
	if err := verifyNumbers(checked, 0); err != nil {
		return err
	}
	return readJSON(bytes.NewReader(trimmed), out)
}

func decodeINIObject(raw json.RawMessage) (map[string]map[string]string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' || len(trimmed) > stdLimit {
		return nil, fmt.Errorf("ini.stringify requires sections with string-valued keys")
	}
	var rawSections map[string]map[string]*string
	if err := readJSON(bytes.NewReader(trimmed), &rawSections); err != nil || rawSections == nil {
		return nil, fmt.Errorf("ini.stringify requires sections with string-valued keys")
	}
	sections := make(map[string]map[string]string, len(rawSections))
	for sectionName, section := range rawSections {
		if section == nil {
			return nil, fmt.Errorf("invalid INI section")
		}
		entries := make(map[string]string, len(section))
		for key, val := range section {
			if val == nil {
				return nil, fmt.Errorf("ini.stringify requires sections with string-valued keys")
			}
			entries[key] = *val
		}
		sections[sectionName] = entries
	}
	return sections, nil
}

func decodeTemplateOptions(raw json.RawMessage) (templateOptions, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return templateOptions{}, fmt.Errorf("invalid template options")
	}
	var fields map[string]json.RawMessage
	if err := readJSON(bytes.NewReader(trimmed), &fields); err != nil {
		return templateOptions{}, fmt.Errorf("invalid template options")
	}
	if err := validateExactFields(fields, nil, []string{"engine", "delimiters"}); err != nil {
		return templateOptions{}, fmt.Errorf("invalid template options")
	}
	var opts templateOptions
	var err error
	if rawEngine, ok := fields["engine"]; ok {
		if opts.Engine, err = decodeRequiredString(rawEngine); err != nil {
			return templateOptions{}, fmt.Errorf("invalid template options")
		}
	}
	if rawDelims, ok := fields["delimiters"]; ok {
		if opts.Delimiters, err = decodeRequiredStrings(rawDelims); err != nil {
			return templateOptions{}, fmt.Errorf("invalid template options")
		}
	}
	return opts, nil
}
