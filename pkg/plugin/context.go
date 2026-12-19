package plugin

import (
	"context"
	"sync"

	"golang.org/x/crypto/ssh"
)

// ContextConnection closes task-owned sessions when canceled, including plugins
// which use the synchronous SSH API. Cleanup also unregisters cancellation.
func ContextConnection(ctx context.Context, conn ServerConnection) (ServerConnection, func()) {
	c := &contextConnection{ServerConnection: conn, ctx: ctx}
	closed := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(closed)
		// Real OpenSSH may keep an exec channel open until its child exits. Closing
		// only the channel does not unblock Session.Wait; invalidate the transport.
		if client := conn.GetClient(); client != nil {
			client.Close()
		}
		c.close()
	})
	return c, sync.OnceFunc(func() {
		if stop() {
			c.close()
			return
		}
		// AfterFunc may already be closing the transport. Wait for its last
		// access before the caller returns the lease to the pool.
		<-closed
	})
}

type contextConnection struct {
	ServerConnection
	ctx      context.Context
	mu       sync.Mutex
	sessions []*ssh.Session
	closed   bool
}

func (c *contextConnection) NewSession() (*ssh.Session, error) {
	if err := c.ctx.Err(); err != nil {
		return nil, err
	}
	type opened struct {
		session *ssh.Session
		err     error
	}
	ready := make(chan opened)
	go func() {
		session, err := c.ServerConnection.NewSession()
		select {
		case ready <- opened{session, err}:
		case <-c.ctx.Done():
			if session != nil {
				session.Close()
			}
		}
	}()
	var s *ssh.Session
	select {
	case <-c.ctx.Done():
		// A peer may never reply to channel-open. Closing that broken transport is
		// necessary to release SSH's blocked channel negotiation.
		if client := c.GetClient(); client != nil {
			client.Close()
		}
		return nil, c.ctx.Err()
	case result := <-ready:
		if result.err != nil {
			return nil, result.err
		}
		s = result.session
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.ctx.Err() != nil {
		s.Close()
		return nil, context.Canceled
	}
	c.sessions = append(c.sessions, s)
	return s, nil
}
func (c *contextConnection) close() {
	c.mu.Lock()
	sessions := c.sessions
	c.sessions = nil
	c.closed = true
	c.mu.Unlock()
	for _, s := range sessions {
		s.Close()
	}
}
func CombinedOutputContext(ctx context.Context, session *ssh.Session, command string) ([]byte, error) {
	stop := context.AfterFunc(ctx, func() { session.Close() })
	defer stop()
	out, err := session.CombinedOutput(command)
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	return out, err
}

// CheckModePlugin explicitly opts into safe read-only prediction. Unknown plugins
// are skipped by the executor, so extensions cannot accidentally mutate in check mode.
type CheckModePlugin interface{ SupportsCheckMode() bool }

func SupportsCheckMode(p Plugin) bool {
	capability, ok := p.(CheckModePlugin)
	return ok && capability.SupportsCheckMode()
}

// LocalModePlugin 显式声明插件支持在 connection: local 下执行。
// 未实现或返回 false 的插件默认被执行器拒绝。
type LocalModePlugin interface{ SupportsLocalMode() bool }

// SupportsLocalMode 返回插件是否显式支持本地执行模式，未声明时默认返回 false。
func SupportsLocalMode(p Plugin) bool {
	capability, ok := p.(LocalModePlugin)
	return ok && capability.SupportsLocalMode()
}
