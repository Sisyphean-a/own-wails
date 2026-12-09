package remotesend

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"sync"
	"testing"
	"time"
)

type gatedUploadWriter struct {
	mu      sync.Mutex
	data    []byte
	entered chan struct{}
	release chan struct{}
	active  int
	maximum int
	failure error
}

func (w *gatedUploadWriter) WriteAt(p []byte, off int64) (int, error) {
	w.mu.Lock()
	w.active++
	if w.active > w.maximum {
		w.maximum = w.active
	}
	w.mu.Unlock()
	w.entered <- struct{}{}
	<-w.release
	w.mu.Lock()
	defer w.mu.Unlock()
	w.active--
	if w.failure != nil && off == 0 {
		return 0, w.failure
	}
	copy(w.data[int(off):], p)
	return len(p), nil
}

func TestUploadContentWindowDigestAndPartialFailure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "complete", true: "write-error"}[fail], func(t *testing.T) {
			content := bytes.Repeat([]byte("0123456789abcdef"), uploadPacketSize*2)
			writer := &gatedUploadWriter{data: make([]byte, len(content)), entered: make(chan struct{}, 64), release: make(chan struct{})}
			if fail {
				writer.failure = io.ErrClosedPipe
			}
			hash := sha256.New()
			type uploadResult struct {
				sent int64
				err  error
			}
			finished := make(chan uploadResult, 1)
			var last int64
			go func() {
				sent, err := uploadContent(context.Background(), writer, bytes.NewReader(content), int64(len(content)), hash, func(sent int64) {
					if sent < last {
						panic("确认字节倒退")
					}
					last = sent
				})
				finished <- uploadResult{sent, err}
			}()
			var releaseOnce sync.Once
			release := func() { releaseOnce.Do(func() { close(writer.release) }) }
			t.Cleanup(release)
			timeout := time.NewTimer(5 * time.Second)
			defer timeout.Stop()
			for range uploadWindow {
				select {
				case <-writer.entered:
				case <-timeout.C:
					t.Fatal("在途请求没有达到固定窗口")
				}
			}
			release()
			result := <-finished
			if writer.maximum != uploadWindow || writer.active != 0 || result.sent != last {
				t.Fatalf("窗口无界或退出仍有写入：maximum=%d active=%d confirmed=%d returned=%d", writer.maximum, writer.active, last, result.sent)
			}
			if fail {
				if !errors.Is(result.err, io.ErrClosedPipe) || result.sent >= int64(len(content)) {
					t.Fatal("写失败伪装为完整上传", result)
				}
			} else {
				wantHash := sha256.Sum256(content)
				if result.err != nil || !bytes.Equal(writer.data, content) || !bytes.Equal(hash.Sum(nil), wantHash[:]) || result.sent != int64(len(content)) {
					t.Fatal("乱序写入内容、摘要或确认字节不一致", result)
				}
			}
		})
	}
}

func TestUploadContentCancellationAndEmptyFile(t *testing.T) {
	for _, size := range []int{0, 1024 * 1024} {
		ctx, cancel := context.WithCancel(context.Background())
		if size > 0 {
			cancel()
		}
		writer := &gatedUploadWriter{data: make([]byte, size), entered: make(chan struct{}, 64), release: make(chan struct{})}
		close(writer.release)
		sent, err := uploadContent(ctx, writer, bytes.NewReader(make([]byte, size)), int64(size), sha256.New(), func(int64) {})
		cancel()
		if sent != 0 || (size > 0 && !errors.Is(err, context.Canceled)) || (size == 0 && err != nil) || writer.maximum != 0 {
			t.Fatalf("空文件或预先取消发生写入：%d %v", sent, err)
		}
	}
}
