package main

import (
	core "github.com/xiakn/remotesend/internal/remotesend"
	"testing"
)

func TestReceiverUsesLaunchDirectoryAndSavedServer(t *testing.T) {
	app, server := sendingApp(t)
	app.launch = core.Launch{Mode: "receive", LocalDirectory: t.TempDir(), Files: []core.File{}}
	bootstrap := app.GetBootstrap().Data.(Bootstrap)
	if bootstrap.Mode != "receive" || bootstrap.LocalDirectory != app.launch.LocalDirectory {
		t.Fatal("获取窗口没有取得 Shell 请求的本地目录")
	}
	if app.OpenReceiver(core.NewID()).OK {
		t.Fatal("接受了未保存的服务器")
	}
	opened := app.OpenReceiver(server.ID)
	if !opened.OK {
		t.Fatal(opened.Error)
	}
	waiting := waitSnapshot(t, app.engine, func(s core.Snapshot) bool { return s.Challenge != nil })
	if waiting.Kind != "receive" || waiting.ServerID != server.ID || waiting.Challenge.Kind != "secret_input" {
		t.Fatalf("获取未使用保存的服务器认证：%+v", waiting)
	}
	if app.OpenReceiver(server.ID).OK {
		t.Fatal("允许并发打开第二个获取连接")
	}
	if !app.ResolveChallenge(core.Answer{OperationID: waiting.OperationID, ChallengeID: waiting.Challenge.ID, Decision: "cancel"}).OK {
		t.Fatal("获取挑战未路由到所属 Engine")
	}
	waitSnapshot(t, app.engine, func(s core.Snapshot) bool { return core.Terminal(s.State) })
	app.launch.Mode = "manage"
	if app.ReceiveFile(core.ReceiveInput{}).OK || app.OpenReceiver(server.ID).OK {
		t.Fatal("管理窗口接受获取任务")
	}
}
