package main

import (
	"context"
	"net/netip"
	"os/exec"
	"syscall"
)

func icmpCommand(ctx context.Context, ip netip.Addr) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "ping.exe", "-n", "1", "-w", "2500", ip.String())
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	return cmd
}
