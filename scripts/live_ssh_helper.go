// live_ssh_helper is test infrastructure, not part of the shipped CLI.
// It reads credentials from a private file and verifies a pre-pinned known_hosts.
package main

import (
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func main() {
	password, err := os.ReadFile(os.Getenv("FLEETKITE_TEST_PASSWORD_FILE"))
	if err != nil {
		fail(err)
	}
	callback, err := knownhosts.New(os.Getenv("FLEETKITE_TEST_KNOWN_HOSTS"))
	if err != nil {
		fail(err)
	}
	user := os.Getenv("FLEETKITE_TEST_USER")
	if user == "" {
		user = "root"
	}
	client, err := ssh.Dial("tcp", net.JoinHostPort(os.Getenv("FLEETKITE_TEST_HOST"), "22"), &ssh.ClientConfig{User: user, Auth: []ssh.AuthMethod{ssh.Password(string(password))}, HostKeyCallback: callback, Timeout: 10 * time.Second})
	if err != nil {
		fail(err)
	}
	defer client.Close()
	if target := os.Getenv("FLEETKITE_TEST_FORWARD_TARGET"); target != "" {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			fail(err)
		}
		defer listener.Close()
		fmt.Println(listener.Addr().String())
		for {
			local, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer local.Close()
				remote, err := client.Dial("tcp", target)
				if err != nil {
					return
				}
				defer remote.Close()
				var wg sync.WaitGroup
				wg.Add(2)
				go func() { defer wg.Done(); io.Copy(remote, local); remote.Close() }()
				go func() { defer wg.Done(); io.Copy(local, remote); local.Close() }()
				wg.Wait()
			}()
		}
	}
	session, err := client.NewSession()
	if err != nil {
		fail(err)
	}
	defer session.Close()
	command, err := io.ReadAll(os.Stdin)
	if err != nil {
		fail(err)
	}
	session.Stdout = os.Stdout
	session.Stderr = os.Stderr
	if err = session.Run(string(command)); err != nil {
		fail(err)
	}
}
func fail(err error) { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
