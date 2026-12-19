package plugins

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

type testServerConn struct {
	client *ssh.Client
}

func (c *testServerConn) NewSession() (*ssh.Session, error) {
	return c.client.NewSession()
}

func (c *testServerConn) IsAlive() bool {
	return true
}

func (c *testServerConn) Address() string {
	if c.client != nil {
		return c.client.RemoteAddr().String()
	}
	return "127.0.0.1:0"
}

func (c *testServerConn) GetClient() *ssh.Client {
	return c.client
}

// newMockSSHServer creates an in-memory loopback SSH server that records executed commands
// and responds according to cmdHandler.
func newMockSSHServer(t *testing.T, cmdHandler func(cmd string) (stdout string, stderr string, exitCode int)) (plugin.ServerConnection, *[]string) {
	t.Helper()
	var commands []string
	var mu sync.Mutex
	conn := newShellMockSSH(t, shellTestBehavior{rejectPty: true, rejectShell: true, onExec: func(ch ssh.Channel, cmd string) {
		mu.Lock()
		commands = append(commands, cmd)
		mu.Unlock()
		stdout, stderr, status := cmdHandler(cmd)
		if stdout != "" {
			_, _ = ch.Write([]byte(stdout))
		}
		if stderr != "" {
			_, _ = ch.Stderr().Write([]byte(stderr))
		}
		// Negative status simulates losing the reply after dispatch.
		if status >= 0 {
			sendSSHExitStatus(ch, uint32(status))
		}
	}})
	return conn, &commands
}

type shellTestBehavior struct {
	rejectPty   bool
	rejectExec  bool
	rejectShell bool
	onExec      func(ch ssh.Channel, cmd string)
	onShell     func(ch ssh.Channel)
}

func newShellMockSSH(t *testing.T, behavior shellTestBehavior) plugin.ServerConnection {
	t.Helper()
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate host key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatalf("create signer: %v", err)
	}
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(signer)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	go func() {
		for {
			tcpConn, err := listener.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				sshConn, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				defer sshConn.Close()
				go ssh.DiscardRequests(reqs)

				for newChannel := range chans {
					if newChannel.ChannelType() != "session" {
						_ = newChannel.Reject(ssh.UnknownChannelType, "unknown")
						continue
					}
					ch, requests, err := newChannel.Accept()
					if err != nil {
						return
					}
					go func(ch ssh.Channel, in <-chan *ssh.Request) {
						defer ch.Close()
						for req := range in {
							switch req.Type {
							case "pty-req":
								_ = req.Reply(!behavior.rejectPty, nil)
							case "exec":
								if behavior.rejectExec {
									_ = req.Reply(false, nil)
									return
								}
								var payload struct{ Command string }
								if err := ssh.Unmarshal(req.Payload, &payload); err != nil {
									_ = req.Reply(false, nil)
									continue
								}
								_ = req.Reply(true, nil)
								if behavior.onExec != nil {
									behavior.onExec(ch, payload.Command)
								}
								return
							case "shell":
								if behavior.rejectShell {
									_ = req.Reply(false, nil)
									return
								}
								_ = req.Reply(true, nil)
								if behavior.onShell != nil {
									behavior.onShell(ch)
								}
								return
							default:
								_ = req.Reply(false, nil)
							}
						}
					}(ch, requests)
				}
			}(tcpConn)
		}
	}()

	client, err := ssh.Dial("tcp", listener.Addr().String(), &ssh.ClientConfig{
		User:            "test",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ssh dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return &testServerConn{client: client}
}

func sendSSHExitStatus(ch ssh.Channel, status uint32) {
	_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{Status: status}))
}
