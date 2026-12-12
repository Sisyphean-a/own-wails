package main

import (
	"GistSync/snapshot"
	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	core "github.com/xiakn/remotesend/internal/remotesend"
	"io"
	"os"
)

type syncSession struct {
	file         core.RemoteFile
	id, password string
}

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
func (a *App) ExportSettings(ids []string, password string, plain, keys bool) core.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	if e := a.configurationTransferAllowed(); e != nil {
		return core.ResultOf(nil, e)
	}
	b, e := a.store.Export(ids, password, plain, keys)
	if e != nil {
		return core.ResultOf(nil, e)
	}
	ext := "rsenc"
	if password == "" {
		ext = "rsconfig"
	}
	if plain {
		ext = "json"
	}
	p, e := wruntime.SaveFileDialog(a.ctx, wruntime.SaveDialogOptions{Title: "导出 RemoteSend 配置", DefaultFilename: "RemoteSend-config." + ext, Filters: []wruntime.FileFilter{{DisplayName: "RemoteSend 配置", Pattern: "*." + ext}}})
	if e != nil || p == "" {
		return core.ResultOf("", e)
	}
	return core.ResultOf(p, core.AtomicWrite(p, b))
}
func (a *App) openTransfer(password string) (*core.Transfer, error) {
	p, e := wruntime.OpenFileDialog(a.ctx, wruntime.OpenDialogOptions{Title: "导入配置", Filters: []wruntime.FileFilter{{DisplayName: "RemoteSend 配置", Pattern: "*.rsconfig;*.rsenc;*.json"}}})
	if e != nil || p == "" {
		return nil, e
	}
	f, e := os.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	data, e := io.ReadAll(io.LimitReader(f, core.MaxSettingsTransferBytes+1))
	if e != nil {
		return nil, e
	}
	t, err := a.store.PlanFile(data, password)
	if err != nil && core.AsFault(err).Code == "ARCHIVE_LOCKED" {
		a.lockedImport = data
	}
	return t, err
}
func (a *App) PreviewTransfer(mode, password, token, id string, keys bool) core.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	if e := a.configurationTransferAllowed(); e != nil {
		return core.ResultOf(nil, e)
	}
	a.transfer = nil
	a.pendingSync = nil
	var t *core.Transfer
	var e error
	if mode != "unlock" {
		a.lockedImport = nil
	}
	switch mode {
	case "unlock":
		if len(a.lockedImport) == 0 {
			return core.ResultOf(nil, core.Failure("INVALID_INPUT", "请重新选择文件"))
		}
		t, e = a.store.PlanFile(a.lockedImport, password)
		if e == nil {
			a.lockedImport = nil
		}
	case "import":
		t, e = a.openTransfer(password)
	case "restore":
		t, e = a.store.PlanRestore()
	case "sync":
		var file *snapshot.File
		file, e = snapshot.Open(token, id, "remotesend.rsenc")
		if e == nil {
			t, e = a.store.PlanSync(a.ctx, file, id, password, keys)
			if e == nil {
				a.pendingSync = &syncSession{file, id, password}
			}
		}
	default:
		return core.ResultOf(nil, core.Failure("INVALID_INPUT", "请选择迁移方式"))
	}
	if e != nil || t == nil {
		return core.ResultOf(nil, e)
	}
	a.transfer = t
	return core.Success(t.Preview())
}
func (a *App) CancelTransfer(stop bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.transfer = nil
	a.pendingSync = nil
	a.lockedImport = nil
	if stop {
		a.autoSync = nil
	}
}
func (a *App) ApplyTransfer(choices map[string]string, auto bool) core.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	if e := a.configurationTransferAllowed(); e != nil {
		return core.ResultOf(nil, e)
	}
	st, e := a.store.Apply(a.ctx, a.transfer, choices)
	if e != nil {
		return core.ResultOf(nil, e)
	}
	a.autoSync = nil
	if auto {
		a.autoSync = a.pendingSync
	}
	a.transfer = nil
	a.pendingSync = nil
	return core.Success(st)
}
func (a *App) AutoTransfer() core.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	if e := a.configurationTransferAllowed(); e != nil {
		return core.ResultOf(nil, e)
	}
	s := a.autoSync
	if s == nil || a.transfer != nil {
		return core.ResultOf(nil, core.Failure("SYNC_PAUSED", "请重新确认同步设置"))
	}
	t, e := a.store.PlanSync(a.ctx, s.file, s.id, s.password, false)
	if e != nil {
		return core.ResultOf(nil, e)
	}
	if !t.AutoAllowed() {
		return core.ResultOf(nil, core.Failure("SYNC_PAUSED", "有冲突、删除或私钥待确认，请手动同步"))
	}
	st, e := a.store.Apply(a.ctx, t, nil)
	return core.ResultOf(st, e)
}
func (a *App) CheckSettings() core.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	if e := a.configurationTransferAllowed(); e != nil {
		return core.ResultOf(nil, e)
	}
	msg, e := a.store.Check()
	return core.ResultOf(msg, e)
}
