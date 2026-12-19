package logger

import (
	"fmt"
	"sync"
	"testing"
)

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

func TestReleaseSecretScopeRemovesOnlyExclusiveChildSecrets(t *testing.T) {
	var nilLogger *Logger
	nilLogger.ReleaseSecretScope()

	root := NewDiscardLogger()
	root.AddSecrets("explicit")
	root.ReleaseSecretScope()
	if root.Redact("explicit") != "***MASKED***" {
		t.Fatal("root release dropped explicit secret")
	}

	child := root.WithSecretScope()
	child.AddSecrets("child-only", "child-only", "promoted")
	child.AddSecrets("child-only", "prefix", "prefix-long")
	root.AddSecrets("promoted")
	root.AddSecrets("prefix")

	if got := root.Redact("explicit child-only promoted prefix-long prefix"); got != "***MASKED*** ***MASKED*** ***MASKED*** ***MASKED*** ***MASKED***" {
		t.Fatalf("unexpected redaction before release: %q", got)
	}

	child.ReleaseSecretScope()
	child.ReleaseSecretScope() // idempotent

	if got := root.Redact("explicit child-only promoted prefix-long prefix"); got != "***MASKED*** child-only ***MASKED*** ***MASKED***-long ***MASKED***" {
		t.Fatalf("unexpected root redaction after release: %q", got)
	}
	if got := child.Redact("explicit child-only promoted prefix-long prefix"); got != "***MASKED*** ***MASKED*** ***MASKED*** ***MASKED*** ***MASKED***" {
		t.Fatalf("child lost its own redaction after release: %q", got)
	}

	// 释放后新增的值只保留在子级，不回传父级。
	child.AddSecrets("after-release")
	if child.Redact("after-release") != "***MASKED***" {
		t.Fatal("child did not redact value added after release")
	}
	if root.Redact("after-release") != "after-release" {
		t.Fatal("value added after release propagated to parent")
	}

	// 验证子级与父级之间不再保留历史引用，且父级计数已清理。
	root.secrets.mu.RLock()
	active := root.secrets.activeChildren
	countLen := len(root.secrets.childCount)
	root.secrets.mu.RUnlock()
	if active != 0 || countLen != 0 {
		t.Fatalf("expected clean parent bookkeeping, got activeChildren=%d childCount=%d", active, countLen)
	}
	if child.secrets.parent != nil || child.secrets.reported != nil {
		t.Fatal("released child still references parent or reported map")
	}
}

func TestReleaseSecretScopeSharedWithSiblingScope(t *testing.T) {
	root := NewDiscardLogger()
	c1 := root.WithSecretScope()
	c2 := root.WithSecretScope()

	c1.AddSecrets("common", "only-c1")
	c2.AddSecrets("common", "only-c2")

	c1.ReleaseSecretScope()
	if got := root.Redact("common only-c1 only-c2"); got != "***MASKED*** only-c1 ***MASKED***" {
		t.Fatalf("unexpected root redaction after c1 release: %q", got)
	}
	if got := c1.Redact("common only-c1"); got != "***MASKED*** ***MASKED***" {
		t.Fatalf("c1 lost its redaction: %q", got)
	}

	c2.ReleaseSecretScope()
	if got := root.Redact("common only-c1 only-c2"); got != "common only-c1 only-c2" {
		t.Fatalf("expected all child secrets removed from root, got: %q", got)
	}
	if got := c2.Redact("common only-c2"); got != "***MASKED*** ***MASKED***" {
		t.Fatalf("c2 lost its redaction: %q", got)
	}
}

