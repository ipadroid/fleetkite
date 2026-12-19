package extension

import (
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v5"
)

func compileDraftTestBundle(t *testing.T, schema map[string]any) VerifiedBundle {
	t.Helper()
	compiled, err := compileSchema(schema)
	if err != nil {
		t.Fatalf("compileSchema: %v", err)
	}
	return VerifiedBundle{
		Manifest: Manifest{ArgsSchema: schema},
		schema:   compiled,
	}
}

func assertNoSchemaURL(t *testing.T, issues []PluginDraftIssue, err error) {
	t.Helper()
	if err != nil && strings.Contains(err.Error(), "fleetkite.invalid") {
		t.Fatalf("error leaked schema URL: %v", err)
	}
	for _, issue := range issues {
		if strings.Contains(issue.Message, "fleetkite.invalid") || strings.Contains(issue.Path, "fleetkite.invalid") {
			t.Fatalf("issue leaked schema URL: %+v", issue)
		}
	}
}

func TestValidateDraftChecksPatternPropertiesWithTemplateSibling(t *testing.T) {
	bundle := compileDraftTestBundle(t, map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []any{"name"},
		"properties": map[string]any{
			"name": map[string]any{"type": "string"},
		},
		"patternProperties": map[string]any{
			"^count_": map[string]any{"type": "integer"},
		},
	})

	args := map[string]any{
		"name":    "{{ app }}",
		"count_a": "oops",
	}
	err := bundle.ValidateDraft(args)
	if err == nil {
		t.Fatal("expected draft validation to reject invalid patternProperties value")
	}
	issues := bundle.DraftIssues(args)
	assertNoSchemaURL(t, issues, err)
	if len(issues) != 1 || issues[0].Path != "/count_a" || !strings.Contains(issues[0].Message, "expected integer") {
		t.Fatalf("unexpected draft issues: %+v (err=%v)", issues, err)
	}

	// 模板值匹配 patternProperties 时延迟到执行期校验。
	deferred := map[string]any{
		"name":    "{{ app }}",
		"count_a": "{{ count }}",
	}
	if err := bundle.ValidateDraft(deferred); err != nil {
		t.Fatalf("expected valid deferred template to pass draft validation, got %v", err)
	}
	// 执行期仍完整校验，拒绝未渲染的模板字符串。
	if err := bundle.Validate(deferred); err == nil {
		t.Fatal("expected runtime Validate to reject template string for integer field")
	}
}

func TestValidateDraftChecksAllMatchingPatternsAndPropertyOverlap(t *testing.T) {
	bundle := compileDraftTestBundle(t, map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"name":          map[string]any{"type": "string"},
			"count_special": map[string]any{"minimum": 10},
		},
		"patternProperties": map[string]any{
			"^count_": map[string]any{"type": "integer"},
			"_even$":  map[string]any{"multipleOf": 2},
		},
	})

	// 满足 ^count_（integer），但违反 _even$（multipleOf: 2）。
	odd := map[string]any{
		"name":       "{{ app }}",
		"count_even": 3,
	}
	issues := bundle.DraftIssues(odd)
	assertNoSchemaURL(t, issues, bundle.ValidateDraft(odd))
	if len(issues) != 1 || issues[0].Path != "/count_even" || !strings.Contains(issues[0].Message, "multipleOf") {
		t.Fatalf("expected multipleOf failure from second pattern, got %+v", issues)
	}

	// 同时匹配 properties 与 patternProperties，违反 properties 的 minimum。
	small := map[string]any{
		"name":          "{{ app }}",
		"count_special": 4,
	}
	issues = bundle.DraftIssues(small)
	assertNoSchemaURL(t, issues, bundle.ValidateDraft(small))
	if len(issues) != 1 || issues[0].Path != "/count_special" || !strings.Contains(issues[0].Message, ">=") {
		t.Fatalf("expected minimum failure from overlapping property schema, got %+v", issues)
	}

	// 全部匹配约束均满足时通过。
	valid := map[string]any{
		"name":          "{{ app }}",
		"count_even":    4,
		"count_special": 12,
	}
	if err := bundle.ValidateDraft(valid); err != nil {
		t.Fatalf("expected valid args to pass draft validation, got %v", err)
	}
}

