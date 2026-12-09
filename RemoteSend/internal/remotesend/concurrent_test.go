package remotesend

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestConcurrentSmallFilesKeepConflictsAndEventState(t *testing.T) {
	fixture, store, server := batchFixture(t)
	fixture.streamWrap.Store(func(stream io.ReadWriteCloser) io.ReadWriteCloser { return delaySFTPReplies(stream, time.Millisecond) })
	local, remote := t.TempDir(), t.TempDir()
	files := make([]File, 12)
	for i := range files {
		name := strconv.Itoa(i) + ".bin"
		if err := os.WriteFile(filepath.Join(local, name), []byte("new"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(remote, name), []byte("old"), 0600); err != nil {
			t.Fatal(err)
		}
		files[i] = MakeFile(filepath.Join(local, name))
	}
	events := make(chan Snapshot, 256)
	observe := snapshotObserver()
	var previous Snapshot
	var deltas, fullFiles int
	engine := NewEngine(store, func(s Snapshot) {
		if s.FilesDelta {
			deltas++
			if s.BaseRevision != previous.Revision {
				t.Errorf("差量事件链断裂：base=%d previous=%d", s.BaseRevision, previous.Revision)
			}
			if len(s.Files) != 0 {
				t.Error("进度差量重复发送完整列表")
			}
		} else {
			fullFiles += len(s.Files)
		}
		previous = observe(s)
		events <- previous
	})
	defer engine.CancelWait()
	if _, err := engine.Start(server, filepath.ToSlash(remote), files, false); err != nil {
		t.Fatal(err)
	}
	conflicts := map[string]bool{}
	final := waitOperation(t, engine, events, func(s Snapshot) Answer {
		if s.Challenge.Kind == "file_conflict" {
			p := s.Challenge.Details["remotePath"]
			if conflicts[p] {
				t.Fatal("同一文件重复询问冲突", p)
			}
			conflicts[p] = true
			return Answer{Decision: "skip"}
		}
		return acceptOnly(s)
	})
	if final.State != "completed" || len(conflicts) != len(files) || final.Progress.SkippedItems != len(files) || final.Progress.SentBytes != "0" || deltas == 0 {
		t.Fatalf("并发冲突或进度结果丢失：%+v", final)
	}
	if fullFiles > len(files)*3 {
		t.Fatalf("全量文件重复广播：%d", fullFiles)
	}
	for _, f := range final.Files {
		content, err := os.ReadFile(filepath.Join(remote, f.Name))
		if err != nil || !bytes.Equal(content, []byte("old")) || f.State != "skipped" {
			t.Fatal("跳过覆盖了旧文件", f.Name, err)
		}
	}
	if fixture.total.Load() != 1 {
		t.Fatal("小文件并发创建了多个 SSH 连接")
	}
}

func TestConcurrentChallengeCancellationReleasesConnection(t *testing.T) {
	fixture, store, server := batchFixture(t)
	local, remote := t.TempDir(), t.TempDir()
	var files []File
	for i := 0; i < fileWorkers; i++ {
		name := strconv.Itoa(i) + ".bin"
		if err := os.WriteFile(filepath.Join(local, name), []byte("new"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(remote, name), []byte("old"), 0600); err != nil {
			t.Fatal(err)
		}
		files = append(files, MakeFile(filepath.Join(local, name)))
	}
	events := make(chan Snapshot, 256)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	defer engine.CancelWait()
	if _, err := engine.Start(server, filepath.ToSlash(remote), files, false); err != nil {
		t.Fatal(err)
	}
	var final Snapshot
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	for final.OperationID == "" {
		select {
		case s := <-events:
			if s.Challenge != nil && s.State != "cancelling" {
				if s.Challenge.Kind == "file_conflict" {
					if err := engine.Cancel(s.OperationID); err != nil {
						t.Fatal(err)
					}
				} else if s.State != "cancelling" {
					if err := engine.Resolve(Answer{OperationID: s.OperationID, ChallengeID: s.Challenge.ID, Decision: "accept"}); err != nil {
						t.Fatal(err)
					}
				}
			}
			if Terminal(s.State) {
				final = s
			}
		case <-timeout.C:
			t.Fatal("并发挑战取消未退出")
		}
	}
	if final.State != "cancelled" || final.ReconnectAttempt != 0 {
		t.Fatalf("取消被当成重连：%+v", final)
	}
	waitDisconnected(t, fixture)
	for _, f := range files {
		got, err := os.ReadFile(filepath.Join(remote, f.Name))
		if err != nil || string(got) != "old" {
			t.Fatal("取消冲突后写入了旧目标", f.Name)
		}
	}
}