func TestReleaseSecretScopeNested(t *testing.T) {
	t.Run("parent released while nested child is active", func(t *testing.T) {
		root := NewDiscardLogger()
		root.AddSecrets("root-explicit")
		child := root.WithSecretScope()
		child.AddSecrets("child-secret")
		grandchild := child.WithSecretScope()
		grandchild.AddSecrets("grand-before")

		child.ReleaseSecretScope()
		child.ReleaseSecretScope() // idempotent while deferred

		// 嵌套子仍活跃时，父级保持保护。
		if got := root.Redact("root-explicit child-secret grand-before"); got != "***MASKED*** ***MASKED*** ***MASKED***" {
			t.Fatalf("root lost protection while grandchild active: %q", got)
		}

		// 已释放的 child 新增的值不回传父级，但活跃的 grandchild 新增的值仍保护父级。
		child.AddSecrets("child-after")
		grandchild.AddSecrets("grand-after")
		if root.Redact("child-after") != "child-after" {
			t.Fatal("child value added after release leaked to root")
		}
		if root.Redact("grand-after") != "***MASKED***" {
			t.Fatal("active grandchild value did not protect root")
		}

		grandchild.ReleaseSecretScope()
		if got := root.Redact("root-explicit child-secret grand-before grand-after child-after"); got != "***MASKED*** child-secret grand-before grand-after child-after" {
			t.Fatalf("root retained released nested secrets: %q", got)
		}
		if got := child.Redact("child-secret child-after"); got != "***MASKED*** ***MASKED***" {
			t.Fatalf("child lost its redaction: %q", got)
		}
		if got := grandchild.Redact("child-secret grand-before grand-after"); got != "***MASKED*** ***MASKED*** ***MASKED***" {
			t.Fatalf("grandchild lost its redaction: %q", got)
		}
	})

	t.Run("nested child released before parent", func(t *testing.T) {
		root := NewDiscardLogger()
		child := root.WithSecretScope()
		child.AddSecrets("child-own", "shared-with-grand")
		grandchild := child.WithSecretScope()
		grandchild.AddSecrets("grand-only", "shared-with-grand")

		grandchild.ReleaseSecretScope()
		if got := root.Redact("child-own shared-with-grand grand-only"); got != "***MASKED*** ***MASKED*** grand-only" {
			t.Fatalf("unexpected root redaction after grandchild release: %q", got)
		}
		if got := child.Redact("child-own shared-with-grand grand-only"); got != "***MASKED*** ***MASKED*** grand-only" {
			t.Fatalf("unexpected child redaction after grandchild release: %q", got)
		}

		child.ReleaseSecretScope()
		if got := root.Redact("child-own shared-with-grand grand-only"); got != "child-own shared-with-grand grand-only" {
			t.Fatalf("root retained secrets after child release: %q", got)
		}
	})

	t.Run("grandchild created after detached child release stays local", func(t *testing.T) {
		root := NewDiscardLogger()
		child := root.WithSecretScope()
		child.ReleaseSecretScope()

		lateGrand := child.WithSecretScope()
		lateGrand.AddSecrets("late-secret")
		if root.Redact("late-secret") != "late-secret" {
			t.Fatal("late grandchild propagated secret to detached root")
		}
		if child.Redact("late-secret") != "***MASKED***" {
			t.Fatal("late grandchild did not protect its parent child scope")
		}
		lateGrand.ReleaseSecretScope()
		if child.Redact("late-secret") != "late-secret" {
			t.Fatal("child retained late grandchild secret after release")
		}
	})
}

func TestReleaseSecretScopeWithWithoutOutputAndCreateSubLogger(t *testing.T) {
	root := NewDiscardLogger()
	child := root.WithSecretScope()
	quiet := child.WithoutOutput()
	sub := child.CreateSubLogger(map[string]string{"k": "v"})

	quiet.AddSecrets("from-quiet")
	sub.AddSecrets("from-sub")
	if got := root.Redact("from-quiet from-sub"); got != "***MASKED*** ***MASKED***" {
		t.Fatalf("expected shared scope values on root, got: %q", got)
	}

	quiet.ReleaseSecretScope()
	sub.ReleaseSecretScope()
	child.ReleaseSecretScope()

	if got := root.Redact("from-quiet from-sub"); got != "from-quiet from-sub" {
		t.Fatalf("expected values released from root, got: %q", got)
	}
	if got := child.Redact("from-quiet from-sub"); got != "***MASKED*** ***MASKED***" {
		t.Fatalf("child lost redaction after release via shared logger: %q", got)
	}

	sub.AddSecrets("post-sub")
	if root.Redact("post-sub") != "post-sub" {
		t.Fatal("post-release value added via CreateSubLogger leaked to root")
	}
	if quiet.Redact("post-sub") != "***MASKED***" {
		t.Fatal("shared WithoutOutput logger did not redact post-release value")
	}
}