func TestValidateDraftChecksNestedObjectsAndArrays(t *testing.T) {
	bundle := compileDraftTestBundle(t, map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"service": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []any{"host", "port"},
				"properties": map[string]any{
					"host": map[string]any{"type": "string"},
					"port": map[string]any{"type": "integer", "minimum": 1, "maximum": 65535},
				},
			},
			"tags": map[string]any{
				"type":        "array",
				"uniqueItems": true,
				"items":       map[string]any{"type": "string"},
			},
		},
	})

	badNested := map[string]any{
		"service": map[string]any{
			"host": "{{ host }}",
			"port": "not-a-port",
		},
		"tags": []any{"{{ tag }}", "dup", "dup"},
	}
	issues := bundle.DraftIssues(badNested)
	assertNoSchemaURL(t, issues, bundle.ValidateDraft(badNested))
	if len(issues) < 2 {
		t.Fatalf("expected issues for both /service/port and /tags, got %+v", issues)
	}
	paths := map[string]bool{}
	for _, issue := range issues {
		paths[issue.Path] = true
	}
	if !paths["/service/port"] || !paths["/tags"] {
		t.Fatalf("expected /service/port and /tags issues, got %+v", issues)
	}

	// 无已知重复元素的 uniqueItems 数组含模板时延迟放行。
	deferred := map[string]any{
		"service": map[string]any{
			"host": "{{ host }}",
			"port": "{{ port }}",
		},
		"tags": []any{"{{ tag }}", "a", "b"},
	}
	if err := bundle.ValidateDraft(deferred); err != nil {
		t.Fatalf("expected deferred nested args to pass draft validation, got %v", err)
	}
}

func TestValidateDraftRequiredUnknownAndTemplateKeys(t *testing.T) {
	bundle := compileDraftTestBundle(t, map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []any{"name", "mode"},
		"properties": map[string]any{
			"name": map[string]any{"type": "string"},
			"mode": map[string]any{"type": "string", "enum": []any{"fast", "safe"}},
		},
	})

	// 缺少 required 字段。
	missing := map[string]any{"name": "{{ app }}"}
	issues := bundle.DraftIssues(missing)
	assertNoSchemaURL(t, issues, bundle.ValidateDraft(missing))
	if len(issues) != 1 || !strings.Contains(issues[0].Message, "mode") {
		t.Fatalf("expected missing required mode, got %+v", issues)
	}

	// 未知字段。
	unknown := map[string]any{"name": "{{ app }}", "mode": "fast", "extra": 1}
	issues = bundle.DraftIssues(unknown)
	assertNoSchemaURL(t, issues, bundle.ValidateDraft(unknown))
	if len(issues) != 1 || issues[0].Path != "/extra" {
		t.Fatalf("expected unknown argument /extra, got %+v", issues)
	}

	// 含模板键时不误拒可能由模板键提供的必填字段。
	templateKey := map[string]any{"name": "{{ app }}", "{{ dynamic_key }}": "fast"}
	if err := bundle.ValidateDraft(templateKey); err != nil {
		t.Fatalf("expected template key to defer required/unknown check, got %v", err)
	}
}

