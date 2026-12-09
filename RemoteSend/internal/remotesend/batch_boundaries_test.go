package remotesend

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"golang.org/x/crypto/ssh"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

func TestAuthenticationFailureDoesNotReconnect(t *testing.T) {
	fixture, store, server := batchFixture(t)
	if err := store.Vault.Write(secretKey(server), "incorrect password"); err != nil {
		t.Fatal(err)
	}
	local, remote := t.TempDir(), t.TempDir()
	source := filepath.Join(local, "doc.md")
	_ = os.WriteFile(source, []byte("test"), 0600)
	events := make(chan Snapshot, 128)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	defer engine.CancelWait()
	if _, err := engine.Start(server, filepath.ToSlash(remote), []File{MakeFile(source)}, false); err != nil {
		t.Fatal(err)
	}
	final := waitOperation(t, engine, events, acceptOnly)
	if final.State != "failed" || final.Error.Code != "AUTH_FAILED" || final.ReconnectAttempt != 0 || fixture.total.Load() != 1 {
		t.Fatalf("认证失败被自动重试：%+v", final)
	}
}
func TestRemoteDirectoryConflictLeavesExistingFile(t *testing.T) {
	_, store, server := batchFixture(t)
	local, remote := t.TempDir(), t.TempDir()
	folder := filepath.Join(local, "docs")
	_ = os.Mkdir(folder, 0700)
	_ = os.WriteFile(filepath.Join(folder, "doc.md"), []byte("test"), 0600)
	_ = os.WriteFile(filepath.Join(remote, "docs"), []byte("keep existing"), 0600)
	events := make(chan Snapshot, 128)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	defer engine.CancelWait()
	if _, err := engine.Start(server, filepath.ToSlash(remote), []File{MakeFile(folder)}, false); err != nil {
		t.Fatal(err)
	}
	final := waitOperation(t, engine, events, acceptOnly)
	for _, f := range final.Files {
		if f.State != "failed" {
			t.Fatalf("远端非目录冲突被覆盖：%+v", f)
		}
	}
	content, _ := os.ReadFile(filepath.Join(remote, "docs"))
	if string(content) != "keep existing" {
		t.Fatal("目录冲突删除原文件")
	}
	if final.ReconnectAttempt != 0 {
		t.Fatal("路径错误触发网络重连")
	}
}
func TestTransferProgressCountsOnlyConfirmedAndCurrentBytes(t *testing.T) {
	size := "100"
	files := []File{{State: "success", SizeBytes: &size, BytesSent: "100"}, {State: "uploading", SizeBytes: &size, BytesSent: "30"}, {State: "failed", SizeBytes: &size, BytesSent: "99"}, {State: "skipped", SizeBytes: &size, BytesSent: "100"}, {State: "success", IsDirectory: true}}
	progress := transferProgress(files)
	if progress.TotalFiles != 4 || progress.TotalDirectories != 1 || progress.ProcessedFiles != 3 || progress.SucceededFiles != 1 || progress.TotalBytes != "400" || progress.SentBytes != "130" {
		t.Fatalf("进度将失败/跳过字节冒充完成：%+v", progress)
	}
	huge := "9223372036854775807"
	progress = transferProgress([]File{{SizeBytes: &huge}, {SizeBytes: &huge}})
	if progress.TotalBytes != "18446744073709551614" {
		t.Fatal("批量字节累计溢出")
	}
}
func TestHostKeyChangeDuringReconnectStops(t *testing.T) {
	fixture, store, server := batchFixture(t)
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	local, remote := t.TempDir(), t.TempDir()
	source := filepath.Join(local, "doc.md")
	_ = os.WriteFile(source, make([]byte, 128*1024), 0600)
	events := make(chan Snapshot, 128)
	var once sync.Once
	observe := snapshotObserver()
	engine := NewEngine(store, func(s Snapshot) {
		s = observe(s)
		if len(s.Files) > 0 && s.Files[0].State == "uploading" && s.Files[0].BytesSent != "0" {
			once.Do(func() { fixture.signer.Store(signer); fixture.disconnect() })
		}
		events <- s
	})
	defer engine.CancelWait()
	if _, err := engine.Start(server, filepath.ToSlash(remote), []File{MakeFile(source)}, false); err != nil {
		t.Fatal(err)
	}
	final := waitOperation(t, engine, events, acceptOnly)
	if final.State != "failed" || final.Error.Code != "HOST_KEY_CHANGED" || fixture.total.Load() != 2 {
		t.Fatalf("重连未拒绝指纹变化：%+v", final)
	}
}
func TestDirectoryJunctionCannotEscapeSelection(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	folder := filepath.Join(root, "docs")
	_ = os.Mkdir(folder, 0700)
	link := filepath.Join(folder, "outside")
	if output, err := exec.Command("cmd.exe", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
		t.Skip("无法建立测试联接：", err, string(output))
	}
	defer os.Remove(link)
	_ = os.WriteFile(filepath.Join(outside, "secret.md"), []byte("never included"), 0600)
	store := testStore(t)
	engine := NewEngine(store, nil)
	roots := []File{MakeFile(folder)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	engine.snapshot = Snapshot{OperationID: NewID(), Files: roots}
	if err := engine.scan(ctx, roots); err != nil {
		t.Fatal(err)
	}
	snapshot, _ := engine.Snapshot("")
	found := false
	for _, f := range snapshot.Files {
		if f.LocalPath == link {
			found = true
			if f.State != "failed" {
				t.Fatal("目录联接未被拒绝")
			}
		}
		if filepath.Base(f.LocalPath) == "secret.md" {
			t.Fatal("扫描越出所选文件夹")
		}
	}
	if !found {
		t.Fatal("联接错误未呈现在清单")
	}
}
func TestRemoteDirectoryJunctionNotUsedAsUploadDestination(t *testing.T) {
	_, store, server := batchFixture(t)
	local, remote, outside := t.TempDir(), t.TempDir(), t.TempDir()
	folder := filepath.Join(local, "docs")
	_ = os.Mkdir(folder, 0700)
	_ = os.WriteFile(filepath.Join(folder, "doc.md"), []byte("should not escape"), 0600)
	link := filepath.Join(remote, "docs")
	if output, err := exec.Command("cmd.exe", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
		t.Skip("无法建立测试联接：", err, string(output))
	}
	defer os.Remove(link)
	events := make(chan Snapshot, 128)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	defer engine.CancelWait()
	if _, err := engine.Start(server, filepath.ToSlash(remote), []File{MakeFile(folder)}, true); err != nil {
		t.Fatal(err)
	}
	final := waitOperation(t, engine, events, acceptOnly)
	for _, f := range final.Files {
		if f.State != "failed" {
			t.Fatalf("远端目录联接未被拒绝：%+v", f)
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "doc.md")); !os.IsNotExist(err) {
		t.Fatal("写入了远端链接之外的位置")
	}
}
