//go:build !wasip1

package fkplugin

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

// Serve reserves stdout for RPC and sends Go stdout diagnostics to stderr.
// Call it at process startup before starting goroutines that use os.Stdout.
func Serve(handler HandlerFunc, options ...Option) error {
	stdout := os.Stdout
	os.Stdout = os.Stderr
	defer func() { os.Stdout = stdout }()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return ServeIO(ctx, os.Stdin, stdout, handler, options...)
}
