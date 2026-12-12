package remotesend

import (
	"context"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type downloadLimitWriter struct {
	writer    io.Writer
	remaining int64
}

func (w *downloadLimitWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		return 0, Failure("REMOTE_SOURCE_CHANGED", "远端文件长度增加，获取已停止")
	}
	n, err := w.writer.Write(p)
	w.remaining -= int64(n)
	return n, err
}

type ReceiveInput struct {
	OperationID string `json:"operationId"`
	RemotePath  string `json:"remotePath"`
}
type receiveAttempt struct {
	server    Server
	directory string
	request   receiveRequest
}

type receiveRequest struct {
	path string
	info os.FileInfo
}

func (e *Engine) receiveBrowser() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.snapshot.Kind == "receive"
}

// Rule: 同一接收窗口的浏览和下载共用已核对身份的连接，只有列出的普通文件可提交。
func (e *Engine) OpenReceiver(server Server, directory string) (Snapshot, error) {
	return e.openReceiver(server, directory, nil, false)
}

// 重试只复用失败任务已授权的选择，不复用连接、密码输入或覆盖决定。
func (e *Engine) RetryReceive(operationID string, server Server, directory string, copyFile bool) (Snapshot, error) {
	e.mu.Lock()
	last := e.lastReceive
	valid := operationID == e.snapshot.OperationID && e.snapshot.Kind == "receive" && e.snapshot.State == "failed" && len(e.snapshot.Files) == 1 && last.request.info != nil && last.server.ID == server.ID && sameLogin(last.server, server) && last.directory == directory
	e.mu.Unlock()
	if !valid {
		return Snapshot{}, Failure("INVALID_INPUT", "获取任务或服务器已变化，请重新连接并选择文件")
	}
	return e.openReceiver(server, directory, &last.request, copyFile)
}

func (e *Engine) openReceiver(server Server, directory string, retry *receiveRequest, copyFile bool) (Snapshot, error) {
	if !filepath.IsAbs(directory) {
		return Snapshot{}, Failure("LOCAL_PATH_FAILED", "接收目录必须为绝对路径")
	}
	target, err := openDownloadDirectory(directory)
	if err != nil {
		return Snapshot{}, err
	}
	var files []File
	if retry != nil {
		name := downloadName(retry.path, copyFile)
		files = []File{{ID: NewID(), Name: name, RemotePath: retry.path, LocalPath: filepath.Join(directory, name), State: "pending", BytesSent: "0"}}
	}
	initial, err := e.begin("receive", server, "", files, func(ctx context.Context) error {
		defer target.Close()
		c, err := e.connect(ctx, server, nil)
		if err != nil {
			return err
		}
		defer c.Close()
		if retry != nil {
			return e.downloadOne(ctx, c, target, *retry, files[0].Name, copyFile)
		}
		home, err := c.sftp.Getwd()
		if err != nil {
			return Failure("REMOTE_PATH_FAILED", "无法取得服务器登录目录")
		}
		home, err = c.sftp.RealPath(home)
		if err != nil || !RemoteAbsolute(home) {
			return Failure("REMOTE_PATH_FAILED", "登录目录无效")
		}
		session := &directorySession{ctx: ctx, connection: c, home: home}
		e.mu.Lock()
		e.browser = session
		e.receive = make(chan receiveRequest, 1)
		requests := e.receive
		e.mu.Unlock()
		defer func() { e.mu.Lock(); e.browser = nil; e.receive = nil; e.mu.Unlock() }()
		c.raw.pause(true)
		e.change(func(s *Snapshot) {
			s.State = "browsing"
			s.Browser = &BrowserLocation{Path: home, Home: home, Parent: remoteParent(home)}
		})
		disconnected := make(chan error, 1)
		go func() { disconnected <- c.ssh.Wait() }()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-disconnected:
			return Failure("CONNECTION_LOST", "获取连接已断开，请重新连接")
		case request := <-requests:
			session.mu.Lock()
			defer session.mu.Unlock()
			c.raw.pause(false)
			e.mu.Lock()
			e.lastReceive = receiveAttempt{server, directory, request}
			e.mu.Unlock()
			return e.downloadOne(ctx, c, target, request, path.Base(request.path), false)
		}
	})
	if err != nil {
		target.Close()
	}
	return initial, err
}

func (e *Engine) ReceiveFile(input ReceiveInput) error {
	session, err := e.browserFor(input.OperationID)
	if err != nil {
		return err
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	info, ok := session.files[input.RemotePath]
	if !ok || !info.Mode().IsRegular() {
		return Failure("INVALID_INPUT", "请从当前目录选择一个普通文件")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.snapshot.OperationID != input.OperationID || e.snapshot.Kind != "receive" || e.snapshot.State != "browsing" || e.receive == nil {
		return Failure("TASK_BUSY", "当前会话不能获取文件")
	}
	e.snapshot.State = "downloading"
	e.snapshot.Revision++
	e.receive <- receiveRequest{input.RemotePath, info}
	return nil
}

func validDownloadName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "\\/:*?\"<>|\x00") || strings.TrimRight(name, ". ") != name || !filepath.IsLocal(name) {
		return false
	}
	for _, r := range name {
		if r < 32 {
			return false
		}
	}
	return true
}

func downloadName(remote string, copyFile bool) string {
	name := path.Base(remote)
	if !copyFile {
		return name
	}
	ext := path.Ext(name)
	return strings.TrimSuffix(name, ext) + " - 副本-" + NewID()[:8] + ext
}

