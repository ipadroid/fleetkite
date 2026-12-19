package extension

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sync"

	"github.com/dop251/goja"
	"github.com/dop251/goja/parser"
)

const maxGojaProgramCacheEntries = 8

type gojaProgramKey struct {
	entry  string
	sha256 [sha256.Size]byte
}

type gojaProgramEntry struct {
	key     gojaProgramKey
	program *goja.Program
}

// Programs are safe to share across runtimes. The functions and objects
// they create must stay in the VM that executed them.
var compiledBridge = sync.OnceValues(func() (*goja.Program, error) {
	return goja.Compile("", bridge, false)
})

var gojaEntries = newGojaProgramCache()

type gojaProgramCache struct {
	compileGate chan struct{}
	mu          sync.Mutex
	entries     [maxGojaProgramCacheEntries]gojaProgramEntry // most recent first
}

func newGojaProgramCache() *gojaProgramCache {
	return &gojaProgramCache{compileGate: make(chan struct{}, 1)}
}

func (c *gojaProgramCache) getOrCompile(ctx context.Context, bundle VerifiedBundle) (*goja.Program, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	entry := bundle.Manifest.Runtime.Entry
	source := bundle.files[entry]
	key := gojaProgramKey{entry: entry, sha256: sha256.Sum256(source)}

	// Hits never wait for compilation. Serialize misses to bound compiler
	// memory and recheck the key in case another caller just filled it.
	if program := c.get(key); program != nil {
		return program, nil
	}
	select {
	case c.compileGate <- struct{}{}:
		defer func() { <-c.compileGate }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if program := c.get(key); program != nil {
		return program, nil
	}

	program, err := compileGojaEntry(entry, source)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	copy(c.entries[1:], c.entries[:])
	c.entries[0] = gojaProgramEntry{key: key, program: program}
	c.mu.Unlock()
	return program, nil
}

func (c *gojaProgramCache) get(key gojaProgramKey) *goja.Program {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, item := range c.entries {
		if item.key == key {
			copy(c.entries[1:i+1], c.entries[:i])
			c.entries[0] = item
			return item.program
		}
	}
	return nil
}

func compileGojaEntry(entry string, source []byte) (*goja.Program, error) {
	script := "(function (module) { 'use strict';\n" + string(source) + "\n})"
	ast, err := goja.Parse(entry, script, parser.WithDisableSourceMaps)
	if err != nil {
		return nil, fmt.Errorf("parse plugin entry: %w", err)
	}
	compiled, err := goja.CompileAST(ast, true)
	if err != nil {
		return nil, fmt.Errorf("compile plugin entry: %w", err)
	}
	return compiled, nil
}
