package extension

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/dop251/goja"
	"github.com/dop251/goja/parser"
	"github.com/ipadroid/fleetkite/plugin-sdk/fkplugin"
	"github.com/ipadroid/fleetkite/plugin-sdk/protocol"
)

type PluginRuntime interface {
	Execute(ctx context.Context, selected Selected, input Invocation, host HostAPI) (Output, error)
}

type Invocation struct {
	Args  map[string]any
	Check bool
	Diff  bool
}

type Output struct {
	Message string         `json:"message"`
	Data    map[string]any `json:"data"`
}

type HostAPI interface {
	Facts(ctx context.Context) (HostFacts, error)
	ServiceStatus(ctx context.Context, unit string) (ServiceStatus, error)
	EnsureText(ctx context.Context, req TextRequest) (TextOutcome, error)
}

type HostFacts struct {
	OSID           string `json:"osId,omitempty"`
	OSVersionID    string `json:"osVersionId,omitempty"`
	Architecture   string `json:"architecture,omitempty"`
	ServiceManager string `json:"serviceManager,omitempty"`
}

type ServiceStatus struct {
	Unit          string `json:"unit"`
	Exists        bool   `json:"exists"`
	LoadState     string `json:"loadState"`
	ActiveState   string `json:"activeState,omitempty"`
	SubState      string `json:"subState,omitempty"`
	UnitFileState string `json:"unitFileState,omitempty"`
}

type TextRequest struct {
	Root    string `json:"root"`
	Path    string `json:"path"`
	Content string `json:"content"`
}

type TextOutcome struct {
	Action  string `json:"action"`
	Applied bool   `json:"applied"`
}

var ErrUnsupported = errors.New("host capability is unsupported")

type ScriptError struct{ cause error }

func (e *ScriptError) Error() string { return e.cause.Error() }
func (e *ScriptError) Unwrap() error { return e.cause }

type Goja struct{}

const maxJSValue = 1 << 20

// This bridge captures the JSON and object helpers before the plugin can modify
// its globals. Data is copied into JS, never exposed as a reflected Go value.
const bridge = `(function () {
    const parse = JSON.parse, stringify = JSON.stringify;
    const freeze = Object.freeze, values = Object.values;
    const finite = Number.isFinite, integer = Number.isInteger, safeInteger = Number.isSafeInteger;
    const own = Function.prototype.call.bind(Object.prototype.hasOwnProperty);
    const TypeErrorCtor = TypeError;
    function deepFreeze(value) {
        if (value && typeof value === "object") {
            for (const child of values(value)) deepFreeze(child);
            freeze(value);
        }
        return value;
    }
    function jsonValue(key, value) {
        switch (typeof value) {
        case "undefined": case "symbol": case "function": throw new TypeErrorCtor("only JSON values are supported");
        case "number":
            if (!finite(value) || (integer(value) && !safeInteger(value))) throw new TypeErrorCtor("number is outside the safe JSON range");
        }
        return value;
    }
    function pack(obj) { return stringify(obj, jsonValue); }
    function packOutput(obj) {
        if (obj && obj.data !== null && typeof obj.data === "object") {
            const data = obj.data;
            for (const key of ["status", "msg", "diff"]) {
                if (own(data, key)) throw new TypeErrorCtor("plugin output data uses reserved key " + key);
            }
        }
        return pack(obj);
    }
    const descriptor = Object.getOwnPropertyDescriptor;
    const slice = Function.prototype.call.bind(String.prototype.slice);
    function describe(value) {
        // Never invoke a thrown object's toString, message getter or inherited properties.
        if (typeof value === "string") return slice(value, 0, 4096);
        if (value && typeof value === "object") {
            const d = descriptor(value, "message");
            if (d && own(d, "value") && typeof d.value === "string") return slice(d.value, 0, 4096);
        }
        return "";
    }
    return [function (raw) { return deepFreeze(parse(raw)); }, freeze, pack, packOutput, describe];
})()`

func (Goja) Execute(ctx context.Context, selected Selected, input Invocation, host HostAPI) (Output, error) {
	return runInvocation(ctx, "goja", selected, input, host, runGoja)
}

// A goja.Exception retains the VM and may execute guest code in Error or
// Unwrap. Resolve it while the invocation deadline still applies, before it
// can be wrapped, logged, or passed to the caller.
type guestErrors struct {
	describe   goja.Callable
	describing bool
}