func TestValidateDraftCompoundKeywords(t *testing.T) {
	t.Run("allOf", func(t *testing.T) {
		bundle := compileDraftTestBundle(t, map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"name":  map[string]any{"type": "string"},
				"count": map[string]any{"type": "integer"},
			},
			"allOf": []any{
				map[string]any{"required": []any{"name"}},
				map[string]any{"properties": map[string]any{"count": map[string]any{"minimum": 5}}},
			},
		})
		if err := bundle.ValidateDraft(map[string]any{"name": "{{ n }}", "count": 2}); err == nil {
			t.Fatal("expected allOf minimum violation to fail")
		}
		if err := bundle.ValidateDraft(map[string]any{"name": "{{ n }}", "count": "{{ c }}"}); err != nil {
			t.Fatalf("expected deferred allOf to pass, got %v", err)
		}
	})

	t.Run("anyOf", func(t *testing.T) {
		bundle := compileDraftTestBundle(t, map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"kind": map[string]any{"type": "string"},
				"x":    map[string]any{"type": "integer"},
				"y":    map[string]any{"type": "string"},
			},
			"anyOf": []any{
				map[string]any{
					"properties": map[string]any{"kind": map[string]any{"const": "a"}},
					"required":   []any{"kind", "x"},
				},
				map[string]any{
					"properties": map[string]any{"kind": map[string]any{"const": "b"}},
					"required":   []any{"kind", "y"},
				},
			},
		})
		// 一个分支未定，不应误拒。
		if err := bundle.ValidateDraft(map[string]any{"kind": "{{ k }}", "x": 1}); err != nil {
			t.Fatalf("expected indeterminate anyOf to pass, got %v", err)
		}
		// 两个分支都确定失败。
		if err := bundle.ValidateDraft(map[string]any{"kind": "a", "y": "{{ y }}"}); err == nil {
			t.Fatal("expected anyOf with all failing branches to fail")
		}
	})

	t.Run("oneOf", func(t *testing.T) {
		bundle := compileDraftTestBundle(t, map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"a":    map[string]any{"type": "string"},
				"b":    map[string]any{"type": "string"},
				"note": map[string]any{"type": "string"},
			},
			"oneOf": []any{
				map[string]any{"required": []any{"a"}},
				map[string]any{"required": []any{"b"}},
			},
		})
		// 两个分支均确定满足，oneOf 必然失败。
		if err := bundle.ValidateDraft(map[string]any{"a": "{{ a }}", "b": "val"}); err == nil {
			t.Fatal("expected oneOf with two satisfied branches to fail")
		}
		// 无分支满足。
		if err := bundle.ValidateDraft(map[string]any{"note": "{{ note }}"}); err == nil {
			t.Fatal("expected oneOf with zero satisfied branches to fail")
		}
		// 恰好一个分支满足。
		if err := bundle.ValidateDraft(map[string]any{"a": "{{ a }}"}); err != nil {
			t.Fatalf("expected valid oneOf to pass, got %v", err)
		}
	})

	t.Run("ifThenElse", func(t *testing.T) {
		bundle := compileDraftTestBundle(t, map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"mode":  map[string]any{"type": "string"},
				"token": map[string]any{"type": "string"},
				"user":  map[string]any{"type": "string"},
			},
			"if": map[string]any{
				"properties": map[string]any{"mode": map[string]any{"const": "token"}},
				"required":   []any{"mode"},
			},
			"then": map[string]any{"required": []any{"token"}},
			"else": map[string]any{"required": []any{"user"}},
		})
		// 条件确定为真，缺少 token。
		if err := bundle.ValidateDraft(map[string]any{"mode": "token", "user": "{{ u }}"}); err == nil {
			t.Fatal("expected then branch required violation")
		}
		// 条件确定为假，缺少 user。
		if err := bundle.ValidateDraft(map[string]any{"mode": "basic", "token": "{{ t }}"}); err == nil {
			t.Fatal("expected else branch required violation")
		}
		// 条件未定，且至少一个分支可能成立（提供了 token），延迟求值。
		if err := bundle.ValidateDraft(map[string]any{"mode": "{{ m }}", "token": "abc"}); err != nil {
			t.Fatalf("expected indeterminate if branch to defer, got %v", err)
		}
		// 条件未定，但两个分支都确定失败（token 与 user 都缺失），应拒绝。
		if err := bundle.ValidateDraft(map[string]any{"mode": "{{ m }}"}); err == nil {
			t.Fatal("expected failure when neither then nor else branch can succeed")
		}
	})

	t.Run("notAndBothIfBranchesFail", func(t *testing.T) {
		bundle := compileDraftTestBundle(t, map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"flag":   map[string]any{"type": "string"},
				"always": map[string]any{"type": "string"},
				"secret": map[string]any{"type": "string"},
			},
			"if": map[string]any{
				"properties": map[string]any{"flag": map[string]any{"const": "on"}},
				"required":   []any{"flag"},
			},
			"then": map[string]any{"required": []any{"always"}},
			"else": map[string]any{"required": []any{"always"}},
			"not":  map[string]any{"required": []any{"secret"}},
		})
		// 条件未定但 then/else 都确定缺少 always。
		if err := bundle.ValidateDraft(map[string]any{"flag": "{{ f }}"}); err == nil {
			t.Fatal("expected failure when both then and else branches are deterministically invalid")
		}
		// not 确定命中。
		if err := bundle.ValidateDraft(map[string]any{"flag": "{{ f }}", "always": "ok", "secret": "x"}); err == nil {
			t.Fatal("expected not branch violation to fail")
		}
		// 满足全部约束。
		if err := bundle.ValidateDraft(map[string]any{"flag": "{{ f }}", "always": "ok"}); err != nil {
			t.Fatalf("expected valid draft to pass, got %v", err)
		}
	})
}

