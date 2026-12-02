package plugin

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"time"

	"golang.org/x/crypto/ssh"
)

type LocalConnection struct {
	Directory string
}

func (c LocalConnection) NewSession() (*ssh.Session, error) {
	return nil, fmt.Errorf("plugin requires SSH and does not support connection: local")
}
func (c LocalConnection) IsAlive() bool          { return true }
func (c LocalConnection) Address() string        { return "localhost" }
func (c LocalConnection) GetClient() *ssh.Client { return nil }

type localContextKey struct{}

func WithLocalConnection(ctx context.Context, directory string) context.Context {
	return context.WithValue(ctx, localContextKey{}, LocalConnection{Directory: directory})
}
func LocalFromContext(ctx context.Context) (LocalConnection, bool) {
	local, ok := ctx.Value(localContextKey{}).(LocalConnection)
	return local, ok
}

func (c LocalConnection) CommandOutput(ctx context.Context, command string) ([]byte, error) {
	program, flags := "/bin/sh", []string{"-c", command}
	if runtime.GOOS == "windows" {
		program, flags = "cmd.exe", []string{"/D", "/S", "/C", command}
	}
	cmd := exec.CommandContext(ctx, program, flags...)
	cmd.Dir = c.Directory
	configureLocalCommand(cmd)
	cmd.WaitDelay = time.Second
	return cmd.CombinedOutput()
}