func (g *guestErrors) snapshot(err error) error {
	ex, ok := err.(*goja.Exception)
	if !ok {
		return err
	}
	g.describing = true
	defer func() { g.describing = false }()
	var b bytes.Buffer
	b.WriteString("JavaScript exception")
	if value, callErr := g.describe(goja.Undefined(), ex.Value()); callErr == nil {
		if message, ok := value.(goja.String); ok && message.Length() != 0 {
			b.WriteString(": ")
			b.WriteString(message.String())
		}
	}
	if stack := ex.Stack(); len(stack) > 0 {
		b.WriteString(" at ")
		stack[0].Write(&b)
	}
	return errors.New(b.String())
}

func runGoja(ctx context.Context, guest guestInvocation) (Output, error) {
	bundle, input, dispatch := guest.bundle, guest.input, guest.dispatch
	vm := goja.New()
	vm.SetMaxCallStackSize(512)
	vm.SetParserOptions(parser.WithDisableSourceMaps)
	stop := context.AfterFunc(ctx, func() { vm.Interrupt(ctx.Err()) })
	defer stop()
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}

	helpers, err := vm.RunString(bridge)
	if err != nil {
		return Output{}, err
	}
	functions := helpers.ToObject(vm)
	parse, _ := goja.AssertFunction(functions.Get("0"))
	freeze, _ := goja.AssertFunction(functions.Get("1"))
	stringify, _ := goja.AssertFunction(functions.Get("2"))
	packOutput, _ := goja.AssertFunction(functions.Get("3"))
	describe, _ := goja.AssertFunction(functions.Get("4"))
	failures := guestErrors{describe: describe}

	asJS := func(value any) (goja.Value, error) {
		data, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		if len(data) > maxJSValue {
			return nil, fmt.Errorf("plugin value exceeds %d bytes", maxJSValue)
		}
		return parse(goja.Undefined(), vm.ToValue(string(data)))
	}

	args := input.Args
	if args == nil {
		args = map[string]any{}
	}
	argsValue, err := asJS(args)
	if err != nil {
		return Output{}, err
	}
	mode, err := asJS(map[string]bool{"check": input.Check, "diff": input.Diff})
	if err != nil {
		return Output{}, err
	}
	api := vm.NewObject()
	if err := api.Set("mode", mode); err != nil {
		return Output{}, err
	}

	// Remember Core failures even if the script catches the JS exception.
	var hostErr error
	hostCalls := 0
	reserveHostCall := func() error {
		if hostCalls >= protocol.MaxHostCalls {
			return errors.New("Goja plugin exceeded the Host call budget")
		}
		hostCalls++
		return nil
	}
	raise := func(err error) {
		err = failures.snapshot(err)
		if hostErr == nil {
			hostErr = err
		}
		panic(vm.NewTypeError("%s", err.Error()))
	}
	call := func(fn func(goja.FunctionCall) (any, error)) func(goja.FunctionCall) goja.Value {
		return func(call goja.FunctionCall) goja.Value {
			// Proxy descriptor traps can execute during exception inspection.
			if failures.describing {
				panic(vm.NewTypeError("Host API unavailable during exception inspection"))
			}
			if hostErr != nil {
				raise(hostErr)
			}
			if err := ctx.Err(); err != nil {
				raise(err)
			}
			if err := reserveHostCall(); err != nil {
				raise(err)
			}
			value, err := fn(call)
			if err != nil {
				raise(err)
			}
			result, err := asJS(value)
			if err != nil {
				raise(err)
			}
			return result
		}
	}
	var commands *goja.Object
	for _, permission := range bundle.Manifest.Permissions {
		switch permission {
		case FactsRead:
			if err := reserveHostCall(); err != nil {
				return Output{}, err
			}
			facts, err := dispatch.callValue(ctx, "host.facts", struct{}{})
			if err != nil {
				return Output{}, err
			}
			value, err := asJS(facts)
			if err != nil {
				return Output{}, err
			}
			if err := api.Set("facts", value); err != nil {
				return Output{}, err
			}
		case ServiceStatusPermission:
			service := vm.NewObject()
			err := service.Set("status", call(func(arg goja.FunctionCall) (any, error) {
				unit, ok := arg.Argument(0).(goja.String)
				if len(arg.Arguments) != 1 || !ok {
					return nil, fmt.Errorf("host.service.status requires one unit string")
				}
				return dispatch.callValue(ctx, "host.service.status", ServiceRequest{Unit: unit.String()})
			}))
			if err != nil {
				return Output{}, err
			}
			frozen, err := freeze(goja.Undefined(), service)
			if err != nil {
				return Output{}, err
			}
			if err := api.Set("service", frozen); err != nil {
				return Output{}, err
			}
		case TextEnsure:
			text := vm.NewObject()
			err := text.Set("ensure", call(func(arg goja.FunctionCall) (any, error) {
				if _, ok := arg.Argument(0).(*goja.Object); len(arg.Arguments) != 1 || !ok {
					return nil, fmt.Errorf("host.text.ensure requires one request object")
				}
				raw, err := stringify(goja.Undefined(), arg.Argument(0))
				if err != nil {
					return nil, err
				}
				data := raw.String()
				if len(data) > maxJSValue {
					return nil, fmt.Errorf("text request exceeds size limit")
				}
				var fields map[string]json.RawMessage
				if err := json.Unmarshal([]byte(data), &fields); err != nil {
					return nil, err
				}
				for _, key := range []string{"root", "path", "content"} {
					if value := fields[key]; len(value) == 0 || value[0] != '"' {
						return nil, fmt.Errorf("text request requires string field %s", key)
					}
				}
				return dispatch.call(ctx, "host.text.ensure", json.RawMessage(data))
			}))
			if err != nil {
				return Output{}, err
			}
			frozen, err := freeze(goja.Undefined(), text)
			if err != nil {
				return Output{}, err
			}
			if err := api.Set("text", frozen); err != nil {
				return Output{}, err
			}
		case HTTPRequest, CommandQuery, CommandChange:
			if permission == HTTPRequest {
				http := vm.NewObject()
				if err := http.Set("request", call(func(arg goja.FunctionCall) (any, error) {
					alias, ok := arg.Argument(0).(goja.String)
					if !ok || len(arg.Arguments) < 1 || len(arg.Arguments) > 3 {
						return nil, fmt.Errorf("host.http.request requires an alias, optional JSON body and options")
					}
					var body json.RawMessage
					if len(arg.Arguments) >= 2 && !goja.IsUndefined(arg.Argument(1)) {
						raw, err := stringify(goja.Undefined(), arg.Argument(1))
						if err != nil {
							return nil, err
						}
						body = json.RawMessage(raw.String())
					}
					if len(arg.Arguments) == 3 {
						options, err := decodeResourceRequest[HTTPRequestOptions](goja.FunctionCall{Arguments: []goja.Value{arg.Argument(2)}}, stringify)
						if err != nil {
							return nil, fmt.Errorf("invalid scoped HTTP options")
						}
						converted := fkplugin.HTTPRequestOptions(options)
						return dispatch.callValue(ctx, "host.http.request", fkplugin.HTTPRequest{Alias: alias.String(), Body: body, Options: &converted})
					}
					return dispatch.callValue(ctx, "host.http.request", fkplugin.HTTPRequest{Alias: alias.String(), Body: body})
				})); err != nil {
					return Output{}, err
				}
				frozen, err := freeze(goja.Undefined(), http)
				if err != nil {
					return Output{}, err
				}
				if err := api.Set("http", frozen); err != nil {
					return Output{}, err
				}
				continue
			}
			if commands == nil {
				commands = vm.NewObject()
			}
			method := strings.TrimPrefix(permission, "cmd.")
			if err := commands.Set(method, call(func(arg goja.FunctionCall) (any, error) {
				profile, ok := arg.Argument(0).(goja.String)
				if len(arg.Arguments) < 1 || len(arg.Arguments) > 2 || !ok {
					return nil, fmt.Errorf("host.cmd.%s requires a profile and optional typed parameters", method)
				}
				if len(arg.Arguments) == 2 {
					params, err := decodeResourceRequest[CommandOptions](goja.FunctionCall{Arguments: []goja.Value{arg.Argument(1)}}, stringify)
					if err != nil {
						return nil, err
					}
					return dispatch.callValue(ctx, "host."+permission, hostCommandParams{Profile: profile.String(), Options: &params})
				}
				return dispatch.callValue(ctx, "host."+permission, hostCommandParams{Profile: profile.String()})
			})); err != nil {
				return Output{}, err
			}
		}
	}
	if commands != nil {
		frozen, err := freeze(goja.Undefined(), commands)
		if err != nil {
			return Output{}, err
		}
		if err := api.Set("cmd", frozen); err != nil {
			return Output{}, err
		}
	}
	if bundle.Manifest.APIVersion == APIVersion15 {
		bind := func(handler gojaHandler) func(goja.FunctionCall) goja.Value { return call(handler) }
		if err := bindResources(ctx, vm, api, dispatch, bind, freeze, stringify); err != nil {
			return Output{}, err
		}
		if err := bindRuntimeSupport(ctx, vm, api, bundle, dispatch, bind, freeze, stringify); err != nil {
			return Output{}, err
		}
	}
	if _, err := freeze(goja.Undefined(), api); err != nil {
		return Output{}, err
	}

	output, err := failures.runScript(ctx, vm, bundle, argsValue, api, packOutput)
	if ctx.Err() != nil {
		return Output{}, ctx.Err()
	}
	if hostErr != nil {
		return Output{}, hostErr
	}
	var stackError *goja.StackOverflowError
	if errors.As(err, &stackError) {
		return Output{}, fmt.Errorf("plugin exceeded JavaScript call stack limit")
	}
	return output, err
}

