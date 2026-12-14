package remotesend

import (
	"context"
	"errors"
	"sync"
	"time"
)

type Engine struct {
	mu                sync.Mutex
	askMu             sync.Mutex
	progress          progressTotals
	dirtyFiles        map[int]struct{}
	fileTimer         *time.Timer
	events            []Snapshot
	emitting          bool
	publishedRevision uint64
	earlyProgress     bool
	store             *Store
	snapshot          Snapshot
	running           bool
	closed            bool
	browser           *directorySession
	idleUpload        *connection
	idleServer        Server
	cleanup           []CleanupArtifact
	localCleanup      []string
	cancel            context.CancelFunc
	done              chan struct{}
	receive           chan receiveRequest
	lastReceive       receiveAttempt
	pending           chan Answer
	emit              func(Snapshot)
}

func NewEngine(store *Store, emit func(Snapshot)) *Engine { return &Engine{store: store, emit: emit} }
func (e *Engine) copyLocked() Snapshot {
	s := e.snapshot
	s.Files = append([]File{}, s.Files...)
	s.Cleanup = append([]CleanupArtifact{}, e.cleanup...)
	s.LocalCleanup = append([]string{}, e.localCleanup...)
	s.LocalLinks = append([]LocalLink{}, s.LocalLinks...)
	if s.Kind == "upload" || s.Kind == "receive" {
		s.Progress = e.progress.snapshot()
	}
	return s
}
func (e *Engine) Snapshot(id string) (Snapshot, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.snapshot.OperationID == "" || (id != "" && id != e.snapshot.OperationID) {
		return Snapshot{}, Failure("INVALID_INPUT", "找不到此操作")
	}
	return e.copyLocked(), nil
}
func (e *Engine) Busy() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.running }
func (e *Engine) change(fn func(*Snapshot)) {
	e.mu.Lock()
	fn(&e.snapshot)
	if e.snapshot.Challenge != nil && e.snapshot.State != "cancelling" {
		e.snapshot.State = "awaiting_input"
	}
	e.snapshot.Revision++
	drain := e.enqueueLocked(false)
	e.mu.Unlock()
	if drain {
		e.drainEvents()
	}
}
func (e *Engine) begin(kind string, server Server, dir string, files []File, work func(context.Context) error) (Snapshot, error) {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return Snapshot{}, Failure("APP_CLOSING", "窗口正在退出，不能再发起操作")
	}
	if e.running {
		e.mu.Unlock()
		return Snapshot{}, Failure("TASK_BUSY", "当前操作尚未结束")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	e.cancel = cancel
	e.done = done
	e.running = true
	e.snapshot = Snapshot{OperationID: NewID(), Kind: kind, Revision: 1, State: "connecting", ServerID: server.ID, ServerName: server.Name, RemoteDirectory: dir, Files: append([]File{}, files...)}
	e.progress.reset(files)
	e.publishedRevision = 0
	e.earlyProgress = false
	initial := e.copyLocked()
	drain := e.enqueueLocked(true)
	e.mu.Unlock()
	if drain {
		e.drainEvents()
	}
	go func() {
		err := work(ctx)
		cancelled := errors.Is(err, context.Canceled) || ctx.Err() != nil
		e.mu.Lock()
		if err != nil {
			if cancelled {
				e.snapshot.State = "cancelled"
			} else {
				e.snapshot.State = "failed"
				e.snapshot.Error = AsFault(err)
			}
		} else {
			e.snapshot.State = "completed"
		}
		for i := range e.snapshot.Files {
			f := &e.snapshot.Files[i]
			if f.State == "pending" || f.State == "uploading" {
				if cancelled {
					f.State = "cancelled"
				} else {
					f.State = "not_sent"
				}
			}
		}
		e.snapshot.Challenge = nil
		e.pending = nil
		e.snapshot.Revision++
		e.running = false
		e.progress.reset(e.snapshot.Files)
		drain := e.enqueueLocked(true)
		e.mu.Unlock()
		cancel()
		if drain {
			e.drainEvents()
		}
		close(done)
	}()
	return initial, nil
}
func (e *Engine) Start(server Server, dir string, files []File, followDirectoryLinks bool) (Snapshot, error) {
	if !RemoteAbsolute(dir) {
		return Snapshot{}, invalid("remoteDirectory", "请填写远程绝对目录")
	}
	if len(files) == 0 {
		return Snapshot{}, invalid("files", "请至少选择一个文件")
	}
	selected := append([]File{}, files...)
	for i := range selected {
		f, opened := describeLocal(selected[i].LocalPath, followDirectoryLinks)
		if opened != nil {
			opened.Close()
		}
		f.ID = selected[i].ID
		selected[i] = f
	}
	return e.begin("upload", server, dir, selected, func(ctx context.Context) error {
		e.change(func(s *Snapshot) { s.FollowDirectoryLinks = followDirectoryLinks })
		if err := e.scan(ctx, selected); err != nil {
			return err
		}
		return e.uploadBatch(ctx, server, dir)
	})
}
func (e *Engine) Retry(server Server) (Snapshot, error) {
	old, err := e.Snapshot("")
	if err != nil {
		return Snapshot{}, err
	}
	any := false
	for i := range old.Files {
		f := &old.Files[i]
		if f.State == "failed" || f.State == "not_sent" {
			*f = retryFile(*f)
			any = true
		}
	}
	if !any {
		return Snapshot{}, invalid("files", "没有失败或未发送的文件")
	}
	return e.begin("upload", server, old.RemoteDirectory, old.Files, func(ctx context.Context) error {
		e.change(func(s *Snapshot) { s.FollowDirectoryLinks = old.FollowDirectoryLinks; s.LocalLinks = old.LocalLinks })
		return e.uploadBatch(ctx, server, old.RemoteDirectory)
	})
}
func (e *Engine) Test(input TestInput) (Snapshot, error) {
	if err := Validate(Settings{SchemaVersion: 1, Servers: []Server{input.Server}}, true); err != nil {
		return Snapshot{}, err
	}
	return e.begin("test", input.Server, "", []File{}, func(ctx context.Context) error {
		c, err := e.connect(ctx, input.Server, input.Secret)
		if err != nil {
			return err
		}
		c.Close()
		return nil
	})
}
func (e *Engine) Update(server Server, input TrustUpdate) (Snapshot, error) {
	if input.OldFingerprint == "" || input.NewFingerprint == "" {
		return Snapshot{}, invalid("fingerprint", "请先测试连接并核对新旧指纹")
	}
	return e.begin("trust", server, "", []File{}, func(ctx context.Context) error { return e.updateTrust(ctx, server, input) })
}
func (e *Engine) Cancel(id string) error {
	e.mu.Lock()
	if e.snapshot.OperationID != id {
		e.mu.Unlock()
		return Failure("INVALID_INPUT", "找不到此操作")
	}
	if !e.running {
		e.mu.Unlock()
		return nil
	}
	e.cancel()
	idle := e.idleUpload
	e.idleUpload = nil
	e.idleServer = Server{}
	e.snapshot.State = "cancelling"
	e.snapshot.Revision++
	drain := e.enqueueLocked(false)
	e.mu.Unlock()
	if idle != nil {
		idle.Close()
	}
	if drain {
		e.drainEvents()
	}
	return nil
}
func (e *Engine) CancelWait() {
	e.mu.Lock()
	e.closed = true
	id, done, running := e.snapshot.OperationID, e.done, e.running
	e.mu.Unlock()
	if running {
		_ = e.Cancel(id)
	}
	if done != nil {
		<-done
	}
	e.mu.Lock()
	idle := e.idleUpload
	e.idleUpload = nil
	e.idleServer = Server{}
	e.mu.Unlock()
	if idle != nil {
		idle.Close()
	}
}
func (e *Engine) Resolve(a Answer) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	c := e.snapshot.Challenge
	if !e.running || a.OperationID != e.snapshot.OperationID || c == nil || c.ID != a.ChallengeID || e.pending == nil {
		return Failure("CHALLENGE_STALE", "此确认已过期，请查看当前操作状态")
	}
	valid := (c.Kind == "file_conflict" && (a.Decision == "skip" || a.Decision == "overwrite")) || (c.Kind == "host_trust" && (a.Decision == "accept" || a.Decision == "reject")) || (c.Kind == "secret_input" && (a.Decision == "provide" || a.Decision == "cancel"))
	valid = valid || (c.Kind == "local_links" && (a.Decision == "follow" || a.Decision == "skip" || a.Decision == "cancel"))
	if !valid {
		return invalid("decision", "不支持此确认操作")
	}
	if c.Kind == "secret_input" && a.Decision == "provide" && a.Secret == "" {
		return invalid("secret", "请输入本次认证信息")
	}
	e.pending <- a
	e.pending = nil
	return nil
}
func (e *Engine) ask(ctx context.Context, kind, title, message string, details map[string]string, raw *deadlineConn) (Answer, error) {
	e.askMu.Lock()
	defer e.askMu.Unlock()
	if err := ctx.Err(); err != nil {
		return Answer{}, err
	}
	if raw != nil {
		raw.pause(true)
		defer raw.pause(false)
	}
	e.mu.Lock()
	previous := e.snapshot.State
	answers := make(chan Answer, 1)
	e.pending = answers
	e.snapshot.Challenge = &Challenge{ID: NewID(), Kind: kind, Title: title, Message: message, Details: details}
	e.snapshot.State = "awaiting_input"
	e.snapshot.Revision++
	drain := e.enqueueLocked(false)
	e.mu.Unlock()
	if drain {
		e.drainEvents()
	}
	var answer Answer
	var err error
	select {
	case <-ctx.Done():
		err = ctx.Err()
	case answer = <-answers:
		if answer.Decision == "cancel" {
			err = context.Canceled
		}
	}
	e.change(func(s *Snapshot) {
		s.Challenge = nil
		if s.State != "cancelling" {
			s.State = previous
		}
	})
	e.mu.Lock()
	e.pending = nil
	e.mu.Unlock()
	return answer, err
}
