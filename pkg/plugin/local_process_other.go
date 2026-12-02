//go:build !darwin && !linux

package plugin

import "os/exec"

func configureLocalCommand(_ *exec.Cmd) {}
