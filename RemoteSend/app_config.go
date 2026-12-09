package main

import (
	"io"
	"os"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	core "github.com/xiakn/remotesend/internal/remotesend"
)

func (a *App) configurationTransferAllowed() error {
	if a.launch.Mode != "manage" || a.closing {
		return core.Failure("INVALID_INPUT", "请在管理窗口导入或导出配置")
	}
	if a.dirty {
		return core.Failure("UNSAVED", "请先保存或放弃当前修改，再导入或导出配置")
	}
	if a.busy() || a.integration.Busy() {
		return core.Failure("TASK_BUSY", "请先结束当前连接、浏览或菜单操作")
	}
	return nil
}

func (a *App) ExportSettings() core.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.configurationTransferAllowed(); err != nil {
		return core.ResultOf(nil, err)
	}
	b, err := a.store.ExportSettings()
	if err != nil {
		return core.ResultOf(nil, err)
	}
	path, err := wruntime.SaveFileDialog(a.ctx, wruntime.SaveDialogOptions{
		Title: "导出 RemoteSend 配置", DefaultFilename: "RemoteSend-config.json",
		Filters: []wruntime.FileFilter{{DisplayName: "RemoteSend 配置 (*.json)", Pattern: "*.json"}},
	})
	if err != nil {
		return core.ResultOf(nil, core.Failure("CONFIG_EXPORT_FAILED", "无法打开导出对话框"))
	}
	if path == "" {
		return core.Success("")
	}
	if err = core.AtomicWrite(path, b); err != nil {
		return core.ResultOf(nil, core.Failure("CONFIG_EXPORT_FAILED", "配置导出失败，请检查目标位置是否可写"))
	}
	return core.Success(path)
}

func (a *App) ReadSettingsImport() core.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.configurationTransferAllowed(); err != nil {
		return core.ResultOf(nil, err)
	}
	path, err := wruntime.OpenFileDialog(a.ctx, wruntime.OpenDialogOptions{
		Title: "导入 RemoteSend 配置", Filters: []wruntime.FileFilter{{DisplayName: "RemoteSend 配置 (*.json)", Pattern: "*.json"}},
	})
	if err != nil {
		return core.ResultOf(nil, core.Failure("CONFIG_IMPORT_FAILED", "无法打开导入对话框"))
	}
	if path == "" {
		return core.Success(nil)
	}
	f, err := os.Open(path)
	if err != nil {
		return core.ResultOf(nil, core.Failure("CONFIG_IMPORT_FAILED", "无法读取所选配置文件"))
	}
	defer f.Close()
	// Rule: 外部 JSON 解析前限制为 4 MiB，避免误选大文件耗尽桌面进程内存。
	b, err := io.ReadAll(io.LimitReader(f, core.MaxSettingsTransferBytes+1))
	if err != nil {
		return core.ResultOf(nil, core.Failure("CONFIG_IMPORT_FAILED", "读取配置文件失败"))
	}
	if len(b) > core.MaxSettingsTransferBytes {
		return core.ResultOf(nil, core.Failure("CONFIG_IMPORT_INVALID", "配置文件超过 4 MiB，无法导入"))
	}
	settings, err := core.DecodeSettingsExport(b)
	return core.ResultOf(settings, err)
}

func (a *App) ImportSettings(settings core.Settings) core.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.configurationTransferAllowed(); err != nil {
		return core.ResultOf(nil, err)
	}
	merged, err := a.store.ImportSettings(settings)
	return core.ResultOf(merged, err)
}
