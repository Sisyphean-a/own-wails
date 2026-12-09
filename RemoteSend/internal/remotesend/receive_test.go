package remotesend

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func waitReceiver(t *testing.T, e *Engine, events <-chan Snapshot) Snapshot {
	t.Helper()
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case s := <-events:
			if s.Challenge != nil {
				if err := e.Resolve(Answer{OperationID: s.OperationID, ChallengeID: s.Challenge.ID, Decision: "accept"}); err != nil {
					t.Fatal(err)
				}
			}
			if s.State == "browsing" {
				return s
			}
			if Terminal(s.State) {
				t.Fatalf("获取连接失败：%+v", s)
			}
		case <-timeout.C:
			t.Fatal("获取连接超时")
		}
	}
}

func TestReceiveRealFileAndLocalConflict(t *testing.T) {
	for _, decision := range []string{"new", "skip", "overwrite"} {
		t.Run(decision, func(t *testing.T) {
			fixture, store, server := batchFixture(t)
			remote, local := t.TempDir(), t.TempDir()
			name := "报告.txt"
			if err := os.WriteFile(filepath.Join(remote, name), []byte("remote content"), 0600); err != nil {
				t.Fatal(err)
			}
			if decision != "new" {
				if err := os.WriteFile(filepath.Join(local, name), []byte("old content"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			events := make(chan Snapshot, 128)
			engine := NewEngine(store, func(s Snapshot) { events <- s })
			defer engine.CancelWait()
			if _, err := engine.OpenReceiver(server, local); err != nil {
				t.Fatal(err)
			}
			browsing := waitReceiver(t, engine, events)
			page, err := engine.ReadDirectory(BrowserReadInput{OperationID: browsing.OperationID, Path: filepath.ToSlash(remote)})
			if err != nil {
				t.Fatal(err)
			}
			if len(page.Entries) != 1 || !page.Entries[0].Selectable {
				t.Fatalf("未列出可获取文件：%+v", page)
			}
			if err = engine.ReceiveFile(ReceiveInput{browsing.OperationID, page.Entries[0].Path}); err != nil {
				t.Fatal(err)
			}
			conflicts := 0
			final := waitOperation(t, engine, events, func(s Snapshot) Answer {
				if s.Challenge.Kind == "file_conflict" {
					conflicts++
					return Answer{Decision: decision}
				}
				return acceptOnly(s)
			})
			if final.State != "completed" {
				t.Fatalf("获取失败：%+v", final)
			}
			got, err := os.ReadFile(filepath.Join(local, name))
			want := "remote content"
			if decision == "skip" {
				want = "old content"
			}
			if err != nil || string(got) != want {
				t.Fatalf("本地内容错误：%q %v", got, err)
			}
			expected := 0
			if decision != "new" {
				expected = 1
			}
			if conflicts != expected {
				t.Fatal("同名确认次数错误", conflicts)
			}
			entries, _ := os.ReadDir(local)
			if len(entries) != 1 {
				t.Fatal("遗留本地临时文件", entries)
			}
			if fixture.total.Load() != 1 {
				t.Fatal("浏览与获取重复连接")
			}
			waitDisconnected(t, fixture)
		})
	}
}

func TestReceiveRejectsUnlistedAndChangedFile(t *testing.T) {
	_, store, server := batchFixture(t)
	remote, local := t.TempDir(), t.TempDir()
	source := filepath.Join(remote, "test.txt")
	if err := os.WriteFile(source, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	events := make(chan Snapshot, 128)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	defer engine.CancelWait()
	if _, err := engine.OpenReceiver(server, local); err != nil {
		t.Fatal(err)
	}
	browsing := waitReceiver(t, engine, events)
	if err := engine.ReceiveFile(ReceiveInput{browsing.OperationID, filepath.ToSlash(source)}); err == nil {
		t.Fatal("接受了未列出的文件")
	}
	page, err := engine.ReadDirectory(BrowserReadInput{OperationID: browsing.OperationID, Path: filepath.ToSlash(remote)})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(source, []byte("changed size"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = engine.ReceiveFile(ReceiveInput{browsing.OperationID, page.Entries[0].Path}); err != nil {
		t.Fatal(err)
	}
	final := waitOperation(t, engine, events, acceptOnly)
	if final.State != "failed" || final.Error.Code != "REMOTE_SOURCE_CHANGED" {
		t.Fatalf("远端改变未拒绝：%+v", final)
	}
	entries, _ := os.ReadDir(local)
	if len(entries) != 0 {
		t.Fatal("远端改变仍写入本地")
	}
}

func TestDownloadDirectoryCommitDoesNotFollowLinksOrClobber(t *testing.T) {
	dir := t.TempDir()
	target, err := openDownloadDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	for _, name := range []string{"../escape", "a:b", "CON", "bad.", "a\\b", "file\x00"} {
		if validDownloadName(name) {
			t.Fatal("接受危险文件名", name)
		}
	}
	if err = os.Mkdir(filepath.Join(dir, "folder"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = target.target("folder"); err == nil {
		t.Fatal("允许覆盖本地目录")
	}
	if err = os.WriteFile(filepath.Join(dir, "exists.txt"), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	temp, err := target.create()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = temp.file.Write([]byte("new")); err != nil {
		t.Fatal(err)
	}
	if err = temp.commit("exists.txt", false); err == nil {
		t.Fatal("无覆盖授权替换旧文件")
	}
	if err = temp.cleanup(); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "exists.txt"))
	if string(got) != "old" {
		t.Fatal("旧文件已改变")
	}
}
