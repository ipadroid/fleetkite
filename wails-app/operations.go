package main

import (
	"context"
	"fmt"

	"github.com/ipadroid/fleetkite/sdk"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

func (a *App) DiscoverAssets(cidr string, port int) (sdk.DiscoveryResult, error) {
	return a.sdk.Inventory().DiscoverPorts(a.ctx, cidr, port)
}

func (a *App) GetHostProfile(hostID int64) (*sdk.HostProfile, error) {
	return a.sdk.Inventory().GetHostProfile(a.ctx, hostID)
}

func (a *App) CollectHostProfile(hostID int64) (*sdk.HostProfile, error) {
	return a.sdk.Inventory().CollectHostProfile(a.ctx, hostID)
}

func (a *App) ImportDiscoveredAssets(candidates []sdk.DiscoveryCandidate, user string) (sdk.AssetImportResult, error) {
	return a.sdk.Inventory().ImportDiscoveredAssets(a.ctx, candidates, user)
}

func (a *App) StartAdHocCommand(ids []int64, command string) (int64, error) {
	return a.sdk.Runner().StartAdHoc(a.ctx, ids, command, func(p sdk.Progress) {
		a.emitEvent("execution:progress", p)
	})
}

func (a *App) CheckReadOnlyInspectionHostKeys(ids []int64) ([]sdk.AssetHostKeyStatus, error) {
	if a.sdk == nil {
		return nil, fmt.Errorf("SDK not initialized")
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return a.sdk.Runner().CheckAssetHostKeys(ctx, ids)
}

func (a *App) TrustReadOnlyInspectionHostKeys(items []sdk.AssetHostKeyTrustInput) error {
	if a.sdk == nil {
		return fmt.Errorf("SDK not initialized")
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return a.sdk.Runner().TrustAssetHostKeys(ctx, items)
}

func (a *App) StartReadOnlyInspection(ids []int64) (int64, error) {
	if a.sdk == nil {
		return 0, fmt.Errorf("SDK not initialized")
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return a.sdk.Runner().StartReadOnlyInspection(ctx, ids, func(p sdk.Progress) {
		a.emitEvent("execution:progress", p)
	})
}

func (a *App) ExportExecutionReport(id int64) (string, error) {
	path, err := wailsRuntime.SaveFileDialog(a.ctx, wailsRuntime.SaveDialogOptions{
		Title: fmt.Sprintf("FleetKite · #%d", id), DefaultFilename: fmt.Sprintf("fleetkite-execution-%d.html", id),
		Filters: []wailsRuntime.FileFilter{{DisplayName: "HTML", Pattern: "*.html"}},
	})
	if err != nil || path == "" {
		return "", err
	}
	return path, a.sdk.Executions().WriteExecutionRecord(a.ctx, path, id)
}