func (g *guestErrors) runScript(ctx context.Context, vm *goja.Runtime, bundle VerifiedBundle, argsValue, api goja.Value, stringify goja.Callable) (Output, error) {
	script := "(function (module) { 'use strict';\n" + string(bundle.files[bundle.Manifest.Runtime.Entry]) + "\n})"
	ast, err := goja.Parse(bundle.Manifest.Runtime.Entry, script, parser.WithDisableSourceMaps)
	if err != nil {
		return Output{}, fmt.Errorf("parse plugin entry: %w", err)
	}
	compiled, err := goja.CompileAST(ast, true)
	if err != nil {
		return Output{}, fmt.Errorf("compile plugin entry: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	wrapperValue, err := vm.RunProgram(compiled)
	if err != nil {
		return Output{}, &ScriptError{g.snapshot(err)}
	}
	wrapper, ok := goja.AssertFunction(wrapperValue)
	if !ok {
		return Output{}, fmt.Errorf("invalid plugin entry wrapper")
	}
	module := vm.NewObject()
	if err := module.DefineDataProperty("exports", goja.Undefined(), goja.FLAG_TRUE, goja.FLAG_FALSE, goja.FLAG_TRUE); err != nil {
		return Output{}, err
	}
	if _, err := wrapper(goja.Undefined(), module); err != nil {
		return Output{}, &ScriptError{g.snapshot(err)}
	}
	entry, _ := goja.AssertFunction(module.Get("exports"))
	if entry == nil {
		return Output{}, fmt.Errorf("plugin entry must export a function as module.exports")
	}
	raw, err := entry(goja.Undefined(), api, argsValue)
	if err != nil {
		return Output{}, &ScriptError{g.snapshot(err)}
	}
	serialized, err := stringify(goja.Undefined(), raw)
	if err != nil {
		return Output{}, fmt.Errorf("invalid plugin output: %w", g.snapshot(err))
	}
	value := serialized.String()
	if len(value) == 0 || value[0] != '{' {
		return Output{}, fmt.Errorf("plugin must return an output object")
	}
	var output Output
	if err := readJSON(strings.NewReader(value), &output); err != nil {
		return Output{}, fmt.Errorf("invalid plugin output: %w", err)
	}
	for _, key := range []string{"status", "msg", "diff"} {
		if _, ok := output.Data[key]; ok {
			return Output{}, fmt.Errorf("plugin output data uses reserved key %q", key)
		}
	}
	if _, ok := output.Data["host_operations"]; ok && bundle.Manifest.APIVersion == APIVersion15 {
		return Output{}, fmt.Errorf("plugin output data uses reserved key host_operations")
	}
	return output, nil
}

func inJSONDomain(value any) (any, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if len(raw) > maxJSValue {
		return nil, fmt.Errorf("plugin argument data exceeds %d bytes", maxJSValue)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var normalized any
	if err := decoder.Decode(&normalized); err != nil {
		return nil, err
	}
	if err := verifyNumbers(normalized, 0); err != nil {
		return nil, err
	}
	return normalized, nil
}

func verifyNumbers(value any, depth int) error {
	if depth > 64 {
		return fmt.Errorf("plugin arguments exceed maximum nesting")
	}
	switch v := value.(type) {
	case json.Number:
		f, err := strconv.ParseFloat(v.String(), 64)
		if err != nil || (math.Trunc(f) == f && math.Abs(f) > (1<<53)-1) {
			return fmt.Errorf("number exceeds JavaScript safe range")
		}
	case map[string]any:
		for key, item := range v {
			if err := verifyNumbers(item, depth+1); err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
		}
	case []any:
		for i, item := range v {
			if err := verifyNumbers(item, depth+1); err != nil {
				return fmt.Errorf("[%d]: %w", i, err)
			}
		}
	}
	return nil
}
