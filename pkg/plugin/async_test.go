package plugin

import "testing"

func TestParseAsyncExitStatus(t *testing.T) {
	for raw, want := range map[string]int{"0\n": 0, "7": 7, "255\n": 255} {
		if got, err := ParseAsyncExitStatus([]byte(raw)); err != nil || got != want {
			t.Fatalf("status %q: got %d, %v", raw, got, err)
		}
	}
	for _, raw := range []string{"", "\n", "+0", "-1", "256", "00", "0\n\n", " 0", "0\nsecret"} {
		if _, err := ParseAsyncExitStatus([]byte(raw)); err == nil || err.Error() != "invalid async exit status" {
			t.Errorf("status %q: got %v", raw, err)
		}
	}
}
