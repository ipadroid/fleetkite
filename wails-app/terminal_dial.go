package main

import (
	"context"
	"errors"
	"log"
	"net"
	"syscall"
	"time"

	"github.com/ipadroid/fleetkite/pkg/util"
)

// Retry only initial TCP reachability failures. Keep authentication, host-key,
// proxy and shell failures visible, and never retry after a session has started.
func retryTerminalDial(ctx context.Context, dial func(context.Context) (*util.SSHClient, string, error), delays []time.Duration) (*util.SSHClient, string, error) {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		client, endpoint, err := dial(ctx)
		if err == nil || attempt >= len(delays) || !retryableTerminalDial(err) {
			return client, endpoint, err
		}
		if canceled := ctx.Err(); canceled != nil {
			return nil, endpoint, canceled
		}
		log.Printf("SSH terminal initial network retry attempt=%d", attempt+1)
		timer := time.NewTimer(delays[attempt])
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, endpoint, ctx.Err()
		case <-timer.C:
		}
	}
}

func retryableTerminalDial(err error) bool {
	stage := util.SSHErrorStage(err)
	if stage != "" && stage != "network" && stage != "dns" {
		return false
	}
	var op *net.OpError
	if !errors.As(err, &op) || op.Op != "dial" {
		return false
	}
	// An unavailable route or neighbour can recover as the local virtual network
	// wakes. Do not mask permanent DNS failures, refused ports or long timeouts.
	return errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH)
}
