package plugins

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestDebugMasksNestedValues(t *testing.T) {
	vs := plugin.NewVariableStore()
	vs.Set("accounts", []any{map[string]any{"password": "sentinel", "user": "visible"}})
	ctx := context.WithValue(t.Context(), plugin.ContextKeyVars, vs)
	for _, path := range []string{"", "accounts", "accounts[0]", "accounts[0].password", "accounts[0].user"} {
		result, err := (&DebugPlugin{}).Execute(ctx, nil, map[string]any{"var": path})
		if err != nil || strings.Contains(fmt.Sprint(result), "sentinel") {
			t.Fatalf("unmasked output at %q or unexpected error %v", path, err)
		}
		if path != "accounts[0].password" && !strings.Contains(result.Msg, "visible") {
			t.Fatalf("lost visible data at %q", path)
		}
	}
	if vs.Get("accounts[0].password") != "sentinel" {
		t.Fatal("logging mutated execution variables")
	}
}
