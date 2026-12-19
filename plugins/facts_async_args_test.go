package plugins

import (
	"context"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

var (
	_ plugin.RenderedValidator = (*AsyncStatusPlugin)(nil)
	_ plugin.RenderedValidator = (*SetFactPlugin)(nil)
	_ plugin.RenderedValidator = (*SetupPlugin)(nil)
)

func TestAsyncStatusArgsValidation(t *testing.T) {
	p := &AsyncStatusPlugin{}
	const validJID = "fleetkite_async_1700000000000000123"
	const secret = "ASYNC_SECRET_MARKER_12345"

	t.Run("validate allows template and valid jid", func(t *testing.T) {
		for _, args := range []map[string]any{
			{"jid": validJID},
			{"jid": "{{ job.fleetkite_job_id }}"},
			{"jid": "fleetkite_async_{{ ts }}"},
		} {
			if err := p.Validate(args); err != nil {
				t.Fatalf("Validate(%v) unexpected error: %v", args, err)
			}
		}
	})

	t.Run("validate rendered accepts only strict jid", func(t *testing.T) {
		if err := p.ValidateRendered(map[string]any{"jid": validJID}); err != nil {
			t.Fatalf("ValidateRendered valid jid failed: %v", err)
		}
		for _, tc := range []struct {
			name      string
			args      map[string]any
			forbidden string
		}{
			{"missing", map[string]any{}, ""},
			{"empty", map[string]any{"jid": ""}, ""},
			{"non-string", map[string]any{"jid": 12345}, "12345"},
			{"unresolved template", map[string]any{"jid": "{{ " + secret + " }}"}, secret},
			{"partial template", map[string]any{"jid": "fleetkite_async_{{ " + secret + " }}"}, secret},
			{"path traversal", map[string]any{"jid": "../" + secret}, secret},
			{"trailing newline", map[string]any{"jid": validJID + "\n"}, validJID},
			{"non-ascii digits", map[string]any{"jid": "fleetkite_async_١٢٣"}, "١٢٣"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				err := p.ValidateRendered(tc.args)
				if err == nil {
					t.Fatalf("ValidateRendered(%v) expected error", tc.args)
				}
				if tc.forbidden != "" && strings.Contains(err.Error(), tc.forbidden) {
					t.Fatalf("ValidateRendered error leaked value %q: %v", tc.forbidden, err)
				}
			})
		}
	})

	t.Run("direct execute renders template and skips ssh on invalid jid", func(t *testing.T) {
		vs := plugin.NewVariableStore()
		vs.Set("good_jid", validJID)
		vs.Set("bad_jid", "fleetkite_async_123;"+secret)
		ctx := context.WithValue(context.Background(), plugin.ContextKeyVars, vs)

		// 非法或渲染后非法时零 I/O 且不回显值。
		for _, tc := range []struct {
			name      string
			args      map[string]any
			forbidden string
		}{
			{"missing", map[string]any{}, ""},
			{"empty", map[string]any{"jid": ""}, ""},
			{"non-string", map[string]any{"jid": secret + "_nope"}, secret},
			{"unresolved", map[string]any{"jid": "{{ missing_" + secret + " }}"}, secret},
			{"rendered invalid", map[string]any{"jid": "{{ bad_jid }}"}, secret},
		} {
			t.Run(tc.name, func(t *testing.T) {
				conn, recorded := newMockSSHServer(t, func(cmd string) (string, string, int) {
					return "", "", 0
				})
				res, err := p.Execute(ctx, conn, tc.args)
				if err == nil || res.Status != plugin.StatusFailed {
					t.Fatalf("Execute(%v) expected failure, got res=%+v err=%v", tc.args, res, err)
				}
				if tc.forbidden != "" && strings.Contains(err.Error(), tc.forbidden) {
					t.Fatalf("Execute error leaked value %q: %v", tc.forbidden, err)
				}
				if len(*recorded) != 0 {
					t.Fatalf("Execute sent unexpected SSH commands: %v", *recorded)
				}
			})
		}

		// 合法模板在直接 Execute 中仍可渲染并查询远端。
		conn, recorded := newMockSSHServer(t, func(cmd string) (string, string, int) {
			return "running\n", "", 0
		})
		res, err := p.Execute(ctx, conn, map[string]any{"jid": "{{ good_jid }}"})
		if err != nil || res.Status != plugin.StatusOk {
			t.Fatalf("Execute valid template failed: res=%+v err=%v", res, err)
		}
		if res.Data["fleetkite_job_id"] != validJID || res.Data["finished"] != false {
			t.Fatalf("unexpected Execute data: %+v", res.Data)
		}
		if len(*recorded) != 1 {
			t.Fatalf("expected 1 SSH probe command, got %d", len(*recorded))
		}
	})
}

