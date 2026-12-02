package util

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"text/template/parse"

	"gopkg.in/yaml.v3"
)

func RenderGoTemplate(source string, data map[string]any, delimiters []string) (string, error) {
	return renderGoTemplate(source, data, delimiters, false)
}

func RenderPluginGoTemplate(source string, data map[string]any, delimiters []string) (string, error) {
	if len(delimiters) != 0 && (len(delimiters) != 2 || delimiters[0] == "" || delimiters[1] == "" || delimiters[0] == delimiters[1] || len(delimiters[0])+len(delimiters[1]) > 32) {
		return "", fmt.Errorf("invalid plugin template delimiters")
	}
	return renderGoTemplate(source, data, delimiters, true)
}

func renderGoTemplate(source string, data map[string]any, delimiters []string, restricted bool) (string, error) {
	funcs := template.FuncMap{
		"upper": strings.ToUpper, "lower": strings.ToLower, "trim": strings.TrimSpace,
		"quote": strconv.Quote, "basename": path.Base,
		"dirname": path.Dir,
		"replace": func(old, new, value string) string { return strings.ReplaceAll(value, old, new) },
		"split":   func(separator, value string) []string { return strings.Split(value, separator) },
		"join": func(separator string, items any) (string, error) {
			values := reflect.ValueOf(items)
			if !values.IsValid() || (values.Kind() != reflect.Array && values.Kind() != reflect.Slice) {
				return "", fmt.Errorf("join requires a list")
			}
			parts := make([]string, values.Len())
			for i := range parts {
				parts[i] = fmt.Sprint(values.Index(i).Interface())
			}
			return strings.Join(parts, separator), nil
		},
		"default": func(fallback, value any) any {
			if truth, _ := template.IsTrue(value); !truth {
				return fallback
			}
			return value
		},
		"indent": func(spaces int, value string) (string, error) {
			if spaces < 0 || spaces > 256 {
				return "", fmt.Errorf("indent must be between 0 and 256")
			}
			prefix := strings.Repeat(" ", spaces)
			return prefix + strings.ReplaceAll(value, "\n", "\n"+prefix), nil
		},
		"toJson": func(value any) (string, error) { data, err := json.Marshal(value); return string(data), err },
		"toYaml": func(value any) (string, error) { data, err := yaml.Marshal(value); return string(data), err },
	}
	tmpl := template.New("fleetkite").Funcs(funcs).Option("missingkey=error")
	if len(delimiters) == 2 {
		tmpl.Delims(delimiters[0], delimiters[1])
	}
	tmpl, err := tmpl.Parse(source)
	if err != nil {
		return "", fmt.Errorf("parse Go template: %w", err)
	}
	limit := 32 << 20
	if restricted {
		if len(tmpl.Templates()) != 1 {
			return "", fmt.Errorf("plugin template definitions are unsupported")
		}
		if err := checkPluginTemplate(tmpl.Tree.Root, 0, false); err != nil {
			return "", err
		}
		limit = 256 << 10
	}
	out := &templateOutput{limit: limit}
	if err := tmpl.Execute(out, data); err != nil {
		return "", fmt.Errorf("execute Go template: %w", err)
	}
	return out.String(), nil
}

type templateOutput struct {
	bytes.Buffer
	limit int
}

func (out *templateOutput) Write(data []byte) (int, error) {
	if len(data) > out.limit-out.Len() {
		return 0, fmt.Errorf("rendered template exceeds %d bytes", out.limit)
	}
	return out.Buffer.Write(data)
}

// Restrict untrusted renders to acyclic, single-level iteration and bounded
// string helpers. The caller has already bounded and copied all JSON data.
func checkPluginTemplate(node parse.Node, depth int, iterating bool) error {
	if depth > 24 {
		return fmt.Errorf("plugin template is too deeply nested")
	}
	check := func(next parse.Node, loop bool) error { return checkPluginTemplate(next, depth+1, loop) }
	var children []parse.Node
	switch n := node.(type) {
	case *parse.ListNode:
		if n == nil {
			return nil
		}
		children = n.Nodes
	case *parse.TemplateNode:
		return fmt.Errorf("plugin template invocations are unsupported")
	case *parse.RangeNode:
		if iterating || len(n.Pipe.Cmds) != 1 || len(n.Pipe.Cmds[0].Args) != 1 {
			return fmt.Errorf("plugin template range requires one collection without nested ranges")
		}
		switch n.Pipe.Cmds[0].Args[0].(type) {
		case *parse.DotNode, *parse.FieldNode, *parse.VariableNode:
		default:
			return fmt.Errorf("plugin template range requires a JSON collection")
		}
		return check(&n.BranchNode, true)
	case *parse.IfNode:
		return check(&n.BranchNode, iterating)
	case *parse.WithNode:
		return check(&n.BranchNode, iterating)
	case *parse.BranchNode:
		children = []parse.Node{n.Pipe, n.List, n.ElseList}
	case *parse.ActionNode:
		if len(n.Pipe.Decl) > 0 {
			return fmt.Errorf("plugin template variable actions are unsupported")
		}
		children = []parse.Node{n.Pipe}
	case *parse.PipeNode:
		for _, command := range n.Cmds {
			children = append(children, command)
		}
	case *parse.CommandNode:
		children = n.Args
	case *parse.ChainNode:
		children = []parse.Node{n.Node}
	case *parse.IdentifierNode:
		if !slices.Contains([]string{"upper", "lower", "trim", "basename", "dirname", "default", "and", "or", "not", "eq", "ne", "lt", "le", "gt", "ge", "index", "len"}, n.Ident) {
			return fmt.Errorf("unsupported plugin template function %q", n.Ident)
		}
	}
	for _, child := range children {
		if err := check(child, iterating); err != nil {
			return err
		}
	}
	return nil
}
