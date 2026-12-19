package config

import (
	"math"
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

func TestIntegerArgumentsRejectTruncation(t *testing.T) {
	for _, v := range []any{1.5, -0.5, math.Inf(1), math.Inf(-1), math.NaN(), -float64(math.MinInt), math.Nextafter(float64(math.MinInt), math.Inf(-1)), nil, "42"} {
		if _, err := GetIntArg(map[string]any{"n": v}, "n", 3); err == nil {
			t.Errorf("accepted %v", v)
		}
	}
	for _, v := range []any{math.MaxInt, math.MinInt, float64(math.MinInt), 42.0, -1.0} {
		if n, err := GetIntArg(map[string]any{"n": v}, "n", 3); err != nil || (v != n && v != float64(n)) {
			t.Errorf("%v => %d, %v", v, n, err)
		}
	}
	if n, err := GetIntArg(nil, "n", 3); err != nil || n != 3 {
		t.Fatal(n, err)
	}
}
