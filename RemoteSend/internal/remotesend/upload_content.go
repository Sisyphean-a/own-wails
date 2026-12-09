package remotesend

import (
	"context"
	"hash"
	"io"
	"sync"
)

const (
	uploadPacketSize = 32 * 1024
	uploadWindow     = 16
)

var uploadBuffers = sync.Pool{New: func() any { return new([uploadPacketSize]byte) }}

// Guarantee: 顺序读取并计算摘要，按偏移并发写入；只计服务器已确认字节，全部写完才交还提交层。
func uploadContent(ctx context.Context, remote io.WriterAt, source io.Reader, size int64, digest hash.Hash, progress func(int64)) (int64, error) {
	workers := int64(uploadWindow)
	packets := size / uploadPacketSize
	if size%uploadPacketSize != 0 {
		packets++
	}
	if packets < workers {
		workers = packets
	}
	if workers < 1 {
		workers = 1
	}
	var sourceMu, progressMu sync.Mutex
	var next, sent int64
	var firstErr error
	var eof bool
	var group sync.WaitGroup
	for i := int64(0); i < workers; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			buffer := uploadBuffers.Get().(*[uploadPacketSize]byte)
			defer uploadBuffers.Put(buffer)
			for {
				sourceMu.Lock()
				if firstErr == nil {
					firstErr = ctx.Err()
				}
				if firstErr != nil || eof {
					sourceMu.Unlock()
					return
				}
				n, readErr := io.ReadFull(source, buffer[:])
				offset := next
				next += int64(n)
				if readErr == io.EOF || readErr == io.ErrUnexpectedEOF {
					eof = true
				} else if readErr != nil {
					firstErr = readErr
				}
				if n > 0 {
					_, _ = digest.Write(buffer[:n])
				}
				sourceMu.Unlock()
				if n == 0 {
					return
				}
				written, writeErr := remote.WriteAt(buffer[:n], offset)
				if writeErr == nil && written != n {
					writeErr = io.ErrShortWrite
				}
				if written > 0 {
					progressMu.Lock()
					sent += int64(written)
					progress(sent)
					progressMu.Unlock()
				}
				if writeErr != nil {
					sourceMu.Lock()
					if firstErr == nil {
						firstErr = writeErr
					}
					sourceMu.Unlock()
					return
				}
			}
		}()
	}
	group.Wait()
	return sent, firstErr
}
