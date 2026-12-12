package plugin

import (
	"context"
	"testing"
	"testing/synctest"

	"golang.org/x/crypto/ssh"
)

// Block inside the cancellation callback without a real network transport.
type blockingTransport struct {
	LocalConnection
	started, proceed chan struct{}
}

func (c *blockingTransport) GetClient() *ssh.Client {
	close(c.started)
	<-c.proceed
	return nil
}

func TestContextConnectionJoinsCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		transport := &blockingTransport{started: make(chan struct{}), proceed: make(chan struct{})}
		_, release := ContextConnection(ctx, transport)
		cancel()
		<-transport.started
		done := make(chan struct{})
		go func() { release(); close(done) }()
		synctest.Wait()
		select {
		case <-done:
			t.Error("lease could be reused while the cancellation callback still owns it")
		default:
		}
		close(transport.proceed)
		<-done
		release()
	})
}

func TestContextConnectionDetachesOnSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		transport := &blockingTransport{started: make(chan struct{}), proceed: make(chan struct{})}
		close(transport.proceed)
		_, release := ContextConnection(ctx, transport)
		release()
		release()
		cancel()
		synctest.Wait()
		select {
		case <-transport.started:
			t.Fatal("normal cleanup canceled the underlying transport")
		default:
		}
	})
}
