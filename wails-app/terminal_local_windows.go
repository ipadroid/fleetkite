//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/UserExistsError/conpty"
	"golang.org/x/sys/windows"
)

func resolveLocalShell() (string, error) {
	candidates := make([]string, 0, 3)
	if comspec := strings.TrimSpace(os.Getenv("COMSPEC")); comspec != "" {
		candidates = append(candidates, comspec)
	}
	candidates = append(candidates, "cmd.exe", "powershell.exe")
	for _, candidate := range candidates {
		resolved, err := exec.LookPath(candidate)
		if err != nil {
			continue
		}
		return resolved, nil
	}
	return "", fmt.Errorf("no Windows shell executable found")
}

func localTerminalCapability() LocalTerminalCapability {
	if !conpty.IsConPtyAvailable() {
		return LocalTerminalCapability{
			Supported: false,
			Platform:  "windows",
			Backend:   "unsupported",
			Reason:    "Windows ConPTY requires Windows 10 1809 or later",
		}
	}
	shell, err := resolveLocalShell()
	if err != nil {
		return LocalTerminalCapability{
			Supported: false,
			Platform:  "windows",
			Backend:   "conpty",
			Reason:    err.Error(),
		}
	}
	return LocalTerminalCapability{
		Supported: true,
		Platform:  "windows",
		Backend:   "conpty",
		Shell:     shell,
	}
}

type windowsLocalPTY struct {
	cpty       *conpty.ConPty
	shell      string
	closeOnce  sync.Once
	waitCancel context.CancelFunc
	waitDone   chan struct{}
	waitErr    error
}

func openDefaultLocalPTY(cols, rows int) (localPTY, error) {
	if !conpty.IsConPtyAvailable() {
		return nil, conpty.ErrConPtyUnsupported
	}
	shell, err := resolveLocalShell()
	if err != nil {
		return nil, err
	}
	opts := []conpty.ConPtyOption{
		conpty.ConPtyDimensions(cols, rows),
		conpty.ConPtyEnv(localTerminalEnv(os.Environ())),
	}
	if home, herr := os.UserHomeDir(); herr == nil && home != "" {
		if info, serr := os.Stat(home); serr == nil && info.IsDir() {
			opts = append(opts, conpty.ConPtyWorkDir(home))
		}
	}
	cpty, err := conpty.Start(windows.ComposeCommandLine([]string{shell}), opts...)
	if err != nil {
		return nil, err
	}
	waitCtx, waitCancel := context.WithCancel(context.Background())
	p := &windowsLocalPTY{cpty: cpty, shell: shell, waitCancel: waitCancel, waitDone: make(chan struct{})}
	go func() {
		defer close(p.waitDone)
		code, err := cpty.Wait(waitCtx)
		if err == nil && code != 0 {
			err = fmt.Errorf("exit status %d", code)
		}
		p.waitErr = err
	}()
	return p, nil
}

func (p *windowsLocalPTY) Read(b []byte) (int, error) {
	return p.cpty.Read(b)
}

func (p *windowsLocalPTY) Write(b []byte) (int, error) {
	return p.cpty.Write(b)
}

func (p *windowsLocalPTY) Resize(cols, rows int) error {
	return p.cpty.Resize(cols, rows)
}

func (p *windowsLocalPTY) Wait(ctx context.Context) error {
	select {
	case <-p.waitDone:
		return p.waitErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *windowsLocalPTY) Shell() string {
	return p.shell
}

func (p *windowsLocalPTY) Close() error {
	var err error
	p.closeOnce.Do(func() {
		p.waitCancel()
		<-p.waitDone
		err = p.cpty.Close()
	})
	return err
}
