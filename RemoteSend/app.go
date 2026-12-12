package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"github.com/xiakn/remotesend/internal/integration"
	core "github.com/xiakn/remotesend/internal/remotesend"
)

type Bootstrap struct {
	LocalDirectory string             `json:"localDirectory"`
	Mode           string             `json:"mode"`
	Files          []core.File        `json:"files"`
	Settings       core.Settings      `json:"settings"`
	ConfigError    *core.Fault        `json:"configError"`
	SendSelection  core.SendSelection `json:"sendSelection"`
	SelectionError *core.Fault        `json:"selectionError"`
}
type App struct {
	ctx                   context.Context
	mu                    sync.Mutex
	launch                core.Launch
	store                 *core.Store
	engine                *core.Engine
	browserEngine         *core.Engine
	integration           *integration.Service
	dirty                 bool
	closing               bool
	allowClose            bool
	lastServerID          string
	transfer              *core.Transfer
	lockedImport          []byte
	pendingSync, autoSync *syncSession
}

func newApp(root string, launch core.Launch) *App {
	a := &App{launch: launch, store: core.NewStore(root, core.WindowsVault{})}
	emit := func(s core.Snapshot) {
		if a.ctx != nil {
			wruntime.EventsEmit(a.ctx, "remotesend:operation", s)
		}
	}
	a.engine = core.NewEngine(a.store, emit)
	a.browserEngine = core.NewEngine(a.store, emit)
	a.integration = integration.New(root, func(status integration.Status) {
		if a.ctx != nil {
			wruntime.EventsEmit(a.ctx, "remotesend:integration", status)
		}
	})
	return a
}
func (a *App) startup(ctx context.Context) { a.ctx = ctx }
func (a *App) shutdown(_ context.Context) {
	a.engine.CancelWait()
	a.browserEngine.CancelWait()
	a.integration.Wait()
}
func (a *App) busy() bool { return a.engine.Busy() || a.browserEngine.Busy() }
func (a *App) operationEngine(id string) *core.Engine {
	if _, err := a.browserEngine.Snapshot(id); id != "" && err == nil {
		return a.browserEngine
	}
	return a.engine
}
func (a *App) beforeClose(_ context.Context) bool {
	a.mu.Lock()
	allow := a.allowClose
	a.mu.Unlock()
	if allow {
		return false
	}
	if a.integration.Busy() {
		wruntime.EventsEmit(a.ctx, "remotesend:exit-error", core.Failure("INTEGRATION_BUSY", "菜单集成正在处理，请等待完成后再关闭窗口"))
		return true
	}
	wruntime.EventsEmit(a.ctx, "remotesend:close")
	return true
}
func (a *App) GetBootstrap() core.Result {
	settings, err := a.store.Read()
	if err != nil {
		settings = core.Settings{SchemaVersion: 1, Servers: []core.Server{}}
	}
	selection, selectionErr := a.store.ReadSendSelection()
	return core.Success(Bootstrap{LocalDirectory: a.launch.LocalDirectory, Mode: a.launch.Mode, Files: a.launch.Files, Settings: settings, ConfigError: core.AsFault(err), SendSelection: selection, SelectionError: core.AsFault(selectionErr)})
}
func (a *App) GetIntegrationStatus() core.Result {
	if a.launch.Mode != "manage" {
		return core.ResultOf(nil, core.Failure("INVALID_INPUT", "请在管理窗口检查菜单集成"))
	}
	status, err := a.integration.Status()
	return core.ResultOf(status, err)
}
func (a *App) ChangeIntegration(action string) core.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.launch.Mode != "manage" || a.closing {
		return core.ResultOf(nil, core.Failure("INVALID_INPUT", "请在管理窗口处理菜单集成"))
	}
	if a.busy() {
		return core.ResultOf(nil, core.Failure("TASK_BUSY", "请先结束当前连接或浏览操作"))
	}
	return core.ResultOf(nil, a.integration.Start(action))
}
func (a *App) GetSettings() core.Result { s, err := a.store.Read(); return core.ResultOf(s, err) }
func (a *App) SaveSettings(input core.SaveInput) core.Result {
	if a.launch.Mode != "manage" {
		return core.ResultOf(nil, core.Failure("INVALID_INPUT", "请在管理窗口编辑服务器"))
	}
	settings, err := a.store.Save(input)
	if err == nil {
		a.mu.Lock()
		a.dirty = false
		a.mu.Unlock()
	}
	return core.ResultOf(settings, err)
}
func (a *App) SetDirty(dirty bool) { a.mu.Lock(); a.dirty = dirty; a.mu.Unlock() }
func (a *App) RememberSendTarget(input core.SendTarget) core.Result {
	if a.launch.Mode != "send" {
		return core.ResultOf(nil, core.Failure("INVALID_INPUT", "请在发送窗口选择发送位置"))
	}
	return core.ResultOf(nil, a.store.RememberSendTarget(input))
}
func (a *App) StartTask(input core.StartInput) core.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.browserEngine.Busy() {
		return core.ResultOf(nil, core.Failure("TASK_BUSY", "请先关闭远程目录选择器"))
	}
	if a.launch.Mode != "send" {
		return core.ResultOf(nil, core.Failure("INVALID_INPUT", "请从资源管理器右键发起发送"))
	}
	server, err := a.store.Find(input.ServerID)
	if err != nil {
		return core.ResultOf(nil, err)
	}
	source := map[string]core.File{}
	for _, f := range a.launch.Files {
		source[f.ID] = f
	}
	files := []core.File{}
	seen := map[string]bool{}
	for _, id := range input.FileIDs {
		f, ok := source[id]
		if !ok || seen[id] {
			return core.ResultOf(nil, core.Failure("INVALID_INPUT", "文件选择不属于本次任务或包含重复项"))
		}
		seen[id] = true
		files = append(files, f)
	}
	snapshot, err := a.engine.Start(server, input.RemoteDirectory, files, input.FollowDirectoryLinks)
	if err == nil {
		a.lastServerID = server.ID
	}
	return core.ResultOf(snapshot, err)
}
func (a *App) RetryFailed() core.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.browserEngine.Busy() {
		return core.ResultOf(nil, core.Failure("TASK_BUSY", "请先关闭远程目录选择器"))
	}
	id := a.lastServerID
	server, err := a.store.Find(id)
	if err != nil {
		return core.ResultOf(nil, err)
	}
	snapshot, err := a.engine.Retry(server)
	return core.ResultOf(snapshot, err)
}
func (a *App) TestConnection(input core.TestInput) core.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.browserEngine.Busy() {
		return core.ResultOf(nil, core.Failure("TASK_BUSY", "请先关闭远程目录选择器"))
	}
	if a.launch.Mode != "manage" {
		return core.ResultOf(nil, core.Failure("INVALID_INPUT", "请在管理窗口测试连接"))
	}
	snapshot, err := a.engine.Test(input)
	return core.ResultOf(snapshot, err)
}
func (a *App) OpenDirectoryBrowser(input core.TestInput) core.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closing || a.engine.Busy() {
		return core.ResultOf(nil, core.Failure("TASK_BUSY", "请先结束当前操作"))
	}
	if a.launch.Mode == "send" || a.launch.Mode == "receive" {
		// Rule: 发送和获取窗口只能使用已保存的服务器与凭据。
		server, err := a.store.Find(input.Server.ID)
		if err != nil {
			return core.ResultOf(nil, err)
		}
		input = core.TestInput{Server: server}
	}
	s, err := a.browserEngine.OpenBrowser(input)
	return core.ResultOf(s, err)
}
func (a *App) OpenReceiver(serverID string) core.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closing || a.launch.Mode != "receive" || a.busy() {
		return core.ResultOf(nil, core.Failure("TASK_BUSY", "请先结束当前获取或连接操作"))
	}
	server, err := a.store.Find(serverID)
	if err != nil {
		return core.ResultOf(nil, err)
	}
	snapshot, err := a.engine.OpenReceiver(server, a.launch.LocalDirectory)
	return core.ResultOf(snapshot, err)
}
func (a *App) RetryReceive(operationID string, copyFile bool) core.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closing || a.launch.Mode != "receive" || a.busy() {
		return core.ResultOf(nil, core.Failure("TASK_BUSY", "请先结束当前获取或连接操作"))
	}
	last, err := a.engine.Snapshot(operationID)
	if err != nil {
		return core.ResultOf(nil, err)
	}
	server, err := a.store.Find(last.ServerID)
	if err != nil {
		return core.ResultOf(nil, err)
	}
	next, err := a.engine.RetryReceive(operationID, server, a.launch.LocalDirectory, copyFile)
	return core.ResultOf(next, err)
}
func (a *App) ReceiveFile(input core.ReceiveInput) core.Result {
	if a.launch.Mode != "receive" {
		return core.ResultOf(nil, core.Failure("INVALID_INPUT", "请从文件夹空白处右键打开获取窗口"))
	}
	return core.ResultOf(nil, a.engine.ReceiveFile(input))
}
func (a *App) ReadRemoteDirectory(input core.BrowserReadInput) core.Result {
	page, err := a.operationEngine(input.OperationID).ReadDirectory(input)
	return core.ResultOf(page, err)
}
func (a *App) ResolveRemoteDirectories(input core.BrowserSelectionInput) core.Result {
	directories, err := a.browserEngine.ResolveDirectories(input)
	return core.ResultOf(directories, err)
}
func (a *App) CloseDirectoryBrowser(id string) core.Result {
	return core.ResultOf(nil, a.browserEngine.CloseBrowser(id))
}
func (a *App) UpdateHostTrust(input core.TrustUpdate) core.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.browserEngine.Busy() {
		return core.ResultOf(nil, core.Failure("TASK_BUSY", "请先关闭远程目录选择器"))
	}
	if a.launch.Mode != "manage" {
		return core.ResultOf(nil, core.Failure("INVALID_INPUT", "请在管理窗口核对主机信任"))
	}
	server, err := a.store.Find(input.ServerID)
	if err != nil {
		return core.ResultOf(nil, err)
	}
	snapshot, err := a.engine.Update(server, input)
	return core.ResultOf(snapshot, err)
}
func (a *App) GetOperationSnapshot(id string) core.Result {
	s, err := a.operationEngine(id).Snapshot(id)
	return core.ResultOf(s, err)
}
func (a *App) ResolveChallenge(input core.Answer) core.Result {
	return core.ResultOf(nil, a.operationEngine(input.OperationID).Resolve(input))
}
func (a *App) CancelOperation(id string) core.Result {
	return core.ResultOf(nil, a.operationEngine(id).Cancel(id))
}
func (a *App) OpenManager() core.Result {
	p, err := os.Executable()
	if err != nil {
		return core.ResultOf(nil, err)
	}
	cmd := exec.Command(p, "--manage")
	if err = cmd.Start(); err != nil {
		return core.ResultOf(nil, fmt.Errorf("管理窗口启动失败：%w", err))
	}
	go cmd.Wait()
	return core.Success(nil)
}
func (a *App) DiscoverPrivateKeys() core.Result {
	if a.launch.Mode != "manage" {
		return core.ResultOf(nil, core.Failure("INVALID_INPUT", "请在管理窗口选择本机私钥"))
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return core.ResultOf(nil, err)
	}
	paths, err := core.DiscoverPrivateKeys(home)
	return core.ResultOf(paths, err)
}
func (a *App) SelectPrivateKey() core.Result {
	p, err := wruntime.OpenFileDialog(a.ctx, wruntime.OpenDialogOptions{Title: "选择 SSH 私钥文件"})
	return core.ResultOf(p, err)
}
func (a *App) Exit() core.Result {
	a.mu.Lock()
	if a.integration.Busy() {
		a.mu.Unlock()
		return core.ResultOf(nil, core.Failure("INTEGRATION_BUSY", "请等待菜单集成结束再关闭窗口"))
	}
	if a.closing {
		a.mu.Unlock()
		return core.Success(nil)
	}
	a.closing = true
	a.mu.Unlock()
	go func() {
		a.engine.CancelWait()
		a.browserEngine.CancelWait()
		a.integration.Wait()
		snapshot, err := a.engine.Snapshot("")
		if err == nil {
			paths := []string{}
			for _, p := range snapshot.LocalCleanup {
				paths = append(paths, "本地："+p)
			}
			for _, artifact := range snapshot.Cleanup {
				paths = append(paths, artifact.ServerName+" ["+artifact.Endpoint+"] "+artifact.Path)
			}
			if len(paths) > 0 {
				_, dialogErr := wruntime.MessageDialog(a.ctx, wruntime.MessageDialogOptions{Type: wruntime.WarningDialog, Title: "临时文件未清理", Message: "以下位置尚未确认清理，可按 Ctrl+C 复制此提示：\n" + strings.Join(paths, "\n")})
				if dialogErr != nil {
					a.mu.Lock()
					a.closing = false
					a.mu.Unlock()
					wruntime.EventsEmit(a.ctx, "remotesend:exit-error", core.Failure("CLEANUP_FAILED", "无法显示退出提醒，请先查看待清理位置列表，再重试关闭"))
					return
				}
			}
		}
		a.mu.Lock()
		a.allowClose = true
		a.mu.Unlock()
		wruntime.Quit(a.ctx)
	}()
	return core.Success(nil)
}
