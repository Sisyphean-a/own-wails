package main

import (
	"context"
	"embed"
	"fmt"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"os"
	"path/filepath"
	"sync/atomic"

	"ringmods/internal/stutter"
)

//go:embed all:frontend/dist
var assets embed.FS

const stutterMode = "--stutter"

func main() {
	if len(os.Args) > 1 && os.Args[1] == stutterMode {
		if err := stutter.Run(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		panic("找不到 LOCALAPPDATA")
	}
	app := &App{
		exe:    filepath.Join(local, "Programs/garyttierney/me3/bin/me3.exe"),
		source: filepath.Join(local, "garyttierney/me3/config/profiles/eldenring-4mods.me3"),
		home:   filepath.Join(local, "RingMods"),
	}
	var dirty atomic.Bool
	err := wails.Run(&options.App{
		Title: "赐福 · 艾尔登法环模组管理", Width: 1160, Height: 740, MinWidth: 1100, MinHeight: 700,
		BackgroundColour:   options.NewRGB(11, 18, 32),
		AssetServer:        &assetserver.Options{Assets: assets},
		DragAndDrop:        &options.DragAndDrop{EnableFileDrop: true},
		SingleInstanceLock: &options.SingleInstanceLock{UniqueId: "f68612cb-e5e3-4cf2-bcff-de9f0ab47378"},
		OnStartup: func(ctx context.Context) {
			app.ctx = ctx
			runtime.EventsOn(ctx, "config:dirty", func(v ...interface{}) {
				if len(v) == 1 {
					dirty.Store(v[0] == true)
				}
			})
		},
		OnBeforeClose: func(ctx context.Context) bool {
			if dirty.Load() {
				answer, e := runtime.MessageDialog(ctx, runtime.MessageDialogOptions{Type: runtime.QuestionDialog, Title: "退出模组管理", Message: "配置尚未保存，放弃修改并退出？", Buttons: []string{"Yes", "No"}, DefaultButton: "No", CancelButton: "No"})
				if e != nil || answer != "Yes" {
					return true
				}
			}
			// 确认退出后一直持锁到进程结束，避免在窗口销毁前又开始恢复。
			if !app.restoreMu.TryLock() {
				_, _ = runtime.MessageDialog(ctx, runtime.MessageDialogOptions{Type: runtime.WarningDialog, Title: "正在恢复存档", Message: "请等存档恢复完成后再退出。"})
				return true
			}
			return false
		},
		OnShutdown: func(context.Context) {
			app.mu.Lock()
			defer app.mu.Unlock()
			if app.pending != nil {
				if err := os.RemoveAll(app.pending.dir); err != nil {
					fmt.Fprintln(os.Stderr, err)
				}
			}
		},
		Bind: []interface{}{app},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
}

func (a *App) Pick(folder bool) (string, error) {
	if folder {
		return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择模组目录"})
	}
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择模组", Filters: []runtime.FileFilter{{DisplayName: "模组压缩包、插件或资源", Pattern: "*.zip;*.7z;*.rar;*.dll;*.dcx;*.bin"}}})
}
