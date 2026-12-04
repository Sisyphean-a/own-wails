package remotesend

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"
)

func waitBrowser(t *testing.T, e *Engine, events <-chan Snapshot) Snapshot {
	t.Helper()
	current, _ := e.Snapshot("")
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for {
		select {
		case s := <-events:
			if s.OperationID != current.OperationID {
				continue
			}
			if s.Challenge != nil {
				if s.Challenge.Kind != "host_trust" {
					t.Fatalf("unexpected challenge: %+v", s.Challenge)
				}
				if err := e.Resolve(Answer{OperationID: s.OperationID, ChallengeID: s.Challenge.ID, Decision: "accept"}); err != nil {
					t.Fatal(err)
				}
			}
			if s.State == "browsing" {
				return s
			}
			if Terminal(s.State) {
				t.Fatalf("browser failed: %+v", s)
			}
		case <-timer.C:
			e.CancelWait()
			t.Fatal("browser did not become ready")
			return Snapshot{}
		}
	}
}
func waitDisconnected(t *testing.T, f *sshFixture) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if f.active.Load() == 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("browser left SSH connections alive")
}
func TestBrowserReadSelectDeduplicateAndCloseWithoutWriting(t *testing.T) {
	fixture := newSSHFixture(t)
	store := testStore(t)
	server := fixture.server()
	if err := store.Vault.Write(secretKey(server), fixture.password); err != nil {
		t.Fatal(err)
	}
	// Rule: 连接只校验登录字段，不能被尚未填完的常用目录表单阻挡。
	server.Directories = []Directory{{ID: NewID(), Name: "", Path: ""}}
	invalidDefault := NewID()
	server.DefaultDirectoryID = &invalidDefault
	root := t.TempDir()
	for _, p := range []string{"alpha/nested", "beta", "资料"} {
		if err := os.MkdirAll(filepath.Join(root, p), 0700); err != nil {
			t.Fatal(err)
		}
	}
	sentinel := filepath.Join(root, "keep.txt")
	if err := os.WriteFile(sentinel, []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	events := make(chan Snapshot, 128)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	defer engine.CancelWait()
	initial, err := engine.OpenBrowser(TestInput{Server: server})
	if err != nil {
		t.Fatal(err)
	}
	ready := waitBrowser(t, engine, events)
	if ready.OperationID != initial.OperationID || ready.Browser == nil {
		t.Fatal("browser identity missing")
	}
	page, err := engine.ReadDirectory(BrowserReadInput{OperationID: ready.OperationID, Path: filepath.ToSlash(root)})
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, entry := range page.Entries {
		names = append(names, entry.Name)
	}
	if !reflect.DeepEqual(names, []string{"alpha", "beta", "资料"}) {
		t.Fatalf("files leaked or directories omitted: %v", names)
	}
	first, second, nested := page.Entries[0].Path, page.Entries[1].Path, filepath.ToSlash(filepath.Join(root, "alpha", "nested"))
	child, err := engine.ReadDirectory(BrowserReadInput{OperationID: ready.OperationID, Path: first})
	if err != nil || len(child.Entries) != 1 {
		t.Fatalf("cannot enter child: %+v %v", child, err)
	}
	selected, err := engine.ResolveDirectories(BrowserSelectionInput{OperationID: ready.OperationID, Paths: []string{first, first + "/.", second, nested}})
	if err != nil {
		t.Fatal(err)
	}
	if len(selected) != 3 {
		t.Fatalf("selection not deduplicated: %+v", selected)
	}
	ids := map[string]bool{}
	for _, d := range selected {
		if !ValidID(d.ID) || ids[d.ID] || !RemoteAbsolute(d.Path) {
			t.Fatal("invalid selected directory")
		}
		ids[d.ID] = true
	}
	if _, err = engine.ResolveDirectories(BrowserSelectionInput{OperationID: ready.OperationID, Paths: []string{filepath.ToSlash(sentinel)}}); err == nil {
		t.Fatal("regular file accepted as directory")
	}
	if _, err = engine.ReadDirectory(BrowserReadInput{OperationID: ready.OperationID, Path: filepath.ToSlash(filepath.Join(root, "missing"))}); err == nil {
		t.Fatal("invalid directory silently succeeded")
	}
	if _, err = engine.ReadDirectory(BrowserReadInput{OperationID: ready.OperationID, Path: page.Path}); err != nil {
		t.Fatal("failed navigation broke healthy session")
	}
	if _, err = os.Stat(filepath.Join(store.Root, "config.json")); !os.IsNotExist(err) {
		t.Fatal("selection unexpectedly persisted configuration")
	}
	b, _ := os.ReadFile(sentinel)
	if string(b) != "unchanged" {
		t.Fatal("browser wrote a remote file")
	}
	entries, _ := os.ReadDir(root)
	after := []string{}
	for _, entry := range entries {
		after = append(after, entry.Name())
	}
	sort.Strings(after)
	if !reflect.DeepEqual(after, []string{"alpha", "beta", "keep.txt", "资料"}) {
		t.Fatalf("remote tree changed: %v", after)
	}
	if err = engine.CloseBrowser(ready.OperationID); err != nil {
		t.Fatal(err)
	}
	waitDisconnected(t, fixture)
	if engine.Busy() {
		t.Fatal("browser remained busy")
	}
	if _, err = engine.ReadDirectory(BrowserReadInput{OperationID: ready.OperationID, Path: page.Path}); err == nil {
		t.Fatal("closed session still accepted reads")
	}
	// Rule: 关闭选择器不等于退出应用，同一管理窗口仍可再次浏览。
	if _, err = engine.OpenBrowser(TestInput{Server: server}); err != nil {
		t.Fatal(err)
	}
	reopened := waitBrowser(t, engine, events)
	if err = engine.CloseBrowser(ready.OperationID); err == nil {
		t.Fatal("stale close accepted")
	}
	if _, err = engine.ReadDirectory(BrowserReadInput{OperationID: reopened.OperationID, Path: page.Path}); err != nil {
		t.Fatal("stale close interrupted new browser")
	}
	if err = engine.CloseBrowser(reopened.OperationID); err != nil {
		t.Fatal(err)
	}
	waitDisconnected(t, fixture)
}
func TestBrowserDisconnectAndShutdownReleaseSession(t *testing.T) {
	fixture := newSSHFixture(t)
	store := testStore(t)
	server := fixture.server()
	_ = store.Vault.Write(secretKey(server), fixture.password)
	events := make(chan Snapshot, 64)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	if _, err := engine.OpenBrowser(TestInput{Server: server}); err != nil {
		t.Fatal(err)
	}
	waitBrowser(t, engine, events)
	fixture.disconnect()
	ended := waitOperation(t, engine, events, func(s Snapshot) Answer { t.Fatal("disconnection must not auto reconnect"); return Answer{} })
	if ended.State != "failed" || ended.Error == nil || ended.Error.Code != "CONNECTION_LOST" {
		t.Fatalf("disconnection not surfaced: %+v", ended)
	}
	waitDisconnected(t, fixture)
	if _, err := engine.OpenBrowser(TestInput{Server: server}); err != nil {
		t.Fatal(err)
	}
	waitBrowser(t, engine, events)
	engine.CancelWait()
	waitDisconnected(t, fixture)
	if _, err := engine.OpenBrowser(TestInput{Server: server}); err == nil {
		t.Fatal("new connection started after application shutdown")
	}
}
func TestRemoteDirectoryParentPreservesDriveRoot(t *testing.T) {
	for input, want := range map[string]string{"/": "", "/srv": "/", "/srv/app": "/srv", "C:/": "", "C:/Users": "C:/", "/C:/Users": "/C:/"} {
		if got := remoteParent(input); got != want {
			t.Errorf("%q parent=%q want %q", input, got, want)
		}
	}
}
