package plugins

import (
	"crypto/rand"
	"crypto/rsa"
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
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("Failed to generate private key: %v", err)
	}

	signer, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatalf("Failed to create signer: %v", err)
	}

	config := &ssh.ServerConfig{
		NoClientAuth: true,
	}
	config.AddHostKey(signer)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Failed to listen: %v", err)
	}

	var recordedCmds []string
	var cmdsMu sync.Mutex

	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		for {
			tcpConn, err := listener.Accept()
			if err != nil {
				return
			}

			go func(c net.Conn) {
				sshConn, chans, reqs, err := ssh.NewServerConn(c, config)
				if err != nil {
					return
				}
				defer sshConn.Close()

				go ssh.DiscardRequests(reqs)

				for newChannel := range chans {
					if newChannel.ChannelType() != "session" {
						newChannel.Reject(ssh.UnknownChannelType, "unknown channel type")
						continue
					}

					channel, requests, err := newChannel.Accept()
					if err != nil {
						return
					}

					go func(ch ssh.Channel, in <-chan *ssh.Request) {
						defer ch.Close()
						for req := range in {
							switch req.Type {
							case "exec":
								var payload struct {
									Command string
								}
								if err := ssh.Unmarshal(req.Payload, &payload); err != nil {
									req.Reply(false, nil)
									continue
								}
								req.Reply(true, nil)

								cmdsMu.Lock()
								recordedCmds = append(recordedCmds, payload.Command)
								cmdsMu.Unlock()

								stdout, stderr, exitCode := cmdHandler(payload.Command)
								if len(stdout) > 0 {
									ch.Write([]byte(stdout))
								}
								if len(stderr) > 0 {
									ch.Stderr().Write([]byte(stderr))
								}

								var exitStatus struct {
									Status uint32
								}
								exitStatus.Status = uint32(exitCode)
								ch.SendRequest("exit-status", false, ssh.Marshal(&exitStatus))
								return
							default:
								req.Reply(false, nil)
							}
						}
					}(channel, requests)
				}
			}(tcpConn)
		}
	}()

	clientConfig := &ssh.ClientConfig{
		User:            "test",
		Auth:            []ssh.AuthMethod{ssh.Password("test")},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         3 * time.Second,
	}

	client, err := ssh.Dial("tcp", listener.Addr().String(), clientConfig)
	if err != nil {
		listener.Close()
		t.Fatalf("Failed to dial mock ssh server: %v", err)
	}

	t.Cleanup(func() {
		client.Close()
		listener.Close()
	})

	return &testServerConn{client: client}, &recordedCmds
}
