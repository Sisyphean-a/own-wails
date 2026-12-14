package remotesend

import (
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
)

// Flow: 不同子目录的文件填满窗口才交付句柄，用协议屏障证明并发，不依赖计时。
type openWindowStream struct {
	io.ReadWriteCloser
	mu              sync.Mutex
	incoming        []byte
	pending         [][]byte
	released        bool
	active, maximum int
}

func (s *openWindowStream) Read(p []byte) (int, error) {
	n, err := s.ReadWriteCloser.Read(p)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.incoming = append(s.incoming, p[:n]...)
	for len(s.incoming) >= 4 {
		length := int(binary.BigEndian.Uint32(s.incoming[:4])) + 4
		if len(s.incoming) < length {
			break
		}
		if length >= 5 && s.incoming[4] == 4 {
			s.active--
		}
		s.incoming = s.incoming[length:]
	}
	return n, err
}
func (s *openWindowStream) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(p) >= 5 && p[4] == 102 {
		s.active++
		if s.active > s.maximum {
			s.maximum = s.active
		}
		if !s.released {
			s.pending = append(s.pending, append([]byte{}, p...))
			if len(s.pending) < fileWorkers {
				return len(p), nil
			}
			s.released = true
			for _, packet := range s.pending {
				if _, err := s.ReadWriteCloser.Write(packet); err != nil {
					return 0, err
				}
			}
			s.pending = nil
			return len(p), nil
		}
	}
	return s.ReadWriteCloser.Write(p)
}

func TestSmallFileConcurrencyUsesBoundedSingleConnection(t *testing.T) {
	fixture, store, server := batchFixture(t)
	windows := make(chan *openWindowStream, 1)
	fixture.streamWrap.Store(func(stream io.ReadWriteCloser) io.ReadWriteCloser {
		window := &openWindowStream{ReadWriteCloser: stream}
		windows <- window
		return window
	})
	local, remote := t.TempDir(), t.TempDir()
	var files []File
	for i := 0; i < fileWorkers*3; i++ {
		dir := filepath.Join(local, strconv.Itoa(i))
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "doc.txt")
		if err := os.WriteFile(p, []byte("payload"), 0600); err != nil {
			t.Fatal(err)
		}
		files = append(files, MakeFile(dir))
	}
	events := make(chan Snapshot, 256)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	defer engine.CancelWait()
	if _, err := engine.Start(server, filepath.ToSlash(remote), files, false); err != nil {
		t.Fatal(err)
	}
	final := waitOperation(t, engine, events, acceptOnly)
	if final.State != "completed" || final.Progress.SucceededFiles != len(files) {
		t.Fatalf("并发屏障未通过：%+v", final)
	}
	window := <-windows
	window.mu.Lock()
	active, maximum := window.active, window.maximum
	window.mu.Unlock()
	if maximum != fileWorkers || active != 0 || fixture.total.Load() != 1 {
		t.Fatalf("连接/打开文件无界或未释放：maximum=%d active=%d connections=%d", maximum, active, fixture.total.Load())
	}
	for _, f := range files {
		got, err := os.ReadFile(filepath.Join(remote, f.Name, "doc.txt"))
		if err != nil || string(got) != "payload" {
			t.Fatal("并发文件内容错误", f.Name, err)
		}
	}
}

func TestDuplicateTargetsRemainOrderedWithinBatch(t *testing.T) {
	_, store, server := batchFixture(t)
	first, second, remote := t.TempDir(), t.TempDir(), t.TempDir()
	var files []File
	for i, local := range []string{first, second} {
		p := filepath.Join(local, "same.txt")
		if err := os.WriteFile(p, []byte(strconv.Itoa(i)), 0600); err != nil {
			t.Fatal(err)
		}
		files = append(files, MakeFile(p))
	}
	events := make(chan Snapshot, 128)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	defer engine.CancelWait()
	if _, err := engine.Start(server, filepath.ToSlash(remote), files, false); err != nil {
		t.Fatal(err)
	}
	conflicts := 0
	final := waitOperation(t, engine, events, func(s Snapshot) Answer {
		if s.Challenge.Kind == "file_conflict" {
			conflicts++
			return Answer{Decision: "skip"}
		}
		return acceptOnly(s)
	})
	if final.State != "completed" || final.Files[0].State != "success" || final.Files[1].State != "skipped" || conflicts != 1 {
		t.Fatalf("相同目标被并发抢占或乱序：%+v", final)
	}
	got, err := os.ReadFile(filepath.Join(remote, "same.txt"))
	if err != nil || string(got) != "0" {
		t.Fatal("同名文件未保留先前内容", err)
	}
}
