package remotesend

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReceiveReadOnlyTarget(t *testing.T) {
	t.Run("重试覆盖", func(t *testing.T) { retryReadOnly(t, false) })
	t.Run("另存副本", func(t *testing.T) { retryReadOnly(t, true) })
}
func retryReadOnly(t *testing.T, copyFile bool) {
	_, store, server := batchFixture(t)
	local, remote := t.TempDir(), t.TempDir()
	name := "报告.txt"
	dest := filepath.Join(local, name)
	if err := os.WriteFile(dest, []byte("old"), 0400); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dest, 0600)
	if err := os.WriteFile(filepath.Join(remote, name), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	events := make(chan Snapshot, 128)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	defer engine.CancelWait()
	if _, err := engine.OpenReceiver(server, local); err != nil {
		t.Fatal(err)
	}
	opened := waitReceiver(t, engine, events)
	page, err := engine.ReadDirectory(BrowserReadInput{OperationID: opened.OperationID, Path: filepath.ToSlash(remote)})
	if err != nil {
		t.Fatal(err)
	}
	if err = engine.ReceiveFile(ReceiveInput{opened.OperationID, page.Entries[0].Path}); err != nil {
		t.Fatal(err)
	}
	overwrite := func(s Snapshot) Answer {
		if s.Challenge.Kind == "file_conflict" {
			return Answer{Decision: "overwrite"}
		}
		return acceptOnly(s)
	}
	failed := waitOperation(t, engine, events, overwrite)
	if failed.State != "failed" || failed.Error == nil || !strings.Contains(failed.Error.Message, "只读") {
		t.Fatalf("未解释只读冲突：%+v", failed.Error)
	}
	if _, err = engine.RetryReceive(NewID(), server, local, false); err == nil {
		t.Fatal("允许重放旧任务")
	}
	changed := server
	changed.Host = "other.invalid"
	if _, err = engine.RetryReceive(failed.OperationID, changed, local, false); err == nil {
		t.Fatal("服务器变更后仍允许重试")
	}
	if _, err = engine.RetryReceive(failed.OperationID, server, local, false); err != nil {
		t.Fatal(err)
	}
	again := waitOperation(t, engine, events, overwrite)
	if again.State != "failed" || again.OperationID == failed.OperationID {
		t.Fatal("未重新发起获取")
	}
	if !copyFile {
		if err = os.Chmod(dest, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = engine.RetryReceive(again.OperationID, server, local, false); err != nil {
			t.Fatal(err)
		}
		asked := false
		final := waitOperation(t, engine, events, func(s Snapshot) Answer {
			if s.Challenge.Kind == "file_conflict" {
				asked = true
			}
			return overwrite(s)
		})
		data, err := os.ReadFile(dest)
		if !asked || err != nil || string(data) != "new" || final.State != "completed" {
			t.Fatal("重试没有重新确认并覆盖", final, err)
		}
		return
	}
	if _, err = engine.RetryReceive(again.OperationID, server, local, true); err != nil {
		t.Fatal(err)
	}
	copied := waitOperation(t, engine, events, acceptOnly)
	if copied.State != "completed" {
		t.Fatalf("另存失败：%+v", copied)
	}
	for p, want := range map[string]string{dest: "old", copied.Files[0].LocalPath: "new"} {
		got, err := os.ReadFile(p)
		if err != nil || string(got) != want {
			t.Fatal(p, err)
		}
	}
	if entries, err := os.ReadDir(local); err != nil || len(entries) != 2 {
		t.Fatal("遗留临时文件", entries, err)
	}
}