func TestReleaseSecretScopeNoHistoricalRetention(t *testing.T) {
	root := NewDiscardLogger()
	root.AddSecrets("baseline")
	for i := 0; i < 500; i++ {
		scope := root.WithSecretScope()
		scope.AddSecrets(fmt.Sprintf("ephemeral-%d", i))
		scope.ReleaseSecretScope()
	}

	root.secrets.mu.RLock()
	defer root.secrets.mu.RUnlock()
	if root.secrets.activeChildren != 0 {
		t.Fatalf("activeChildren leaked: %d", root.secrets.activeChildren)
	}
	if len(root.secrets.values) != 1 || root.secrets.values[0] != "baseline" {
		t.Fatalf("root values retained historical secrets: %v", root.secrets.values)
	}
	if len(root.secrets.childCount) != 0 {
		t.Fatalf("root childCount retained historical entries: %v", root.secrets.childCount)
	}
	if len(root.secrets.inheritable) != 1 {
		t.Fatalf("root inheritable retained historical entries: %v", root.secrets.inheritable)
	}
}

func TestReleaseSecretScopeConcurrent(t *testing.T) {
	root := NewDiscardLogger()
	root.AddSecrets("root-keep")

	const workers = 32
	const iters = 30
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func(id int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				child := root.WithSecretScope()
				shared := fmt.Sprintf("shared-%d", i%5)
				unique := fmt.Sprintf("worker-%d-iter-%d", id, i)
				child.AddSecrets(shared, unique)
				child.WithoutOutput().AddSecrets(unique)
				_ = root.Redact(shared + " " + unique + " root-keep")
				_ = child.Redact(shared + " " + unique + " root-keep")

				grand := child.WithSecretScope()
				grandUnique := fmt.Sprintf("grand-%d-%d", id, i)
				grand.AddSecrets(shared, grandUnique)

				var relWG sync.WaitGroup
				relWG.Add(3)
				go func() {
					defer relWG.Done()
					if i%2 == 0 {
						child.ReleaseSecretScope()
					} else {
						child.CreateSubLogger(nil).ReleaseSecretScope()
					}
					child.AddSecrets(fmt.Sprintf("late-%d-%d", id, i))
				}()
				go func() {
					defer relWG.Done()
					grand.ReleaseSecretScope()
					grand.ReleaseSecretScope()
				}()
				go func() {
					defer relWG.Done()
					_ = child.Redact(grandUnique)
					_ = root.Redact("root-keep " + grandUnique)
				}()
				relWG.Wait()
			}
		}(w)
	}
	wg.Wait()

	if root.Redact("root-keep") != "***MASKED***" {
		t.Fatal("root lost explicit secret under concurrency")
	}
	root.secrets.mu.RLock()
	defer root.secrets.mu.RUnlock()
	if root.secrets.activeChildren != 0 {
		t.Fatalf("activeChildren leaked after concurrent releases: %d", root.secrets.activeChildren)
	}
	if len(root.secrets.values) != 1 || root.secrets.values[0] != "root-keep" {
		t.Fatalf("root retained unexpected values after concurrent releases: %v", root.secrets.values)
	}
	if len(root.secrets.childCount) != 0 {
		t.Fatalf("root childCount leaked after concurrent releases: %v", root.secrets.childCount)
	}
}

func TestReleaseSecretScopeClearsBackingArray(t *testing.T) {
	root := NewDiscardLogger()
	child := root.WithSecretScope()
	child.AddSecrets("test-holder", "test-longer", "v")
	child.ReleaseSecretScope()
	for _, v := range root.secrets.values[:cap(root.secrets.values)] {
		if v != "" {
			t.Fatal("released value retained in parent backing array")
		}
	}
}
