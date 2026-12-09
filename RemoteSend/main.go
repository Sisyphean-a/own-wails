package main

import (
	"embed"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	core "github.com/xiakn/remotesend/internal/remotesend"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	root, err := core.DataRoot()
	if err != nil {
		core.NativeError("无法打开应用数据目录：" + err.Error())
		os.Exit(1)
	}
	launch, err := core.ParseLaunch(os.Args[1:], root)
	if err != nil {
		core.NativeError(err.Error())
		os.Exit(1)
	}
	app := newApp(root, launch)
	width, height, minW, minH := 1100, 700, 1100, 700
	if launch.Mode == "send" || launch.Mode == "receive" {
		width, height, minW, minH = 760, 620, 640, 480
	}
	opts := &options.App{
		Title: "发送到远程服务器", Width: width, Height: height, MinWidth: minW, MinHeight: minH,
		BackgroundColour: options.NewRGB(11, 18, 32),
		AssetServer:      &assetserver.Options{Assets: assets},
		OnStartup:        app.startup, OnBeforeClose: app.beforeClose, OnShutdown: app.shutdown,
		Bind:    []interface{}{app},
		Windows: &windows.Options{Theme: windows.Dark},
	}
	if launch.Mode == "receive" {
		opts.Title = "从远程服务器获取文件"
	}
	if launch.Mode == "manage" {
		sid, err := core.UserSID()
		if err != nil {
			core.NativeError(err.Error())
			os.Exit(1)
		}
		opts.SingleInstanceLock = &options.SingleInstanceLock{UniqueId: "RemoteSend.Manage." + sid, OnSecondInstanceLaunch: func(_ options.SecondInstanceData) {
			if app.ctx != nil {
				wruntime.WindowUnminimise(app.ctx)
				wruntime.Show(app.ctx)
			}
		}}
	}
	if err = wails.Run(opts); err != nil {
		core.NativeError("启动窗口失败：" + err.Error())
		os.Exit(1)
	}
}
