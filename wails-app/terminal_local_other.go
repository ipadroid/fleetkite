//go:build !windows && !linux && !darwin && !freebsd && !dragonfly && !netbsd && !openbsd && !solaris

package main

import (
	"fmt"
	"runtime"
)

func localTerminalCapability() LocalTerminalCapability {
	return LocalTerminalCapability{
		Supported: false,
		Platform:  runtime.GOOS,
		Backend:   "unsupported",
		Reason:    fmt.Sprintf("local interactive shell is not supported on %s", runtime.GOOS),
	}
}

func openDefaultLocalPTY(_, _ int) (localPTY, error) {
	return nil, fmt.Errorf("local interactive shell is not supported on %s", runtime.GOOS)
}
