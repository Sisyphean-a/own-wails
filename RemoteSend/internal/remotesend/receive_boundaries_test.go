package remotesend

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// Flow: 观察真实 SFTP 读取请求，精确注入取消或断线，不依赖本机传输速度。
type receiveReadStream struct {
	io.ReadWriteCloser
	mu       sync.Mutex
	incoming []byte
	once     sync.Once
	onRead   func()
}

func (s *receiveReadStream) Read(p []byte) (int, error) {
	n, err := s.ReadWriteCloser.Read(p)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.incoming = append(s.incoming, p[:n]...)
	for len(s.incoming) >= 4 {
		length := int(binary.BigEndian.Uint32(s.incoming[:4])) + 4
		if len(s.incoming) < length {
			break
		}
		if length >= 5 && s.incoming[4] == 5 {
			s.once.Do(s.onRead)
		}
		s.incoming = s.incoming[length:]
	}
	return n, err
}
func TestReceiveCancellationAndDisconnectKeepOldFile(t *testing.T) {
	for _, failure := range []string{"cancel", "disconnect"} {
		t.Run(failure, func(t *testing.T) {
			fixture, store, server := batchFixture(t)
			remote, local := t.TempDir(), t.TempDir()
			name := "file.bin"
			if err := os.WriteFile(filepath.Join(remote, name), bytes.Repeat([]byte("x"), 1024*1024), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(local, name), []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			events := make(chan Snapshot, 256)
			engine := NewEngine(store, func(s Snapshot) { events <- s })
			defer engine.CancelWait()
			fixture.streamWrap.Store(func(stream io.ReadWriteCloser) io.ReadWriteCloser {
				return &receiveReadStream{ReadWriteCloser: stream, onRead: func() {
					if failure == "disconnect" {
						fixture.disconnect()
					} else {
						_ = engine.Cancel(engine.operationID())
					}
				}}
			})
			if _, err := engine.OpenReceiver(server, local); err != nil {
				t.Fatal(err)
			}
			ready := waitReceiver(t, engine, events)
			page, err := engine.ReadDirectory(BrowserReadInput{OperationID: ready.OperationID, Path: filepath.ToSlash(remote)})
			if err != nil {
				t.Fatal(err)
			}
			if err = engine.ReceiveFile(ReceiveInput{ready.OperationID, page.Entries[0].Path}); err != nil {
				t.Fatal(err)
			}
			final := waitOperation(t, engine, events, func(s Snapshot) Answer {
				if s.Challenge.Kind == "file_conflict" {
					return Answer{Decision: "overwrite"}
				}
				return acceptOnly(s)
			})
			if failure == "cancel" && final.State != "cancelled" || failure == "disconnect" && final.State != "failed" {
				t.Fatalf("获取故障状态错误：%+v", final)
			}
			got, err := os.ReadFile(filepath.Join(local, name))
			if err != nil || string(got) != "keep" {
				t.Fatal("未完成获取破坏旧文件", err)
			}
			entries, _ := os.ReadDir(local)
			if len(entries) != 1 {
				t.Fatal("取消或断线后遗留临时文件", entries)
			}
			waitDisconnected(t, fixture)
		})
	}
}

func TestDownloadRejectsLocalReparseTarget(t *testing.T) {
	local, outside := t.TempDir(), t.TempDir()
	junction(t, filepath.Join(local, "linked"), outside)
	if d, err := openDownloadDirectory(filepath.Join(local, "linked")); err == nil {
		d.Close()
		t.Fatal("接受链接作为接收目录")
	}
	d, err := openDownloadDirectory(local)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err = d.target("linked"); err == nil {
		t.Fatal("接受覆盖链接目标")
	}
	entries, _ := os.ReadDir(outside)
	if len(entries) != 0 {
		t.Fatal("写入了链接外部目录")
	}
}
