package remotesend

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Rule: 使用真实 SSH/SFTP，仅丢弃 rename 的成功回包，复现远端提交完成但客户端未收到确认。
type lostCommitStream struct {
	io.ReadWriteCloser
	mu       sync.Mutex
	incoming []byte
	renames  map[uint32]bool
	drop     func()
}

func (s *lostCommitStream) Read(p []byte) (int, error) {
	n, err := s.ReadWriteCloser.Read(p)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.incoming = append(s.incoming, p[:n]...)
	for len(s.incoming) >= 4 {
		length := int(binary.BigEndian.Uint32(s.incoming[:4])) + 4
		if len(s.incoming) < length {
			break
		}
		packet := s.incoming[:length]
		if len(packet) >= 9 && (packet[4] == 18 || packet[4] == 200) {
			s.renames[binary.BigEndian.Uint32(packet[5:9])] = true
		}
		s.incoming = s.incoming[length:]
	}
	return n, err
}
func (s *lostCommitStream) Write(p []byte) (int, error) {
	s.mu.Lock()
	drop := len(p) >= 13 && p[4] == 101 && binary.BigEndian.Uint32(p[9:13]) == 0 && s.renames[binary.BigEndian.Uint32(p[5:9])]
	s.mu.Unlock()
	if drop {
		s.drop()
		return 0, io.ErrClosedPipe
	}
	return s.ReadWriteCloser.Write(p)
}
func batchFixture(t testing.TB) (*sshFixture, *Store, Server) {
	t.Helper()
	fixture := newSSHFixture(t)
	store := testStore(t)
	server := fixture.server()
	if err := store.Vault.Write(secretKey(server), fixture.password); err != nil {
		t.Fatal(err)
	}
	return fixture, store, server
}
func acceptOnly(s Snapshot) Answer { return Answer{Decision: "accept"} }
func TestTenFoldersOneHundredDocumentsAndEmptyDirectory(t *testing.T) {
	fixture, store, server := batchFixture(t)
	local, remote := t.TempDir(), t.TempDir()
	roots := []File{}
	for i := 0; i < 10; i++ {
		folder := filepath.Join(local, "文档"+strconv.Itoa(i))
		if err := os.MkdirAll(filepath.Join(folder, "nested", "empty"), 0700); err != nil {
			t.Fatal(err)
		}
		for j := 0; j < 10; j++ {
			if err := os.WriteFile(filepath.Join(folder, "nested", strconv.Itoa(j)+".md"), []byte("# 文档"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		roots = append(roots, MakeFile(folder))
	}
	// Rule: 重叠选择只扫描一次，保留上层文件夹结构，不扁平化或重复写入。
	roots = append([]File{MakeFile(filepath.Join(local, "文档0", "nested", "0.md"))}, roots...)
	events := make(chan Snapshot, 2048)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	defer engine.CancelWait()
	if _, err := engine.Start(server, filepath.ToSlash(remote), roots, false); err != nil {
		t.Fatal(err)
	}
	final := waitOperation(t, engine, events, acceptOnly)
	if final.State != "completed" || final.Progress.TotalFiles != 100 || final.Progress.SucceededFiles != 100 || final.Progress.TotalDirectories != 30 {
		t.Fatalf("目录任务统计错误：%+v", final.Progress)
	}
	for _, f := range final.Files {
		if f.State != "success" {
			t.Fatalf("未成功：%+v", f)
		}
	}
	for i := 0; i < 10; i++ {
		if b, err := os.ReadFile(filepath.Join(remote, "文档"+strconv.Itoa(i), "nested", "0.md")); err != nil || string(b) != "# 文档" {
			t.Fatal("层级或内容未保留", err)
		}
		if info, err := os.Stat(filepath.Join(remote, "文档"+strconv.Itoa(i), "nested", "empty")); err != nil || !info.IsDir() {
			t.Fatal("空目录未保留", err)
		}
	}
	if fixture.total.Load() != 1 {
		t.Fatal("健康批次没有复用单连接")
	}
	if final.Progress.SentBytes != final.Progress.TotalBytes {
		t.Fatal("完成字节进度不一致")
	}
}
func TestNetworkDropRestartsOnlyIncompleteFile(t *testing.T) {
	fixture, store, server := batchFixture(t)
	server.RememberSecret = false
	local, remote := t.TempDir(), t.TempDir()
	first := filepath.Join(local, "first.md")
	large := filepath.Join(local, "large.md")
	_ = os.WriteFile(first, []byte("completed"), 0600)
	content := bytes.Repeat([]byte("x"), 2*1024*1024)
	_ = os.WriteFile(large, content, 0600)
	var once sync.Once
	events := make(chan Snapshot, 256)
	observe := snapshotObserver()
	engine := NewEngine(store, func(s Snapshot) {
		s = observe(s)
		if len(s.Files) == 2 && s.Files[1].State == "uploading" && s.Files[1].BytesSent != "0" {
			once.Do(fixture.disconnect)
		}
		events <- s
	})
	defer engine.CancelWait()
	if _, err := engine.Start(server, filepath.ToSlash(remote), []File{MakeFile(first), MakeFile(large)}, false); err != nil {
		t.Fatal(err)
	}
	secretPrompts := 0
	final := waitOperation(t, engine, events, func(s Snapshot) Answer {
		if s.Challenge.Kind == "secret_input" {
			secretPrompts++
			return Answer{Decision: "provide", Secret: fixture.password}
		}
		if s.Challenge.Kind == "file_conflict" {
			t.Fatal("重连不应重传已成功文件")
		}
		return acceptOnly(s)
	})
	if secretPrompts != 1 {
		t.Fatal("网络重连反复询问同一任务的密码")
	}

	if final.State != "completed" || final.Files[0].State != "success" || final.Files[1].State != "success" || final.ReconnectAttempt != 1 {
		t.Fatalf("未恢复：%+v", final)
	}
	actual, err := os.ReadFile(filepath.Join(remote, "large.md"))
	if err != nil || !bytes.Equal(actual, content) {
		t.Fatal("重传内容错误", err)
	}
	if fixture.total.Load() != 2 {
		t.Fatal("重连次数不符")
	}
}
func TestCommitLostReplyVerifiedWithoutOverwrite(t *testing.T) {
	for _, mismatch := range []bool{false, true} {
		t.Run(strconv.FormatBool(mismatch), func(t *testing.T) {
			fixture, store, server := batchFixture(t)
			local, remote := t.TempDir(), t.TempDir()
			source := filepath.Join(local, "doc.md")
			_ = os.WriteFile(source, []byte("expected content"), 0600)
			var once sync.Once
			fixture.streamWrap.Store(func(stream io.ReadWriteCloser) io.ReadWriteCloser {
				return &lostCommitStream{ReadWriteCloser: stream, renames: map[uint32]bool{}, drop: func() {
					once.Do(func() {
						if mismatch {
							_ = os.WriteFile(filepath.Join(remote, "doc.md"), []byte("other content!!!"), 0600)
						}
						fixture.disconnect()
					})
				}}
			})
			events := make(chan Snapshot, 256)
			engine := NewEngine(store, func(s Snapshot) { events <- s })
			defer engine.CancelWait()
			if _, err := engine.Start(server, filepath.ToSlash(remote), []File{MakeFile(source)}, false); err != nil {
				t.Fatal(err)
			}
			final := waitOperation(t, engine, events, func(s Snapshot) Answer {
				if s.Challenge.Kind == "file_conflict" {
					t.Fatal("未知提交不应自动询问覆盖或重写")
				}
				return acceptOnly(s)
			})
			if final.ReconnectAttempt != 1 {
				t.Fatalf("未触发提交断线：%+v", final)
			}
			if mismatch {
				if final.Files[0].State != "failed" || final.Files[0].Error.Code != "COMMIT_UNKNOWN" {
					t.Fatal("内容不同却当作成功")
				}
				b, _ := os.ReadFile(filepath.Join(remote, "doc.md"))
				if string(b) != "other content!!!" {
					t.Fatal("核实改写了远端内容")
				}
				if _, err := engine.Retry(server); err != nil {
					t.Fatal(err)
				}
				retried := waitOperation(t, engine, events, func(s Snapshot) Answer { t.Fatal("未知提交的手动重试仍只能只读核实"); return Answer{} })
				if retried.Files[0].Error == nil || retried.Files[0].Error.Code != "COMMIT_UNKNOWN" {
					t.Fatal("重试丢失未知提交状态")
				}
				// Rule: 重试期间本地文件发生变化，也只核实原上传摘要，不能重写远端。
				_ = os.WriteFile(source, []byte("changed locally"), 0600)
				if _, err := engine.Retry(server); err != nil {
					t.Fatal(err)
				}
				retried = waitOperation(t, engine, events, func(s Snapshot) Answer { t.Fatal("本地变化不能放行未知提交覆盖"); return Answer{} })
				if retried.Files[0].State != "failed" {
					t.Fatal("本地变化导致未知提交误报成功")
				}
			} else if final.Files[0].State != "success" || final.Files[0].Error != nil || len(final.Cleanup) != 0 {
				t.Fatalf("一致提交未确认：%+v", final)
			}
		})
	}
}
func TestReconnectBudgetAndCancellation(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(strconv.FormatBool(cancel), func(t *testing.T) {
			fixture, store, server := batchFixture(t)
			local, remote := t.TempDir(), t.TempDir()
			source := filepath.Join(local, "doc.md")
			_ = os.WriteFile(source, bytes.Repeat([]byte("x"), 128*1024), 0600)
			var once sync.Once
			events := make(chan Snapshot, 256)
			var engine *Engine
			observe := snapshotObserver()
			engine = NewEngine(store, func(s Snapshot) {
				s = observe(s)
				if len(s.Files) > 0 && s.Files[0].State == "uploading" && s.Files[0].BytesSent != "0" {
					once.Do(func() { fixture.stopListening(); fixture.disconnect() })
				}
				if cancel && s.State == "reconnecting" {
					_ = engine.Cancel(s.OperationID)
				}
				events <- s
			})
			defer engine.CancelWait()
			started := time.Now()
			if _, err := engine.Start(server, filepath.ToSlash(remote), []File{MakeFile(source)}, false); err != nil {
				t.Fatal(err)
			}
			final := waitOperation(t, engine, events, acceptOnly)
			if cancel {
				if final.State != "cancelled" || time.Since(started) > 5*time.Second {
					t.Fatal("重连等待不能及时取消")
				}
			} else if final.State != "failed" || final.ReconnectAttempt != 3 || final.Error.Code != "CONNECTION_LOST" {
				t.Fatalf("重连未按预算停止：%+v", final)
			}
		})
	}
}
func TestLocalAndRemoteLinksNotTraversed(t *testing.T) {
	fixture, store, server := batchFixture(t)
	_ = fixture
	local, remote, outside := t.TempDir(), t.TempDir(), t.TempDir()
	folder := filepath.Join(local, "docs")
	_ = os.Mkdir(folder, 0700)
	_ = os.WriteFile(filepath.Join(folder, "safe.md"), []byte("safe"), 0600)
	if err := os.Symlink(outside, filepath.Join(folder, "linked")); err != nil {
		t.Skip("当前用户无符号链接权限：", err)
	}
	events := make(chan Snapshot, 128)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	defer engine.CancelWait()
	if _, err := engine.Start(server, filepath.ToSlash(remote), []File{MakeFile(folder)}, false); err != nil {
		t.Fatal(err)
	}
	final := waitOperation(t, engine, events, acceptOnly)
	found := false
	for _, f := range final.Files {
		if strings.HasSuffix(f.RelativePath, "/linked") {
			found = true
			if f.State != "failed" {
				t.Fatal("本地链接被跟随")
			}
		}
	}
	if !found {
		t.Fatal("未显示链接失败")
	}
}
