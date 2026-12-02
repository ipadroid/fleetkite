package plugins

import (
	"context"
	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func transferSecurity(ctx context.Context) *config.TransferSecurityConfig {
	security, _ := ctx.Value(plugin.ContextKeyTransferSecurity).(*config.TransferSecurityConfig)
	return security
}
