package remotesend

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestSkipAfterUploadAndCleanupDisconnectReconnectsRemainingFiles(t *testing.T) {
	fixture := newSSHFixture(t)
	store := testStore(t)
	server := fixture.server()
	if err := store.Vault.Write(secretKey(server), fixture.password); err != nil {
		t.Fatal(err)
	}
	remote, local := t.TempDir(), t.TempDir()
	source := filepath.Join(local, "first.bin")
	next := filepath.Join(local, "next.bin")
	if err := os.WriteFile(source, bytes.Repeat([]byte("x"), 128*1024), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(next, []byte("not sent"), 0600); err != nil {
		t.Fatal(err)
	}
	events := make(chan Snapshot, 64)
	failures := make(chan error, 4)
	var engine *Engine
	var createTarget, disconnect sync.Once
	observe := snapshotObserver()
	engine = NewEngine(store, func(s Snapshot) {
		s = observe(s)
		if len(s.Files) > 0 && s.Files[0].BytesSent != "0" {
			createTarget.Do(func() {
				if err := os.WriteFile(filepath.Join(remote, "first.bin"), []byte("external content"), 0600); err != nil {
					failures <- err
				}
			})
		}
		if s.Challenge != nil {
			decision := "accept"
			if s.Challenge.Kind == "file_conflict" {
				decision = "skip"
				disconnect.Do(fixture.disconnect)
			}
			if err := engine.Resolve(Answer{OperationID: s.OperationID, ChallengeID: s.Challenge.ID, Decision: decision}); err != nil {
				failures <- err
			}
		}
		events <- s
	})
	defer engine.CancelWait()
	if _, err := engine.Start(server, filepath.ToSlash(remote), []File{MakeFile(source), MakeFile(next)}, false); err != nil {
		t.Fatal(err)
	}
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	var result Snapshot
complete:
	for {
		select {
		case err := <-failures:
			t.Fatal(err)
		case s := <-events:
			if Terminal(s.State) {
				result = s
				break complete
			}
		case <-timer.C:
			t.Fatal("cleanup disconnect test timed out")
		}
	}
	if result.State != "completed" || result.Files[0].State != "skipped" || result.Files[1].State != "success" || result.ReconnectAttempt != 1 {
		t.Fatalf("connection failure during cleanup was ignored: %+v", result)
	}
	if len(result.Cleanup) != 1 {
		t.Fatal("orphaned temporary file was not reported")
	}
	b, err := os.ReadFile(filepath.Join(remote, "first.bin"))
	if err != nil || string(b) != "external content" {
		t.Fatal("skip modified externally created target")
	}
	if _, err = os.Stat(filepath.Join(remote, "next.bin")); err != nil {
		t.Fatal("later file was not sent after network recovery")
	}
}

func TestCleanupLocationsSurviveRetryAndNewOperation(t *testing.T) {
	store := testStore(t)
	events := make(chan Snapshot, 64)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	defer engine.CancelWait()
	first := testServer()
	files := []File{{ID: NewID(), LocalPath: filepath.Join(t.TempDir(), "missing"), State: "failed"}}
	if _, err := engine.begin("upload", first, "/uploads", files, func(context.Context) error {
		engine.rememberCleanup(0, first, "/uploads/first.part")
		return Failure("FILE_TRANSFER_FAILED", "fixture failure")
	}); err != nil {
		t.Fatal(err)
	}
	before := waitOperation(t, engine, events, func(Snapshot) Answer { t.Fatal("unexpected challenge"); return Answer{} })
	if len(before.Cleanup) != 1 {
		t.Fatal("cleanup failure not retained")
	}
	// Rule: 无效文件重试不会连接服务器，但仍必须保留上次的副作用位置。
	if _, err := engine.Retry(first); err != nil {
		t.Fatal(err)
	}
	retried := waitOperation(t, engine, events, func(Snapshot) Answer { t.Fatal("unreadable file should not connect"); return Answer{} })
	if len(retried.Cleanup) != 1 || retried.Cleanup[0].Path != "/uploads/first.part" {
		t.Fatal("retry discarded earlier cleanup path")
	}
	second := testServer()
	second.Host = "other.example"
	second.Name = "另一个目标"
	if _, err := engine.begin("upload", second, "/uploads", files, func(context.Context) error {
		engine.rememberCleanup(0, second, "/uploads/second.part")
		engine.rememberCleanup(0, second, "/uploads/second.part")
		return Failure("FILE_TRANSFER_FAILED", "second fixture failure")
	}); err != nil {
		t.Fatal(err)
	}
	after := waitOperation(t, engine, events, func(Snapshot) Answer { t.Fatal("unexpected challenge"); return Answer{} })
	if len(after.Cleanup) != 2 {
		t.Fatalf("missing or duplicate cleanup records: %+v", after.Cleanup)
	}
	if after.Cleanup[0].Endpoint == after.Cleanup[1].Endpoint {
		t.Fatal("old server identity overwritten by retry target")
	}
	if len(before.Cleanup) != 1 {
		t.Fatal("older snapshot mutated")
	}
	after.Cleanup[0].Path = "caller change"
	current, _ := engine.Snapshot("")
	if current.Cleanup[0].Path != "/uploads/first.part" {
		t.Fatal("caller mutated retained cleanup state")
	}
}
