//go:build linux || darwin || freebsd || dragonfly || netbsd || openbsd || solaris

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

func resolveLocalShell() (string, error) {
	candidates := make([]string, 0, 4)
	if envShell := strings.TrimSpace(os.Getenv("SHELL")); envShell != "" {
		candidates = append(candidates, envShell)
	}
	if runtime.GOOS == "darwin" {
		candidates = append(candidates, "/bin/zsh", "/bin/bash", "/bin/sh")
	} else {
		candidates = append(candidates, "/bin/bash", "/bin/zsh", "/bin/sh")
	}
	for _, candidate := range candidates {
		resolved, err := exec.LookPath(candidate)
		if err != nil {
			continue
		}
		info, statErr := os.Stat(resolved)
		if statErr != nil || info.IsDir() {
			continue
		}
		return resolved, nil
	}
	return "", errors.New("no interactive shell found on this system")
}

func localShellArgs(shell string) []string {
	switch filepath.Base(shell) {
	case "sh", "bash", "zsh", "fish", "ksh", "dash", "ash":
		return []string{"-l"}
	default:
		return nil
	}
}

func localTerminalCapability() LocalTerminalCapability {
	shell, err := resolveLocalShell()
	if err != nil {
		return LocalTerminalCapability{
			Supported: false,
			Platform:  runtime.GOOS,
			Backend:   "pty",
			Reason:    err.Error(),
		}
	}
	return LocalTerminalCapability{
		Supported: true,
		Platform:  runtime.GOOS,
		Backend:   "pty",
		Shell:     shell,
	}
}

type unixLocalPTY struct {
	ptmx      *os.File
	cmd       *exec.Cmd
	shell     string
	closeOnce sync.Once
	waitDone  chan struct{}
	waitErr   error
}

func openDefaultLocalPTY(cols, rows int) (localPTY, error) {
	shell, err := resolveLocalShell()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(shell, localShellArgs(shell)...)
	cmd.Env = localTerminalEnv(os.Environ())
	if home, herr := os.UserHomeDir(); herr == nil && home != "" {
		if info, serr := os.Stat(home); serr == nil && info.IsDir() {
			cmd.Dir = home
		}
	}
	master, slave, err := pty.Open()
	if err != nil {
		return nil, err
	}
	defer master.Close()
	defer slave.Close()
	if err := pty.Setsize(master, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)}); err != nil {
		return nil, err
	}
	// Give os.File a nonblocking descriptor so Close can interrupt pending I/O.
	fd, err := unix.FcntlInt(master.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	ptmx := os.NewFile(uintptr(fd), master.Name())
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Start(); err != nil {
		_ = ptmx.Close()
		return nil, err
	}
	p := &unixLocalPTY{
		ptmx:     ptmx,
		cmd:      cmd,
		shell:    shell,
		waitDone: make(chan struct{}),
	}
	go func() {
		p.waitErr = cmd.Wait()
		close(p.waitDone)
	}()
	return p, nil
}

func (p *unixLocalPTY) Read(b []byte) (int, error) {
	return p.ptmx.Read(b)
}

func (p *unixLocalPTY) Write(b []byte) (int, error) {
	return p.ptmx.Write(b)
}

func (p *unixLocalPTY) Resize(cols, rows int) error {
	fd, err := p.ptmx.SyscallConn()
	if err != nil {
		return err
	}
	var resizeErr error
	if err := fd.Control(func(fd uintptr) {
		resizeErr = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)})
	}); err != nil {
		return err
	}
	return resizeErr
}

func (p *unixLocalPTY) Wait(ctx context.Context) error {
	select {
	case <-p.waitDone:
		return p.waitErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *unixLocalPTY) Shell() string {
	return p.shell
}

func (p *unixLocalPTY) Close() error {
	var closeErr error
	p.closeOnce.Do(func() {
		closeErr = p.ptmx.Close()
		if p.cmd.Process == nil {
			return
		}
		select {
		case <-p.waitDone:
			return
		default:
		}
		// 向整个会话进程组发送 SIGHUP，超时后补发 SIGKILL 并等待回收，防止子进程孤儿化或僵尸化。
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGHUP)
		timer := time.NewTimer(250 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-p.waitDone:
			return
		case <-timer.C:
			_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
			killTimer := time.NewTimer(1 * time.Second)
			defer killTimer.Stop()
			select {
			case <-p.waitDone:
			case <-killTimer.C:
			}
		}
	})
	return closeErr
}
