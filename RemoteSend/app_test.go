package main

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/xiakn/remotesend/internal/integration"
	core "github.com/xiakn/remotesend/internal/remotesend"
)

type emptyVault struct{}

func (emptyVault) Read(string) (string, bool, error) { return "", false, nil }
func (emptyVault) Write(string, string) error        { return nil }
func (emptyVault) Delete(string) error               { return nil }
func sendingApp(t *testing.T) (*App, core.Server) {
	t.Helper()
	root := t.TempDir()
	store := core.NewStore(root, emptyVault{})
	server := core.Server{ID: core.NewID(), Name: "saved server", Host: "127.0.0.1", Port: 22, Username: "fixture", AuthType: "password", Directories: []core.Directory{}}
	if _, err := store.Save(core.SaveInput{Settings: core.Settings{SchemaVersion: 1, Servers: []core.Server{server}}}); err != nil {
		t.Fatal(err)
	}
	a := &App{launch: core.Launch{Mode: "send", Files: []core.File{core.MakeFile(filepath.Join(root, "missing.txt"))}}, store: store, engine: core.NewEngine(store, nil), browserEngine: core.NewEngine(store, nil), integration: integration.New(root, nil)}
	t.Cleanup(func() { a.shutdown(context.Background()) })
	return a, server
}
func waitSnapshot(t *testing.T, e *core.Engine, predicate func(core.Snapshot) bool) core.Snapshot {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s, err := e.Snapshot("")
		if err == nil && predicate(s) {
			return s
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("操作未进入预期状态")
	return core.Snapshot{}
}
func TestSendBrowserUsesSavedServerAndPreservesUploadForRetry(t *testing.T) {
	a, server := sendingApp(t)
	initial := a.StartTask(core.StartInput{ServerID: server.ID, RemoteDirectory: "/tmp", FileIDs: []string{a.launch.Files[0].ID}})
	if !initial.OK {
		t.Fatalf("启动失败：%+v", initial.Error)
	}
	upload := waitSnapshot(t, a.engine, func(s core.Snapshot) bool { return core.Terminal(s.State) })
	forged := server
	forged.Name = "forged"
	forged.Host = "untrusted.example"
	secret := "should not be used"
	opened := a.OpenDirectoryBrowser(core.TestInput{Server: forged, Secret: &secret})
	if !opened.OK {
		t.Fatalf("发送浏览器不可用：%+v", opened.Error)
	}
	browser := opened.Data.(core.Snapshot)
	if browser.ServerName != server.Name {
		t.Fatal("浏览器信任了页面提交的服务器字段")
	}
	waiting := waitSnapshot(t, a.browserEngine, func(s core.Snapshot) bool { return s.Challenge != nil })
	if waiting.Challenge.Kind != "secret_input" {
		t.Fatalf("没有复用已保存服务器的认证询问：%+v", waiting)
	}
	if a.StartTask(core.StartInput{}).OK {
		t.Fatal("浏览时允许启动上传")
	}
	answer := a.ResolveChallenge(core.Answer{OperationID: waiting.OperationID, ChallengeID: waiting.Challenge.ID, Decision: "cancel"})
	if !answer.OK {
		t.Fatalf("浏览挑战路由错误：%+v", answer.Error)
	}
	if result := a.CloseDirectoryBrowser(browser.OperationID); !result.OK {
		t.Fatalf("关闭浏览器失败：%+v", result.Error)
	}
	after, err := a.engine.Snapshot("")
	if err != nil || !reflect.DeepEqual(after, upload) {
		t.Fatal("浏览覆盖上传文件、结果或重试状态")
	}
	if !a.RetryFailed().OK {
		t.Fatal("关闭浏览后失去原任务重试能力")
	}
}
func TestSendingAppRemembersSelectionAndRejectsDeletedServer(t *testing.T) {
	a, server := sendingApp(t)
	if result := a.RememberSendTarget(core.SendTarget{ServerID: server.ID, RemoteDirectory: "/data/one"}); !result.OK {
		t.Fatal(result.Error)
	}
	bootstrap := a.GetBootstrap().Data.(Bootstrap)
	if bootstrap.SendSelection.LastServerID != server.ID || bootstrap.SendSelection.Directories[server.ID] != "/data/one" {
		t.Fatal("启动数据未恢复上次目标")
	}
	if result := a.OpenDirectoryBrowser(core.TestInput{Server: core.Server{ID: core.NewID()}}); result.OK {
		t.Fatal("发送浏览器接受未保存的服务器")
	}
}
