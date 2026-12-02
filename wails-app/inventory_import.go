package main

import (
	"fmt"

	"github.com/ipadroid/fleetkite/sdk"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// PickAndPreviewInventoryImport 打开桌面文件选择器并对所选离线清单做只读预览。
func (a *App) PickAndPreviewInventoryImport(format string) (*sdk.InventoryImportPreview, error) {
	if a.sdk == nil || a.ctx == nil {
		return nil, fmt.Errorf("desktop application not initialized")
	}
	filename, err := wailsRuntime.OpenFileDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: "Import Host Inventory",
		Filters: []wailsRuntime.FileFilter{
			{DisplayName: "Inventory / SSH Config", Pattern: "*.yml;*.yaml;*.ini;*.hosts;*.conf;config;*"},
			{DisplayName: "All Files", Pattern: "*"},
		},
	})
	if err != nil || filename == "" {
		return nil, err
	}
	return a.PreviewInventoryImportFile(filename, format)
}

// PreviewInventoryImportFile 对指定路径的离线主机清单文件做只读预览。
func (a *App) PreviewInventoryImportFile(filename string, format string) (*sdk.InventoryImportPreview, error) {
	if a.sdk == nil || a.ctx == nil {
		return nil, fmt.Errorf("desktop application not initialized")
	}
	return a.sdk.Inventory().PreviewInventoryImportFile(a.ctx, filename, sdk.InventoryImportFormat(format))
}

// ConfirmInventoryImport 在用户确认后事务性持久化离线清单中的可导入条目。
func (a *App) ConfirmInventoryImport(req sdk.InventoryImportConfirmRequest) (sdk.InventoryImportResult, error) {
	if a.sdk == nil || a.ctx == nil {
		return sdk.InventoryImportResult{}, fmt.Errorf("desktop application not initialized")
	}
	return a.sdk.Inventory().ConfirmInventoryImport(a.ctx, req)
}
