package remotesend

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSendAgainReusesConnectionAndStartsFreshSelection(t *testing.T) {
	fixture, store, server := batchFixture(t)
	events := make(chan Snapshot, 256)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	defer engine.CancelWait()
	source := filepath.Join(t.TempDir(), "report.txt")
	if err := os.WriteFile(source, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	files := []File{MakeFile(source)}
	first, second := t.TempDir(), t.TempDir()
	if _, err := engine.Start(server, filepath.ToSlash(first), files, false); err != nil {
		t.Fatal(err)
	}
	previous := waitOperation(t, engine, events, acceptOnly)
	if previous.State != "completed" || previous.Files[0].State != "success" {
		t.Fatalf("首次发送失败：%+v", previous)
	}
	if err := os.WriteFile(source, []byte("updated contents"), 0600); err != nil {
		t.Fatal(err)
	}
	// Rule: 已认证连接无需重新读取凭据；再次发送重新扫描来源，不复用上次文件状态。
	if err := store.Vault.Delete(secretKey(server)); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Start(server, filepath.ToSlash(second), files, false); err != nil {
		t.Fatal(err)
	}
	final := waitOperation(t, engine, events, func(s Snapshot) Answer {
		t.Fatalf("同服务器继续发送不应再次认证：%+v", s.Challenge)
		return Answer{}
	})
	if final.State != "completed" || final.Files[0].State != "success" || final.OperationID == previous.OperationID {
		t.Fatalf("再次发送未建立独立任务：%+v", final)
	}
	for path, want := range map[string]string{filepath.Join(first, "report.txt"): "first", filepath.Join(second, "report.txt"): "updated contents"} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("目标内容错误：%s = %q，%v", path, got, err)
		}
	}
	if fixture.total.Load() != 1 {
		t.Fatalf("同一服务器重复连接：%d", fixture.total.Load())
	}
	engine.CancelWait()
	waitDisconnected(t, fixture)
}

func TestSendAgainChangedEndpointReleasesOldConnection(t *testing.T) {
	first, store, server := batchFixture(t)
	second := newSSHFixture(t)
	events := make(chan Snapshot, 256)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	defer engine.CancelWait()
	source := filepath.Join(t.TempDir(), "report.txt")
	if err := os.WriteFile(source, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, fixture := range []*sshFixture{first, second} {
		// Rule: 即使服务器 ID 相同，端点变化也必须重新连接并确认主机身份。
		next := fixture.server()
		next.ID = server.ID
		if _, err := engine.Start(next, filepath.ToSlash(t.TempDir()), []File{MakeFile(source)}, false); err != nil {
			t.Fatal(err)
		}
		final := waitOperation(t, engine, events, acceptOnly)
		if final.State != "completed" || final.Files[0].State != "success" {
			t.Fatalf("发送失败：%+v", final)
		}
	}
	waitDisconnected(t, first)
	if first.total.Load() != 1 || second.total.Load() != 1 {
		t.Fatal("未使用正确的服务器连接")
	}
	engine.CancelWait()
	waitDisconnected(t, second)
}

func TestSendAgainDisconnectedSessionReconnects(t *testing.T) {
	fixture, store, server := batchFixture(t)
	events := make(chan Snapshot, 256)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	defer engine.CancelWait()
	source := filepath.Join(t.TempDir(), "report.txt")
	if err := os.WriteFile(source, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := engine.Start(server, filepath.ToSlash(t.TempDir()), []File{MakeFile(source)}, false); err != nil {
			t.Fatal(err)
		}
		final := waitOperation(t, engine, events, acceptOnly)
		if final.State != "completed" || final.Files[0].State != "success" || final.ReconnectAttempt != i {
			t.Fatalf("失效连接未通过原重连流程恢复：%+v", final)
		}
		if i == 0 {
			fixture.disconnect()
			waitDisconnected(t, fixture)
		}
	}
	if fixture.total.Load() != 2 {
		t.Fatalf("重连数量错误：%d", fixture.total.Load())
	}
}

func TestSendAgainRechecksLocalHostTrust(t *testing.T) {
	fixture, store, server := batchFixture(t)
	events := make(chan Snapshot, 256)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	defer engine.CancelWait()
	source := filepath.Join(t.TempDir(), "report.txt")
	if err := os.WriteFile(source, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Start(server, filepath.ToSlash(t.TempDir()), []File{MakeFile(source)}, false); err != nil {
		t.Fatal(err)
	}
	if final := waitOperation(t, engine, events, acceptOnly); final.State != "completed" {
		t.Fatalf("首次发送失败：%+v", final)
	}
	if err := os.Remove(engine.trustPath()); err != nil {
		t.Fatal(err)
	}
	remote := t.TempDir()
	if _, err := engine.Start(server, filepath.ToSlash(remote), []File{MakeFile(source)}, false); err != nil {
		t.Fatal(err)
	}
	final := waitOperation(t, engine, events, acceptOnly)
	if final.State != "failed" || final.Error == nil || final.Error.Code != "HOST_UNKNOWN" {
		t.Fatalf("复用连接绕过了当前主机信任：%+v", final)
	}
	if _, err := os.Stat(filepath.Join(remote, "report.txt")); !os.IsNotExist(err) {
		t.Fatal("主机信任失效后仍写入目标", err)
	}
	waitDisconnected(t, fixture)
}
