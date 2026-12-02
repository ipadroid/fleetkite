//go:build !windows

package main

import (
	"context"
	"net/netip"
	"os"
	"os/exec"
	"runtime"
)

func icmpCommand(ctx context.Context, ip netip.Addr) *exec.Cmd {
	program := "ping"
	if runtime.GOOS == "darwin" {
		program = "/sbin/ping"
		if ip.Is6() {
			program = "/sbin/ping6"
		}
	}
	cmd := exec.CommandContext(ctx, program, "-n", "-c", "1", ip.String())
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	return cmd
}
