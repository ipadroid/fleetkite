package extension

import (
	"context"
	"fmt"
	"strings"

	"github.com/dop251/goja"
)

type hostLog interface {
	PluginLog(ctx context.Context, level, message string)
}

type gojaHandler func(goja.FunctionCall) (any, error)
type gojaBind func(gojaHandler) func(goja.FunctionCall) goja.Value

func bindRuntimeSupport(ctx context.Context, vm *goja.Runtime, api *goja.Object, dispatch hostDispatcher, bind gojaBind, freeze, pack goja.Callable) error {
	attach := func(parent *goja.Object, name string, methods map[string]gojaHandler) error {
		obj := vm.NewObject()
		for method, handler := range methods {
			if err := obj.Set(method, bind(handler)); err != nil {
				return err
			}
		}
		if _, err := freeze(goja.Undefined(), obj); err != nil {
			return err
		}
		return parent.Set(name, obj)
	}
	calls := 0
	bounded := func(handler gojaHandler) gojaHandler {
		return func(call goja.FunctionCall) (any, error) {
			calls++
			if calls > 256 {
				return nil, fmt.Errorf("plugin exceeded runtime support call limit")
			}
			return handler(call)
		}
	}
	logMethods := make(map[string]gojaHandler)
	for _, level := range []string{"debug", "info", "warn"} {
		logMethods[level] = bounded(func(call goja.FunctionCall) (any, error) {
			text, err := stringArgs(call, 1)
			if err != nil {
				return nil, err
			}
			return dispatch.callValue(ctx, "host.log", hostLogParams{Level: level, Message: text[0]})
		})
	}
	if err := attach(api, "log", logMethods); err != nil {
		return err
	}
	if err := api.Set("sleep", bind(bounded(func(call goja.FunctionCall) (any, error) {
		ms := call.Argument(0)
		if !goja.IsNumber(ms) {
			return nil, fmt.Errorf("host.sleep requires integer milliseconds from 0 to 30000")
		}
		n, ok := ms.Export().(int64)
		if len(call.Arguments) != 1 || !ok {
			return nil, fmt.Errorf("host.sleep requires integer milliseconds from 0 to 30000")
		}
		return dispatch.callValue(ctx, "host.sleep", hostSleepParams{MS: &n})
	}))); err != nil {
		return err
	}
	if err := attach(api, "bundle", map[string]gojaHandler{
		"readAsset": bounded(func(call goja.FunctionCall) (any, error) {
			args, err := stringArgs(call, 1)
			if err != nil {
				return nil, err
			}
			return dispatch.callValue(ctx, "host.bundle.readAsset", pathParam{Path: args[0]})
		}),
	}); err != nil {
		return err
	}

	stdSvc := &stdService{}
	std := vm.NewObject()
	stringsFn := func(count int, fn func([]string) (any, error)) gojaHandler {
		return bounded(func(call goja.FunctionCall) (any, error) {
			args, err := stringArgs(call, count)
			if err != nil {
				return nil, err
			}
			return fn(args)
		})
	}
	openJSON := func(value goja.Value, out any) error {
		raw, err := pack(goja.Undefined(), value)
		if err != nil {
			return err
		}
		if len(raw.String()) > stdLimit {
			return fmt.Errorf("std input exceeds 64 KiB")
		}
		return readJSON(strings.NewReader(raw.String()), out)
	}
	codec := vm.NewObject()
	if err := attach(codec, "yaml", map[string]gojaHandler{
		"parse": stringsFn(1, func(args []string) (any, error) { return stdSvc.yamlParse(args[0]) }),
		"stringify": bounded(func(call goja.FunctionCall) (any, error) {
			if len(call.Arguments) != 1 {
				return nil, fmt.Errorf("yaml.stringify requires one JSON value")
			}
			var data any
			if err := openJSON(call.Argument(0), &data); err != nil {
				return nil, err
			}
			return stdSvc.yamlStringify(data)
		}),
	}); err != nil {
		return err
	}
	if err := attach(codec, "toml", map[string]gojaHandler{
		"parse": stringsFn(1, func(a []string) (any, error) { return stdSvc.tomlParse(a[0]) }),
		"stringify": bounded(func(call goja.FunctionCall) (any, error) {
			var data map[string]any
			if len(call.Arguments) != 1 || openJSON(call.Argument(0), &data) != nil || data == nil {
				return nil, fmt.Errorf("toml.stringify requires one JSON object")
			}
			return stdSvc.tomlStringify(data)
		}),
	}); err != nil {
		return err
	}
	if err := attach(codec, "ini", map[string]gojaHandler{
		"parse": stringsFn(1, func(a []string) (any, error) { return stdSvc.iniParse(a[0]) }),
		"stringify": bounded(func(call goja.FunctionCall) (any, error) {
			var data map[string]map[string]string
			if len(call.Arguments) != 1 || openJSON(call.Argument(0), &data) != nil || data == nil {
				return nil, fmt.Errorf("ini.stringify requires sections with string-valued keys")
			}
			return stdSvc.iniStringify(data)
		}),
	}); err != nil {
		return err
	}
	if err := attach(codec, "base64", map[string]gojaHandler{
		"encode": stringsFn(1, func(a []string) (any, error) { return stdSvc.base64Encode(a[0]) }),
		"decode": stringsFn(1, func(a []string) (any, error) { return stdSvc.base64Decode(a[0]) }),
	}); err != nil {
		return err
	}
	if _, err := freeze(goja.Undefined(), codec); err != nil {
		return err
	}
	if err := std.Set("codec", codec); err != nil {
		return err
	}

	if err := attach(std, "crypto", map[string]gojaHandler{
		"bcrypt":     stringsFn(1, func(a []string) (any, error) { return stdSvc.bcrypt(a[0]) }),
		"sha256":     stringsFn(1, func(a []string) (any, error) { return stdSvc.sha256Hex(a[0]) }),
		"hmacSha256": stringsFn(2, func(a []string) (any, error) { return stdSvc.hmacSHA256Hex(a[0], a[1]) }),
	}); err != nil {
		return err
	}

	ops := vm.NewObject()
	if err := attach(ops, "semver", map[string]gojaHandler{
		"satisfies": stringsFn(2, func(a []string) (any, error) { return stdSvc.semverSatisfies(a[0], a[1]) }),
		"compare":   stringsFn(2, func(a []string) (any, error) { return stdSvc.semverCompare(a[0], a[1]) }),
	}); err != nil {
		return err
	}
	if err := attach(ops, "net", map[string]gojaHandler{
		"parseCIDR": stringsFn(1, func(a []string) (any, error) { return stdSvc.netParseCIDR(a[0]) }),
		"contains":  stringsFn(2, func(a []string) (any, error) { return stdSvc.netContains(a[0], a[1]) }),
	}); err != nil {
		return err
	}
	if err := attach(ops, "path", map[string]gojaHandler{
		"clean": stringsFn(1, func(a []string) (any, error) { return stdSvc.pathClean(a[0]) }),
		"join":  stringsFn(-1, func(a []string) (any, error) { return stdSvc.pathJoin(a) }),
	}); err != nil {
		return err
	}
	if _, err := freeze(goja.Undefined(), ops); err != nil {
		return err
	}
	if err := std.Set("ops", ops); err != nil {
		return err
	}

	if err := attach(std, "template", map[string]gojaHandler{
		"render": bounded(func(call goja.FunctionCall) (any, error) {
			source, ok := call.Argument(0).(goja.String)
			if !ok || len(call.Arguments) < 2 || len(call.Arguments) > 3 || len(source.String()) > templateLimit {
				return nil, fmt.Errorf("template.render requires a template of at most 8 KiB and a JSON object")
			}
			var data map[string]any
			if err := openJSON(call.Argument(1), &data); err != nil || data == nil {
				return nil, fmt.Errorf("template data must be a JSON object within 64 KiB")
			}
			var opts templateOptions
			if len(call.Arguments) == 3 {
				if err := openJSON(call.Argument(2), &opts); err != nil {
					return nil, fmt.Errorf("invalid template options")
				}
			}
			return stdSvc.templateRender(source.String(), data, opts)
		}),
	}); err != nil {
		return err
	}
	if _, err := freeze(goja.Undefined(), std); err != nil {
		return err
	}
	return vm.GlobalObject().DefineDataProperty("std", std, goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_TRUE)
}

func stringArgs(call goja.FunctionCall, count int) ([]string, error) {
	if (count >= 0 && len(call.Arguments) != count) || len(call.Arguments) > 32 {
		return nil, fmt.Errorf("invalid number of plugin arguments")
	}
	args := make([]string, len(call.Arguments))
	budget := stdLimit
	for i, value := range call.Arguments {
		str, ok := value.(goja.String)
		if !ok {
			return nil, fmt.Errorf("expected string argument")
		}
		if str.Length() > budget {
			return nil, fmt.Errorf("plugin string arguments exceed 64 KiB")
		}
		args[i] = str.String()
		budget -= len(args[i])
		if budget < 0 {
			return nil, fmt.Errorf("plugin string arguments exceed 64 KiB")
		}
	}
	return args, nil
}
