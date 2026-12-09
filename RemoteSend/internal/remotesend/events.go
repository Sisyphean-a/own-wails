package remotesend

import (
	"sort"
	"time"
)

const progressInterval = 200 * time.Millisecond

// Rule: 完整列表只用于初始、扫描替换、终态和主动快照；普通进度携带文件差量。
func (e *Engine) enqueueLocked(full bool) bool {
	if e.emit == nil {
		return false
	}
	if e.fileTimer != nil {
		e.fileTimer.Stop()
		e.fileTimer = nil
	}
	s := e.snapshot
	s.Progress = e.progress.snapshot()
	s.Cleanup = append([]CleanupArtifact{}, e.cleanup...)
	s.LocalCleanup = append([]string{}, e.localCleanup...)
	s.LocalLinks = append([]LocalLink{}, s.LocalLinks...)
	if full || s.Kind != "upload" {
		s.Files = append([]File{}, s.Files...)
	} else {
		s.Files = nil
		s.FilesDelta = true
		s.BaseRevision = e.publishedRevision
		indexes := make([]int, 0, len(e.dirtyFiles))
		for index := range e.dirtyFiles {
			indexes = append(indexes, index)
		}
		sort.Ints(indexes)
		s.FileUpdates = make([]FileUpdate, 0, len(indexes))
		for _, index := range indexes {
			s.FileUpdates = append(s.FileUpdates, FileUpdate{Index: index, File: e.snapshot.Files[index]})
		}
	}
	clear(e.dirtyFiles)
	e.publishedRevision = s.Revision
	e.events = append(e.events, s)
	if e.emitting {
		return false
	}
	e.emitting = true
	return true
}

// Guarantee: 按锁内捕获顺序交付；回调可重入取消/回答，不持有状态锁或发送锁。
func (e *Engine) drainEvents() {
	for {
		e.mu.Lock()
		if len(e.events) == 0 {
			e.emitting = false
			e.mu.Unlock()
			return
		}
		s := e.events[0]
		e.events[0] = Snapshot{}
		e.events = e.events[1:]
		e.mu.Unlock()
		e.emit(s)
	}
}

func (e *Engine) scheduleFilesLocked() {
	if e.emit == nil || e.fileTimer != nil {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(progressInterval, func() {
		e.mu.Lock()
		if e.fileTimer != timer {
			e.mu.Unlock()
			return
		}
		drain := e.enqueueLocked(false)
		e.mu.Unlock()
		if drain {
			e.drainEvents()
		}
	})
	e.fileTimer = timer
}

func (e *Engine) replaceFiles(files []File) {
	e.mu.Lock()
	e.snapshot.Files = files
	e.snapshot.ScannedItems = len(files)
	e.snapshot.State = "connecting"
	e.progress.reset(files)
	e.snapshot.Revision++
	drain := e.enqueueLocked(true)
	e.mu.Unlock()
	if drain {
		e.drainEvents()
	}
}

func (e *Engine) file(index int, fn func(*File)) {
	e.mu.Lock()
	old := e.snapshot.Files[index]
	e.progress.add(old, -1)
	fn(&e.snapshot.Files[index])
	current := e.snapshot.Files[index]
	e.progress.add(current, 1)
	e.snapshot.Revision++
	if e.dirtyFiles == nil {
		e.dirtyFiles = make(map[int]struct{})
	}
	e.dirtyFiles[index] = struct{}{}
	// Effect: 每个任务首次收到多块文件的写确认立即可见；其余文件与进度统一合并。
	immediate := !e.earlyProgress && old.BytesSent == "0" && current.BytesSent != "0" && current.SizeBytes != nil && current.State == "uploading"
	if immediate {
		immediate = fileSize(current) > uploadPacketSize
	}
	drain := false
	if immediate {
		e.earlyProgress = true
		drain = e.enqueueLocked(false)
	} else {
		e.scheduleFilesLocked()
	}
	e.mu.Unlock()
	if drain {
		e.drainEvents()
	}
}

func (e *Engine) readFile(index int) File {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.snapshot.Files[index]
}

func (e *Engine) operationID() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.snapshot.OperationID
}
