package extension

import (
	"container/list"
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

type gojaProgramCache struct {
	limit       int
	compileGate chan struct{}
	compile     func(entry string, source []byte) (*goja.Program, error)

	mu      sync.Mutex
	entries map[gojaProgramKey]*list.Element
	order   *list.List
}

var defaultGojaProgramCache = newGojaProgramCache(maxGojaProgramCacheEntries)

func newGojaProgramCache(limit int) *gojaProgramCache {
	return &gojaProgramCache{
		limit:       limit,
		compileGate: make(chan struct{}, 1),
		compile:     compileGojaEntry,
		entries:     make(map[gojaProgramKey]*list.Element, limit),
		order:       list.New(),
	}
}

func compiledGojaEntry(ctx context.Context, bundle VerifiedBundle) (*goja.Program, error) {
	return defaultGojaProgramCache.getOrCompile(ctx, bundle)
}

func (c *gojaProgramCache) getOrCompile(ctx context.Context, bundle VerifiedBundle) (*goja.Program, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	entry := bundle.Manifest.Runtime.Entry
	source := bundle.files[entry]
	key := gojaProgramKey{
		entry:  entry,
		sha256: sha256.Sum256(source),
	}

	// 快速命中不等待编译门，避免未命中编译阻塞已有程序复用。
	if program, ok := c.get(key); ok {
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
	if program, ok := c.get(key); ok {
		return program, nil
	}

	// 编译时不持有 map 锁，仅缓存成功编译的 *goja.Program。
	program, err := c.compile(entry, source)
	if err != nil {
		return nil, err
	}
	c.put(key, program)
	return program, nil
}

func (c *gojaProgramCache) get(key gojaProgramKey) (*goja.Program, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	elem, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(elem)
	return elem.Value.(*gojaProgramEntry).program, true
}

func (c *gojaProgramCache) put(key gojaProgramKey, program *goja.Program) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.entries[key]; ok {
		elem.Value.(*gojaProgramEntry).program = program
		c.order.MoveToFront(elem)
		return
	}
	elem := c.order.PushFront(&gojaProgramEntry{key: key, program: program})
	c.entries[key] = elem
	if c.order.Len() > c.limit {
		oldest := c.order.Back()
		if oldest != nil {
			c.order.Remove(oldest)
			delete(c.entries, oldest.Value.(*gojaProgramEntry).key)
		}
	}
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
