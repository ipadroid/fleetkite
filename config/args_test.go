package config

import (
	"strings"
	"testing"
)

func TestStringSliceArgumentsRejectCoercion(t *testing.T) {
	for _, value := range []any{nil, 42, true, []any{"private"}, map[string]any{"private": 1}} {
		got, err := GetStringSliceArg(map[string]any{"groups": []any{"wheel", value}}, "groups")
		if got != nil || err == nil || !strings.Contains(err.Error(), "groups") || !strings.Contains(err.Error(), "index 1") || strings.Contains(err.Error(), "private") {
			t.Fatalf("unexpected result %v, %v", got, err)
		}
	}
	for _, value := range []any{[]string{"wheel"}, []any{"wheel"}} {
		args := map[string]any{"groups": value}
		got, err := GetStringSliceArg(args, "groups")
		if err != nil || len(got) != 1 {
			t.Fatal(got, err)
		}
		got[0] = "changed"
		again, err := GetStringSliceArg(args, "groups")
		if err != nil || again[0] != "wheel" {
			t.Fatal(again, err)
		}
	}
}