func TestSetFactArgsValidation(t *testing.T) {
	p := &SetFactPlugin{}
	const secret = "SET_FACT_SECRET_98765"

	t.Run("validate allows cacheable template and custom keys", func(t *testing.T) {
		for _, args := range []map[string]any{
			{"custom_key": "value"},
			{"custom_key": "{{ src }}", "cacheable": true},
			{"custom_key": "value", "cacheable": "yes"},
			{"custom_key": "value", "cacheable": "{{ is_cacheable }}"},
		} {
			if err := p.Validate(args); err != nil {
				t.Fatalf("Validate(%v) unexpected error: %v", args, err)
			}
		}
	})

	t.Run("rejects missing writable keys and invalid cacheable without echo or writes", func(t *testing.T) {
		cases := []struct {
			name        string
			args        map[string]any
			allowStatic bool
			forbidden   string
		}{
			{"nil args", nil, false, ""},
			{"empty args", map[string]any{}, false, ""},
			{"only cacheable true", map[string]any{"cacheable": true}, false, ""},
			{"only cacheable false", map[string]any{"cacheable": false}, false, ""},
			{"only cacheable nil", map[string]any{"cacheable": nil}, false, ""},
			{"only become keys", map[string]any{"_become_enabled": true, "_become_user": "root"}, false, ""},
			{"cacheable and become only", map[string]any{"cacheable": true, "_become_enabled": true}, false, ""},
			{"cacheable invalid string", map[string]any{"k": "v", "cacheable": secret}, false, secret},
			{"cacheable int", map[string]any{"k": "v", "cacheable": 123}, false, "123"},
			{"cacheable nil with key", map[string]any{"k": "v", "cacheable": nil}, false, ""},
			{"cacheable template", map[string]any{"k": "v", "cacheable": "{{ " + secret + " }}"}, true, secret},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if tc.allowStatic {
					if err := p.Validate(tc.args); err != nil {
						t.Fatalf("Validate(%v) expected nil for template, got %v", tc.args, err)
					}
				} else {
					err := p.Validate(tc.args)
					if err == nil {
						t.Fatalf("Validate(%v) expected error", tc.args)
					}
					if tc.forbidden != "" && strings.Contains(err.Error(), tc.forbidden) {
						t.Fatalf("Validate error leaked value %q: %v", tc.forbidden, err)
					}
				}

				err := p.ValidateRendered(tc.args)
				if err == nil {
					t.Fatalf("ValidateRendered(%v) expected error", tc.args)
				}
				if tc.forbidden != "" && strings.Contains(err.Error(), tc.forbidden) {
					t.Fatalf("ValidateRendered error leaked value %q: %v", tc.forbidden, err)
				}

				vs := plugin.NewVariableStore()
				vs.Set("existing", "keep")
				ctx := context.WithValue(context.Background(), plugin.ContextKeyVars, vs)
				res, execErr := p.Execute(ctx, nil, tc.args)
				if execErr == nil || res.Status != plugin.StatusFailed {
					t.Fatalf("Execute(%v) expected failure, got res=%+v err=%v", tc.args, res, execErr)
				}
				if tc.forbidden != "" && strings.Contains(execErr.Error(), tc.forbidden) {
					t.Fatalf("Execute error leaked value %q: %v", tc.forbidden, execErr)
				}
				all := vs.GetAll()
				if len(all) != 1 || all["existing"] != "keep" {
					t.Fatalf("Execute mutated VariableStore on invalid args: %+v", all)
				}
			})
		}
	})

	t.Run("valid execute preserves template, custom keys, cacheable, and skips become", func(t *testing.T) {
		vs := plugin.NewVariableStore()
		vs.Set("env", "prod")
		ctx := context.WithValue(context.Background(), plugin.ContextKeyVars, vs)

		args := map[string]any{
			"app_env":          "{{ env }}",
			"custom_biz_field": "ok",
			"cacheable":        "yes",
			"_become_enabled":  true,
			"_become_user":     "ops",
		}
		if err := p.ValidateRendered(args); err != nil {
			t.Fatalf("ValidateRendered unexpected error: %v", err)
		}
		res, err := p.Execute(ctx, nil, args)
		if err != nil || res.Status != plugin.StatusChanged {
			t.Fatalf("Execute failed: res=%+v err=%v", res, err)
		}
		if res.Data["cacheable"] != true {
			t.Fatalf("expected cacheable=true, got %#v", res.Data["cacheable"])
		}
		if vs.Get("app_env") != "prod" || vs.Get("custom_biz_field") != "ok" {
			t.Fatalf("expected facts written, got app_env=%#v custom_biz_field=%#v", vs.Get("app_env"), vs.Get("custom_biz_field"))
		}
		all := vs.GetAll()
		if _, exists := all["_become_enabled"]; exists {
			t.Fatalf("expected _become_enabled skipped, got %#v", all)
		}
		if _, exists := all["_become_user"]; exists {
			t.Fatalf("expected _become_user skipped, got %#v", all)
		}
	})
}

