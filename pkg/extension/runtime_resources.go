package extension

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/dop251/goja"
)

func decodeResourceRequest[T any](call goja.FunctionCall, pack goja.Callable) (T, error) {
	var request T
	if _, ok := call.Argument(0).(*goja.Object); len(call.Arguments) != 1 || !ok {
		return request, fmt.Errorf("expected one request object")
	}
	raw, err := pack(goja.Undefined(), call.Argument(0))
	if err != nil {
		return request, err
	}
	if !strings.HasPrefix(raw.String(), "{") {
		return request, fmt.Errorf("expected a JSON request object")
	}
	return request, readJSON(strings.NewReader(raw.String()), &request)
}

func bindResources(ctx context.Context, vm *goja.Runtime, api *goja.Object, dispatch hostDispatcher, bind gojaBind, freeze, pack goja.Callable) error {
	groups := make(map[string]*goja.Object)
	for _, full := range dispatch.names() {
		group, method, _ := strings.Cut(strings.TrimPrefix(full, "host."), ".")
		switch group {
		case "fs", "net", "pkg", "artifact", "archive":
		case "service":
			if method != "ensure" {
				continue
			}
		default:
			continue
		}
		target := groups[group]
		if target == nil {
			target = vm.NewObject()
			if group == "service" {
				if existing, ok := api.Get(group).(*goja.Object); ok {
					if err := target.Set("status", existing.Get("status")); err != nil {
						return err
					}
				}
			}
			groups[group] = target
		}
		handler := func(call goja.FunctionCall) (any, error) {
			switch group {
			case "net", "artifact", "pkg":
				args, err := stringArgs(call, 1)
				if err != nil {
					return nil, err
				}
				if group == "pkg" {
					return dispatch.callValue(ctx, full, nameParam{Name: args[0]})
				}
				return dispatch.callValue(ctx, full, aliasParam{Alias: args[0]})
			default:
				if _, ok := call.Argument(0).(*goja.Object); len(call.Arguments) != 1 || !ok {
					return nil, fmt.Errorf("expected one request object")
				}
				raw, err := pack(goja.Undefined(), call.Argument(0))
				if err != nil {
					return nil, err
				}
				return dispatch.call(ctx, full, json.RawMessage(raw.String()))
			}
		}
		if err := target.Set(method, bind(handler)); err != nil {
			return err
		}
	}
	for group, target := range groups {
		if _, err := freeze(goja.Undefined(), target); err != nil {
			return err
		}
		if err := api.Set(group, target); err != nil {
			return err
		}
	}
	return nil
}

func hasResourceCapabilities(permissions []string) bool {
	for _, entry := range permissions {
		switch entry {
		case FSRead, FSManage, ServiceEnsure, NetProbe, PackageQuery, PackageEnsure, ArtifactFetch, ArchiveExtract:
			return true
		}
	}
	return false
}
