package logger

import "testing"

func TestSecretScopeInheritance(t *testing.T) {
	root := NewDiscardLogger()
	root.AddSecrets("shared")
	child := root.WithSecretScope()
	child.WithoutOutput().AddSecrets("private", "private-long")
	sibling := root.WithSecretScope()
	const raw = "shared private-long"
	for _, l := range []*Logger{root, child, child.CreateSubLogger(nil)} {
		if got := l.Redact(raw); got != "***MASKED*** ***MASKED***" {
			t.Fatal("secret escaped scope")
		}
	}
	if sibling.Redact(raw) != "***MASKED*** private-long" {
		t.Fatal("sibling inherited another scope's values")
	}
	root.AddSecrets("private-long")
	if root.WithSecretScope().Redact(raw) != "***MASKED*** ***MASKED***" {
		t.Fatal("explicit registration did not promote a child secret")
	}
}
