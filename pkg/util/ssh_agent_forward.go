package util

import (
	"context"
	"errors"
	"io"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

type SSHAgentKey struct {
	Fingerprint string `json:"fingerprint"`
	Comment     string `json:"comment"`
}

type SSHAgentStatus struct {
	Available bool          `json:"available"`
	Keys      []SSHAgentKey `json:"keys"`
	Error     string        `json:"error,omitempty"`
}

func InspectSSHAgent(ctx context.Context) SSHAgentStatus {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	status := SSHAgentStatus{Keys: []SSHAgentKey{}}
	conn, err := dialSSHAgent(ctx)
	if err != nil {
		status.Error = err.Error()
		return status
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	keys, err := agent.NewClient(conn).List()
	if err != nil {
		status.Error = err.Error()
		return status
	}
	status.Available = true
	for _, key := range keys {
		status.Keys = append(status.Keys, SSHAgentKey{Fingerprint: ssh.FingerprintSHA256(key), Comment: key.Comment})
	}
	return status
}

// ForwardSSHAgent is opt-in and requests forwarding for the final PTY before its shell starts.
func ForwardSSHAgent(ctx context.Context, client *ssh.Client, session *ssh.Session) error {
	status := InspectSSHAgent(ctx)
	if !status.Available {
		return errors.New(status.Error)
	}
	channels := client.HandleChannelOpen("auth-agent@openssh.com")
	if channels == nil {
		return errors.New("SSH agent channel is already registered")
	}
	forwardCtx, cancel := context.WithCancel(ctx)
	go func() {
		defer cancel()
		slots := make(chan struct{}, 8)
		for channel := range channels {
			select {
			case slots <- struct{}{}:
				go func() {
					defer func() { <-slots }()
					serveForwardedAgent(forwardCtx, channel)
				}()
			default:
				_ = channel.Reject(ssh.ResourceShortage, "too many SSH agent channels")
			}
		}
	}()
	if err := agent.RequestAgentForwarding(session); err != nil {
		cancel()
		return err
	}
	return nil
}

func serveForwardedAgent(ctx context.Context, request ssh.NewChannel) {
	dialCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	conn, err := dialSSHAgent(dialCtx)
	cancel()
	if err != nil {
		_ = request.Reject(ssh.ConnectionFailed, "local SSH agent is unavailable")
		return
	}
	defer conn.Close()
	accepted, requests, err := request.Accept()
	if err != nil {
		return
	}
	defer accepted.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close(); _ = accepted.Close() })
	defer stop()
	go ssh.DiscardRequests(requests)
	go io.Copy(io.Discard, accepted.Stderr())
	_ = agent.ServeAgent(forwardedAgent{agent.NewClient(conn)}, accepted)
}

type forwardedAgent struct{ agent.ExtendedAgent }

var errAgentReadOnly = errors.New("a forwarded SSH agent cannot alter local keys")

func (forwardedAgent) Add(agent.AddedKey) error   { return errAgentReadOnly }
func (forwardedAgent) Remove(ssh.PublicKey) error { return errAgentReadOnly }
func (forwardedAgent) RemoveAll() error           { return errAgentReadOnly }
func (forwardedAgent) Lock([]byte) error          { return errAgentReadOnly }
func (forwardedAgent) Unlock([]byte) error        { return errAgentReadOnly }

func (a forwardedAgent) Extension(name string, data []byte) ([]byte, error) {
	if name == "session-bind@openssh.com" {
		return a.ExtendedAgent.Extension(name, data)
	}
	return nil, agent.ErrExtensionUnsupported
}
