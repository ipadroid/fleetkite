package sdk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/ipadroid/fleetkite/plugins"
)

type HostProfile struct {
	CollectedAt string            `json:"collected_at"`
	Facts       plugins.HostFacts `json:"facts"`
}

func (m *InventoryManager) GetHostProfile(ctx context.Context, id int64) (*HostProfile, error) {
	payload, err := m.store.ReadHostProfile(ctx, id)
	if err != nil || payload == "" {
		return nil, err
	}
	var profile HostProfile
	if err := json.Unmarshal([]byte(payload), &profile); err != nil {
		return nil, err
	}
	return &profile, nil
}

// CollectHostProfile reads facts through the asset's SSH connection.
func (m *InventoryManager) CollectHostProfile(ctx context.Context, id int64) (*HostProfile, error) {
	started := time.Now()
	host, err := m.store.GetHost(id)
	if err != nil {
		return nil, err
	}
	config, err := m.sshConfigForHost(host)
	if err != nil {
		return nil, err
	}
	config.TrustOnFirstUse = true // Match the desktop SSH probe's host key policy.
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	client, err := util.NewSSHClientWithContext(ctx, config)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	stop := context.AfterFunc(ctx, func() { _ = client.Close() })
	defer stop()
	facts, err := plugins.CollectHostFacts(func(command string) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		session, err := client.NewSession()
		if err != nil {
			return "", err
		}
		defer session.Close()
		var output profileCommandOutput
		session.Stdout = &output
		if err := session.Run(command); err != nil {
			return "", err
		}
		if output.truncated {
			return "", errors.New("host facts output exceeded the collection limit")
		}
		return output.buffer.String(), nil
	})
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("collect host profile: %w", err)
	}
	if err != nil {
		return nil, err
	}

	profile := &HostProfile{CollectedAt: time.Now().UTC().Format(time.RFC3339Nano), Facts: facts}
	payload, err := json.Marshal(profile)
	if err != nil {
		return nil, err
	}
	if err := m.store.SaveHostProfile(ctx, id, host.ProfileRevision, started.UnixNano(), facts.OS, string(payload)); err != nil {
		return nil, err
	}
	return profile, nil
}

// The command keeps running after the limit while excess bytes are discarded.
type profileCommandOutput struct {
	buffer    bytes.Buffer
	truncated bool
}

func (o *profileCommandOutput) Write(data []byte) (int, error) {
	const limit = 512 << 10
	keep := min(len(data), limit-o.buffer.Len())
	o.truncated = o.truncated || keep < len(data)
	_, _ = o.buffer.Write(data[:keep])
	return len(data), nil
}
