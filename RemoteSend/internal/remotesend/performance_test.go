package remotesend

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

type delayedReply struct {
	data []byte
	due  time.Time
}
type delayedSFTPStream struct {
	io.ReadWriteCloser
	queue chan delayedReply
	done  chan struct{}
	once  sync.Once
}

// Flow: 响应排队到各自截止时间，可重叠等待，避免把测试网络本身变成串行限速器。
func delaySFTPReplies(stream io.ReadWriteCloser, delay time.Duration) io.ReadWriteCloser {
	s := &delayedSFTPStream{ReadWriteCloser: stream, queue: make(chan delayedReply, 128), done: make(chan struct{})}
	go func() {
		for {
			select {
			case <-s.done:
				return
			case reply := <-s.queue:
				timer := time.NewTimer(time.Until(reply.due))
				select {
				case <-s.done:
					timer.Stop()
					return
				case <-timer.C:
				}
				if _, err := stream.Write(reply.data); err != nil {
					return
				}
			}
		}
	}()
	return &latencyWriter{delayedSFTPStream: s, delay: delay}
}

type latencyWriter struct {
	*delayedSFTPStream
	delay time.Duration
}

func (s *latencyWriter) Write(p []byte) (int, error) {
	reply := delayedReply{append([]byte{}, p...), time.Now().Add(s.delay)}
	select {
	case <-s.done:
		return 0, io.ErrClosedPipe
	case s.queue <- reply:
		return len(p), nil
	}
}
func (s *delayedSFTPStream) Close() error {
	s.once.Do(func() { close(s.done) })
	return s.ReadWriteCloser.Close()
}

func BenchmarkUploadLatency(b *testing.B) {
	for _, fixtureCase := range []struct {
		name        string
		count, size int
	}{
		{"single-1MiB", 1, 1024 * 1024},
		{"small-40x4KiB", 40, 4096},
	} {
		b.Run(fixtureCase.name, func(b *testing.B) {
			for _, delay := range []time.Duration{0, 10 * time.Millisecond} {
				b.Run(delay.String(), func(b *testing.B) {
					fixture, store, server := batchFixture(b)
					if delay > 0 {
						fixture.streamWrap.Store(func(stream io.ReadWriteCloser) io.ReadWriteCloser { return delaySFTPReplies(stream, delay) })
					}
					local := b.TempDir()
					files := make([]File, fixtureCase.count)
					for i := range files {
						p := filepath.Join(local, strconv.Itoa(i)+".bin")
						if err := os.WriteFile(p, bytes.Repeat([]byte("x"), fixtureCase.size), 0600); err != nil {
							b.Fatal(err)
						}
						files[i] = MakeFile(p)
					}
					events := make(chan Snapshot, 4096)
					engine := NewEngine(store, func(s Snapshot) { events <- s })
					defer engine.CancelWait()
					b.SetBytes(int64(fixtureCase.count * fixtureCase.size))
					b.ReportAllocs()
					b.ResetTimer()
					for i := 0; i < b.N; i++ {
						if _, err := engine.Start(server, filepath.ToSlash(b.TempDir()), files, false); err != nil {
							b.Fatal(err)
						}
						final := waitOperation(b, engine, events, acceptOnly)
						if final.State != "completed" || final.Progress.SucceededFiles != fixtureCase.count {
							b.Fatalf("上传失败：%+v", final)
						}
					}
				})
			}
		})
	}
}