func TestSetupArgsValidation(t *testing.T) {
	p := &SetupPlugin{}
	const secret = "SETUP_SECRET_VALUE_4242"

	internalArgs := map[string]any{
		"_become_enabled":  true,
		"_become_method":   "sudo",
		"_become_user":     "root",
		"_become_password": secret,
	}

	t.Run("accepts empty and executor internal become args", func(t *testing.T) {
		for _, args := range []map[string]any{nil, {}, internalArgs} {
			if err := p.Validate(args); err != nil {
				t.Fatalf("Validate(%v) unexpected error: %v", args, err)
			}
			if err := p.ValidateRendered(args); err != nil {
				t.Fatalf("ValidateRendered(%v) unexpected error: %v", args, err)
			}
		}

		conn, recorded := newMockSSHServer(t, func(cmd string) (string, string, int) {
			if cmd == "cat /etc/os-release" {
				return "ID=ubuntu\n", "", 0
			}
			return "", "", 1
		})
		vs := plugin.NewVariableStore()
		ctx := context.WithValue(context.Background(), plugin.ContextKeyVars, vs)
		res, err := p.Execute(ctx, conn, internalArgs)
		if err != nil || res.Status != plugin.StatusOk {
			t.Fatalf("Execute with internal become args failed: res=%+v err=%v", res, err)
		}
		if vs.Get("fleetkite_id") != "ubuntu" || len(*recorded) == 0 {
			t.Fatalf("expected facts collected, got id=%#v cmds=%d", vs.Get("fleetkite_id"), len(*recorded))
		}
	})

	t.Run("rejects extra user args without echo, io, or variable writes", func(t *testing.T) {
		cases := []map[string]any{
			{"gather_subset": secret},
			{"filter": secret},
			{"_custom": secret},
			{"_become_enabled": true, "extra": secret},
		}
		for _, args := range cases {
			for _, check := range []struct {
				name string
				err  error
			}{
				{"Validate", p.Validate(args)},
				{"ValidateRendered", p.ValidateRendered(args)},
			} {
				if check.err == nil {
					t.Fatalf("%s(%v) expected error", check.name, args)
				}
				if strings.Contains(check.err.Error(), secret) {
					t.Fatalf("%s error leaked value %q: %v", check.name, secret, check.err)
				}
			}

			conn, recorded := newMockSSHServer(t, func(cmd string) (string, string, int) {
				return "ID=ubuntu\n", "", 0
			})
			vs := plugin.NewVariableStore()
			ctx := context.WithValue(context.Background(), plugin.ContextKeyVars, vs)
			res, err := p.Execute(ctx, conn, args)
			if err == nil || res.Status != plugin.StatusFailed {
				t.Fatalf("Execute(%v) expected failure, got res=%+v err=%v", args, res, err)
			}
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("Execute error leaked value %q: %v", secret, err)
			}
			if len(*recorded) != 0 {
				t.Fatalf("Execute sent unexpected SSH commands: %v", *recorded)
			}
			if len(vs.GetAll()) != 0 {
				t.Fatalf("Execute wrote variables on invalid args: %+v", vs.GetAll())
			}
		}
	})
}
