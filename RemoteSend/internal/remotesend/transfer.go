package remotesend

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
)

type Engine struct {
	mu       sync.Mutex
	store    *Store
	snapshot Snapshot
	running  bool
	closed   bool
	browser  *directorySession
	cleanup  []CleanupArtifact
	cancel   context.CancelFunc
	done     chan struct{}
	pending  chan Answer
	emit     func(Snapshot)
}

func NewEngine(store *Store, emit func(Snapshot)) *Engine { return &Engine{store: store, emit: emit} }
func (e *Engine) copyLocked() Snapshot {
	s := e.snapshot
	s.Files = append([]File{}, s.Files...)
	s.Cleanup = append([]CleanupArtifact{}, e.cleanup...)
	s.LocalLinks = append([]LocalLink{}, s.LocalLinks...)
	if s.Kind == "upload" {
		s.Progress = transferProgress(s.Files)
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
	e.snapshot.Revision++
	s := e.copyLocked()
	e.mu.Unlock()
	if e.emit != nil {
		e.emit(s)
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
	initial := e.copyLocked()
	e.mu.Unlock()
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
		final := e.copyLocked()
		e.mu.Unlock()
		cancel()
		if e.emit != nil {
			e.emit(final)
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
			fresh := MakeFile(f.LocalPath)
			if f.source != nil && len(f.source.links) > 0 {
				fresh = *f
				fresh.State = "pending"
				fresh.Error = nil
				fresh.BytesSent = "0"
			}
			if f.CommitHash != "" {
				fresh.State = "pending"
				fresh.Error = nil
			}
			fresh.ID = f.ID
			fresh.RelativePath = f.RelativePath
			fresh.CommitHash = f.CommitHash
			fresh.CommitEndpoint = f.CommitEndpoint
			fresh.RemotePath = f.RemotePath
			if f.CommitHash != "" {
				fresh.SizeBytes = f.SizeBytes
			}
			fresh.CleanupPath = f.CleanupPath
			*f = fresh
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
	e.snapshot.State = "cancelling"
	e.snapshot.Revision++
	s := e.copyLocked()
	e.mu.Unlock()
	if e.emit != nil {
		e.emit(s)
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
}
func (e *Engine) Resolve(a Answer) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	c := e.snapshot.Challenge
	if !e.running || a.OperationID != e.snapshot.OperationID || c == nil || c.ID != a.ChallengeID || e.pending == nil {
		return Failure("CHALLENGE_STALE", "此确认已过期，请查看当前操作状态")
	}
	valid := (c.Kind == "file_conflict" && (a.Decision == "skip" || a.Decision == "overwrite")) || (c.Kind == "host_trust" && (a.Decision == "accept" || a.Decision == "reject")) || (c.Kind == "secret_input" && (a.Decision == "provide" || a.Decision == "cancel"))
	valid = valid || (c.Kind == "local_links" && (a.Decision == "follow" || a.Decision == "cancel"))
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
	s := e.copyLocked()
	e.mu.Unlock()
	if e.emit != nil {
		e.emit(s)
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
func (e *Engine) file(index int, fn func(*File)) { e.change(func(s *Snapshot) { fn(&s.Files[index]) }) }
func (e *Engine) rememberCleanup(index int, server Server, remotePath string) {
	endpoint := server.Username + "@" + net.JoinHostPort(strings.Trim(server.Host, "[]"), strconv.Itoa(server.Port))
	e.change(func(s *Snapshot) {
		s.Files[index].CleanupPath = remotePath
		for _, artifact := range e.cleanup {
			if artifact.Endpoint == endpoint && artifact.Path == remotePath {
				return
			}
		}
		// Rule: 重试可以替换单文件结果，但不能丢弃前次尚未确认清理的远程副作用。
		e.cleanup = append(e.cleanup, CleanupArtifact{ServerName: server.Name, Endpoint: endpoint, Path: remotePath})
	})
}

type contextWriter struct {
	ctx      context.Context
	writer   io.Writer
	progress func(int)
}

func (w contextWriter) Write(b []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := w.writer.Write(b)
	w.progress(n)
	return n, err
}
func connectionError(err error) bool {
	var status *sftp.StatusError
	var local *os.PathError
	if fault, ok := err.(*Fault); ok {
		return fault.Code == "CONNECTION_LOST"
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.As(err, &status) {
		return status.Code == 6 || status.Code == 7
	}
	return err != nil && !errors.As(err, &local) && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, os.ErrPermission)
}
func (e *Engine) conflict(ctx context.Context, c *connection, target string) (string, error) {
	answer, err := e.ask(ctx, "file_conflict", "处理同名文件", "远程已有同名文件；覆盖后无法撤销", map[string]string{"remotePath": target}, c.raw)
	return answer.Decision, err
}
func (e *Engine) uploadOne(ctx context.Context, c *connection, server Server, dir string, index int, f File) (fatal bool, err error) {
	if strings.ContainsAny(f.Name, "/\\\x00") || f.Name == "." || f.Name == ".." {
		return false, Failure("LOCAL_FILE_FAILED", "此文件名无法保持原名发送")
	}
	if f.RelativePath == "" {
		f.RelativePath = f.Name
	}
	if !validRelative(f.RelativePath) {
		return false, Failure("LOCAL_FILE_FAILED", "目标相对路径无效")
	}
	target := path.Join(dir, f.RelativePath)
	e.file(index, func(f *File) { f.RemotePath = target })
	unlock, err := TryLock(targetLockKey(server, target))
	if err != nil {
		return false, err
	}
	defer unlock()
	if f.source == nil {
		return false, Failure("LOCAL_FILE_FAILED", "本地来源未经扫描，请重新发起发送")
	}
	source, err := f.source.open(f.LocalPath)
	if err != nil {
		return false, Failure("LOCAL_SOURCE_CHANGED", "本地来源或链接目标发生变化、失效或无法读取；请重新发起发送并确认")
	}
	defer source.Close()
	if f.IsDirectory {
		if err = ensureRemoteDirectory(c, dir, f.RelativePath, true); err != nil {
			return connectionError(err), Failure("REMOTE_PATH_FAILED", "无法建立远程目录，或路径包含链接/非目录")
		}
		e.file(index, func(item *File) { item.State = "success"; item.Error = nil })
		return false, nil
	}
	if err = ensureRemoteDirectory(c, dir, path.Dir(f.RelativePath), true); err != nil {
		return connectionError(err), Failure("REMOTE_PATH_FAILED", "无法建立目标父目录，或路径包含链接/非目录")
	}
	dir = path.Dir(target)
	before, err := source.Stat()
	if err != nil || !before.Mode().IsRegular() {
		return false, Failure("LOCAL_FILE_FAILED", "本地对象不是可读取的普通文件")
	}
	size := strconv.FormatInt(before.Size(), 10)
	e.file(index, func(f *File) { f.SizeBytes = &size })
	existing, statErr := c.sftp.Lstat(target)
	overwrite := false
	if statErr != nil && !os.IsNotExist(statErr) {
		return connectionError(statErr), Failure("REMOTE_PATH_FAILED", "无法检查远程同名文件，请核对权限")
	}
	if statErr == nil {
		if !existing.Mode().IsRegular() {
			return false, Failure("REMOTE_PATH_FAILED", "目标是目录、链接或其他非普通文件，不允许覆盖")
		}
		decision, err := e.conflict(ctx, c, target)
		if err != nil {
			return false, err
		}
		if decision == "skip" {
			e.file(index, func(f *File) { f.State = "skipped" })
			return false, nil
		}
		overwrite = true
	}
	if overwrite {
		if _, ok := c.sftp.HasExtension("posix-rename@openssh.com"); !ok {
			return false, Failure("SAFE_REPLACE_UNSUPPORTED", "服务器不支持安全替换，原文件未删除；请选择跳过或其他目录")
		}
	}
	snap, _ := e.Snapshot("")
	temp := path.Join(dir, ".remotesend-"+snap.OperationID+"-"+f.ID+"-"+NewID()+".part")
	remote, err := c.sftp.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		if connectionError(err) {
			e.rememberCleanup(index, server, temp)
		}
		return connectionError(err), Failure("REMOTE_PATH_FAILED", "无法在目标目录创建上传文件，请检查写权限")
	}
	committed := false
	uncertain := false
	defer func() {
		if uncertain {
			e.rememberCleanup(index, server, temp)
			return
		}
		if committed {
			return
		}
		c.raw.mu.Lock()
		previous := c.raw.cutoff
		deadline := time.Now().Add(5 * time.Second)
		if previous.IsZero() || deadline.Before(previous) {
			c.raw.cutoff = deadline
		}
		_ = c.raw.Conn.SetDeadline(c.raw.due())
		c.raw.mu.Unlock()
		cleanupErr := c.sftp.Remove(temp)
		c.raw.mu.Lock()
		if ctx.Err() == nil {
			c.raw.cutoff = previous
			_ = c.raw.Conn.SetDeadline(c.raw.due())
		}
		c.raw.mu.Unlock()
		if cleanupErr != nil && !os.IsNotExist(cleanupErr) {
			e.rememberCleanup(index, server, temp)
			if connectionError(cleanupErr) {
				fatal = true
			}
		}
	}()
	if err := remote.Chmod(0600); err != nil {
		closeErr := remote.Close()
		return connectionError(err) || connectionError(closeErr), Failure("REMOTE_PATH_FAILED", "服务器无法设置私有上传权限，本项未提交")
	}
	e.file(index, func(f *File) { f.State = "uploading" })
	var sent int64
	last := time.Time{}
	digest := sha256.New()
	writer := contextWriter{ctx: ctx, writer: io.MultiWriter(remote, digest), progress: func(n int) {
		sent += int64(n)
		if time.Since(last) >= 200*time.Millisecond {
			last = time.Now()
			e.file(index, func(f *File) { f.BytesSent = strconv.FormatInt(sent, 10) })
		}
	}}
	_, copyErr := io.CopyBuffer(writer, source, make([]byte, 64*1024))
	closeErr := remote.Close()
	if copyErr != nil {
		if errors.Is(copyErr, context.Canceled) {
			return false, copyErr
		}
		return connectionError(copyErr), Failure("FILE_TRANSFER_FAILED", "传输未完成，请检查本地文件、服务器空间和网络")
	}
	if closeErr != nil {
		return connectionError(closeErr), Failure("FILE_TRANSFER_FAILED", "远程文件关闭失败，本项未提交")
	}
	after, err := source.Stat()
	if err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) || sent != before.Size() {
		return false, Failure("LOCAL_FILE_FAILED", "本地文件在上传期间发生变化，请停止修改后重试")
	}
	if len(f.source.links) > 0 {
		checked, err := f.source.open(f.LocalPath)
		if err != nil {
			return false, Failure("LOCAL_SOURCE_CHANGED", "上传期间链接目标发生变化，未提交；请重新发起发送并确认")
		}
		checked.Close()
	}
	remoteInfo, err := c.sftp.Stat(temp)
	if err != nil {
		return connectionError(err), Failure("FILE_TRANSFER_FAILED", "无法确认远程临时文件大小")
	}
	if remoteInfo.Size() != sent {
		return false, Failure("FILE_TRANSFER_FAILED", "远程文件大小与本次发送不一致，未提交")
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	// Rule: 上传期间目标可能新建或改变类型，提交前必须重检。
	latest, checkErr := c.sftp.Lstat(target)
	if checkErr == nil {
		if !latest.Mode().IsRegular() {
			return false, Failure("REMOTE_PATH_FAILED", "目标已变为非普通文件，不允许替换")
		}
		if !overwrite {
			decision, askErr := e.conflict(ctx, c, target)
			if askErr != nil {
				return false, askErr
			}
			if decision == "skip" {
				e.file(index, func(f *File) { f.State = "skipped" })
				return false, nil
			}
			overwrite = true
		}
	} else if !os.IsNotExist(checkErr) {
		return connectionError(checkErr), Failure("REMOTE_PATH_FAILED", "无法在提交前核实目标文件，本项未提交")
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	commitHash := hex.EncodeToString(digest.Sum(nil))
	if overwrite {
		if _, ok := c.sftp.HasExtension("posix-rename@openssh.com"); !ok {
			return false, Failure("SAFE_REPLACE_UNSUPPORTED", "服务器不支持安全替换，原文件未删除")
		}
		err = c.sftp.PosixRename(temp, target)
	} else {
		err = c.sftp.Rename(temp, target)
		if err != nil && !connectionError(err) {
			info, checkErr := c.sftp.Lstat(target)
			if checkErr == nil && info.Mode().IsRegular() {
				decision, askErr := e.conflict(ctx, c, target)
				if askErr != nil {
					return false, askErr
				}
				if decision == "skip" {
					e.file(index, func(f *File) { f.State = "skipped" })
					return false, nil
				}
				if _, ok := c.sftp.HasExtension("posix-rename@openssh.com"); !ok {
					return false, Failure("SAFE_REPLACE_UNSUPPORTED", "服务器不支持安全替换，原文件未删除")
				}
				err = c.sftp.PosixRename(temp, target)
			}
		}
	}
	if err != nil {
		if connectionError(err) {
			uncertain = true
			e.file(index, func(item *File) { item.CommitHash = commitHash; item.CommitEndpoint = serverEndpoint(server) })
			return true, &Fault{Code: "COMMIT_UNKNOWN", Message: "提交后连接中断，结果待核实；请先检查远程文件再重试", RemotePath: target}
		}
		return false, Failure("REMOTE_PATH_FAILED", "提交文件失败，原有文件未预先删除")
	}
	committed = true
	e.file(index, func(f *File) {
		f.State = "success"
		f.CommitHash = ""
		f.Error = nil
		f.BytesSent = strconv.FormatInt(sent, 10)
	})
	return false, nil
}