func TestValidateDraftGuardsCircularReferences(t *testing.T) {
	bundle := compileDraftTestBundle(t, map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"definitions": map[string]any{
			"node": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"name":  map[string]any{"type": "string"},
					"count": map[string]any{"type": "integer"},
					"next":  map[string]any{"$ref": "#/definitions/node"},
				},
			},
		},
		"properties": map[string]any{
			"root": map[string]any{"$ref": "#/definitions/node"},
		},
	})

	// 嵌套递归 $ref 节点仍应检出确定错误。
	args := map[string]any{
		"root": map[string]any{
			"name": "{{ app }}",
			"next": map[string]any{
				"count": "oops",
			},
		},
	}
	issues := bundle.DraftIssues(args)
	assertNoSchemaURL(t, issues, bundle.ValidateDraft(args))
	if len(issues) != 1 || issues[0].Path != "/root/next/count" {
		t.Fatalf("expected nested recursive node error at /root/next/count, got %+v", issues)
	}

	// 同路径自引用（即使运行时拿到带环 schema 图）也不应无限递归或 panic。
	cyclic := *bundle.schema
	cyclic.AllOf = []*jsonschema.Schema{&cyclic}
	cyclicBundle := VerifiedBundle{schema: &cyclic}
	if err := cyclicBundle.ValidateDraft(map[string]any{"root": map[string]any{"name": "{{ app }}"}}); err != nil {
		t.Fatalf("expected cyclic schema to defer safely without recursing infinitely, got %v", err)
	}
}

func TestValidateDraftPreservesNumberRangeAndEdgeCases(t *testing.T) {
	bundle := compileDraftTestBundle(t, map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"name":   map[string]any{"type": "string"},
			"serial": map[string]any{"type": "integer"},
		},
	})

	// 即使其他字段含模板，超出 JS 安全范围的整数也必须报错。
	if err := bundle.ValidateDraft(map[string]any{
		"name":   "{{ app }}",
		"serial": int64(9007199254740993),
	}); err == nil {
		t.Fatal("expected unsafe integer to fail draft validation")
	}

	// nil args 在无 required 时合法。
	if err := bundle.ValidateDraft(nil); err != nil {
		t.Fatalf("expected nil args to pass optional object schema, got %v", err)
	}

	// 缺少 schema 时仍报错。
	if err := (VerifiedBundle{}).ValidateDraft(map[string]any{"name": "{{ app }}"}); err == nil {
		t.Fatal("expected missing schema to fail")
	}
}