func (e *Engine) downloadOne(ctx context.Context, c *connection, destination *downloadDirectory, request receiveRequest, name string, copyFile bool) (resultErr error) {
	directory := destination.path
	if !validDownloadName(name) {
		return Failure("LOCAL_PATH_FAILED", "远程文件名无法安全保留为 Windows 文件名")
	}
	unlock, err := TryLock("receive:" + strings.ToLower(filepath.Join(directory, name)))
	if err != nil {
		return err
	}
	defer unlock()
	before, err := c.sftp.Lstat(request.path)
	if err != nil || !before.Mode().IsRegular() || before.Size() < 0 || before.Size() == 1<<63-1 || before.Size() != request.info.Size() || !before.ModTime().Equal(request.info.ModTime()) {
		return Failure("REMOTE_SOURCE_CHANGED", "远程文件在选择后发生变化，请重新连接并选择")
	}
	size := strconv.FormatInt(before.Size(), 10)
	file := File{ID: NewID(), Name: name, RelativePath: name, LocalPath: filepath.Join(directory, name), RemotePath: request.path, SizeBytes: &size, State: "uploading", BytesSent: "0"}
	e.replaceFiles([]File{file})
	e.change(func(s *Snapshot) { s.State = "downloading"; s.RemoteDirectory = path.Dir(request.path) })
	defer func() {
		if resultErr != nil {
			e.file(0, func(f *File) {
				f.State = "failed"
				f.Error = AsFault(resultErr)
				if ctx.Err() != nil {
					f.State = "cancelled"
				}
			})
		}
	}()
	exists, err := destination.target(name)
	if err != nil {
		return err
	}
	overwrite := false
	if exists && copyFile {
		return Failure("LOCAL_COMMIT_FAILED", "副本名称已被使用，请重新另存")
	}
	if exists {
		answer, err := e.ask(ctx, "file_conflict", "处理本地同名文件", "本地已有同名文件；覆盖后无法撤销", map[string]string{"localPath": file.LocalPath}, c.raw)
		if err != nil {
			return err
		}
		if answer.Decision == "skip" {
			e.file(0, func(f *File) { f.State = "skipped" })
			return nil
		}
		if err = destination.checkWritableTarget(name); err != nil {
			return err
		}
		overwrite = true
	}
	canonical, err := c.sftp.RealPath(request.path)
	if err != nil || canonical != request.path {
		return Failure("REMOTE_SOURCE_CHANGED", "远程文件已变为链接或位置改变")
	}
	source, err := c.sftp.Open(request.path)
	if err != nil {
		return Failure("REMOTE_READ_FAILED", "无法打开远程文件")
	}
	defer source.Close()
	opened, err := source.Stat()
	if err != nil || opened.Size() != before.Size() || !opened.ModTime().Equal(before.ModTime()) || !opened.Mode().IsRegular() {
		return Failure("REMOTE_SOURCE_CHANGED", "远程文件已改变")
	}
	temporary, err := destination.create()
	if err != nil {
		return err
	}
	defer func() {
		if err := temporary.cleanup(); err != nil {
			e.file(0, func(f *File) { f.CleanupPath = temporary.path })
			e.change(func(s *Snapshot) {
				e.localCleanup = append(e.localCleanup, temporary.path)
				s.Error = &Fault{Code: "LOCAL_CLEANUP_FAILED", Message: "本地临时文件未清理", RemotePath: temporary.path}
			})
			if resultErr == nil {
				resultErr = err
			}
		}
	}()
	var sent int64
	last := time.Time{}
	writer := contextWriter{ctx: ctx, writer: temporary.file, progress: func(n int) {
		sent += int64(n)
		if time.Since(last) >= progressInterval {
			last = time.Now()
			e.file(0, func(f *File) { f.BytesSent = strconv.FormatInt(sent, 10) })
		}
	}}
	// Rule: 保留 SFTP 并发读取，写入端约束选中长度，禁止远端增长导致无限获取。
	_, err = source.WriteTo(&downloadLimitWriter{writer: writer, remaining: before.Size()})
	if err != nil {
		return Failure("FILE_TRANSFER_FAILED", "获取未完成，请检查网络和本地空间")
	}
	after, err := source.Stat()
	if err != nil || sent != before.Size() || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return Failure("REMOTE_SOURCE_CHANGED", "远程文件在获取期间改变，未提交本地文件")
	}
	current, currentErr := c.sftp.Lstat(request.path)
	if currentErr != nil || !current.Mode().IsRegular() || current.Size() != before.Size() || !current.ModTime().Equal(before.ModTime()) {
		return Failure("REMOTE_SOURCE_CHANGED", "远程路径在获取期间变化，未提交")
	}
	if err = source.Close(); err != nil {
		return Failure("FILE_TRANSFER_FAILED", "远程文件关闭失败")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = temporary.file.Sync(); err != nil {
		return err
	}
	exists, err = destination.target(name)
	if err != nil {
		return err
	}
	if exists && copyFile {
		return Failure("LOCAL_COMMIT_FAILED", "副本名称已被使用，请重新另存")
	}
	if exists && !overwrite {
		answer, err := e.ask(ctx, "file_conflict", "处理本地同名文件", "获取期间本地出现同名文件，请确认是否覆盖", map[string]string{"localPath": file.LocalPath}, c.raw)
		if err != nil {
			return err
		}
		if answer.Decision == "skip" {
			e.file(0, func(f *File) { f.State = "skipped" })
			return nil
		}
		overwrite = true
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = temporary.commit(name, overwrite); err != nil {
		return err
	}
	e.file(0, func(f *File) { f.State = "success"; f.BytesSent = size })
	return nil
}
