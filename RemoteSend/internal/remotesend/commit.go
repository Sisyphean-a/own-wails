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
	"time"

	"github.com/pkg/sftp"
)

// Rule: 提交证据只在单文件传输边界内解释；按值保留，重试不重新授权本地来源。
type commitEvidence struct {
	hash     string
	endpoint string
}

func retryFile(old File) File {
	fresh := MakeFile(old.LocalPath)
	if old.source != nil && len(old.source.links) > 0 {
		fresh = old
		fresh.State = "pending"
		fresh.Error = nil
		fresh.BytesSent = "0"
	}
	if old.commit.hash != "" {
		fresh.State = "pending"
		fresh.Error = nil
		fresh.SizeBytes = old.SizeBytes
	}
	fresh.ID = old.ID
	fresh.RelativePath = old.RelativePath
	fresh.commit = old.commit
	fresh.RemotePath = old.RemotePath
	fresh.CleanupPath = old.CleanupPath
	return fresh
}

// Flow: 批量层只接收是否重连和任务级错误，不解释提交证据或重置单文件结果。
func (e *Engine) transferFile(ctx context.Context, c *connection, server Server, root string, index int, f File) (bool, error) {
	if f.commit.hash != "" {
		fatal, err := e.verifyCommit(ctx, c, server, root, index, f)
		if !fatal && err != nil {
			e.file(index, func(f *File) { f.State = "failed"; f.Error = AsFault(err) })
		}
		return fatal, nil
	}
	fatal, err := e.uploadOne(ctx, c, server, root, index, f)
	if err != nil {
		e.file(index, func(f *File) {
			f.Error = AsFault(err)
			f.State = "failed"
			if ctx.Err() != nil {
				f.State = "cancelled"
			}
		})
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return false, context.Canceled
	}
	return fatal, nil
}

func (e *Engine) resetInterruptedFile(index int, f File) {
	if f.commit.hash == "" {
		e.file(index, func(f *File) { f.State = "pending"; f.BytesSent = "0"; f.Error = nil })
	}
}

func serverEndpoint(server Server) string {
	return server.Username + "@" + net.JoinHostPort(strings.Trim(server.Host, "[]"), strconv.Itoa(server.Port))
}
func targetLockKey(server Server, target string) string {
	return "target:" + net.JoinHostPort(strings.ToLower(strings.Trim(server.Host, "[]")), strconv.Itoa(server.Port)) + ":" + server.Username + ":" + target
}

// Rule: 子路径逐级 Lstat，不沿远端目录链接创建或上传；目标根目录由用户选择后固定其规范位置。
func ensureRemoteDirectory(c *connection, root, relative string, create bool) error {
	if relative == "" || relative == "." {
		return nil
	}
	if !validRelative(relative) {
		return Failure("REMOTE_PATH_FAILED", "目标相对目录无效")
	}
	current := root
	for _, part := range strings.Split(relative, "/") {
		current = path.Join(current, part)
		info, err := c.sftp.Lstat(current)
		if os.IsNotExist(err) && create {
			createErr := c.sftp.Mkdir(current)
			if createErr != nil && connectionError(createErr) {
				return createErr
			}
			info, err = c.sftp.Lstat(current)
			if err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return Failure("REMOTE_PATH_FAILED", "目标目录包含文件或符号链接，不会沿链接上传")
		}
	}
	return nil
}

func (e *Engine) rememberCleanup(index int, server Server, remotePath string) {
	endpoint := serverEndpoint(server)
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
			e.file(index, func(item *File) { item.commit.hash = commitHash; item.commit.endpoint = serverEndpoint(server) })
			return true, &Fault{Code: "COMMIT_UNKNOWN", Message: "提交后连接中断，结果待核实；请先检查远程文件再重试", RemotePath: target}
		}
		return false, Failure("REMOTE_PATH_FAILED", "提交文件失败，原有文件未预先删除")
	}
	committed = true
	e.file(index, func(f *File) {
		f.State = "success"
		f.commit.hash = ""
		f.Error = nil
		f.BytesSent = strconv.FormatInt(sent, 10)
	})
	return false, nil
}

func (e *Engine) verifyCommit(ctx context.Context, c *connection, server Server, root string, index int, f File) (bool, error) {
	target := path.Join(root, f.RelativePath)
	unknown := &Fault{Code: "COMMIT_UNKNOWN", Message: "无法确认断线前的提交结果，未自动重传或覆盖，请核实远端文件", RemotePath: f.RemotePath}
	if f.commit.endpoint != serverEndpoint(server) || target != f.RemotePath {
		return false, unknown
	}
	if err := ensureRemoteDirectory(c, root, path.Dir(f.RelativePath), false); err != nil {
		return connectionError(err), unknown
	}
	unlock, err := TryLock(targetLockKey(server, target))
	if err != nil {
		return false, err
	}
	defer unlock()
	info, err := c.sftp.Lstat(target)
	if err != nil {
		return connectionError(err), unknown
	}
	if !info.Mode().IsRegular() || f.SizeBytes == nil || strconv.FormatInt(info.Size(), 10) != *f.SizeBytes {
		return false, unknown
	}
	if f.CleanupPath != "" {
		_, err = c.sftp.Lstat(f.CleanupPath)
		if !os.IsNotExist(err) {
			return connectionError(err), unknown
		}
	}
	e.change(func(s *Snapshot) { s.State = "verifying" })
	remote, err := c.sftp.Open(target)
	if err != nil {
		return connectionError(err), unknown
	}
	hash := sha256.New()
	_, readErr := io.Copy(contextWriter{ctx: ctx, writer: hash, progress: func(int) {}}, io.LimitReader(remote, info.Size()))
	after, statErr := remote.Stat()
	closeErr := remote.Close()
	if readErr != nil {
		return connectionError(readErr), unknown
	}
	if closeErr != nil {
		return connectionError(closeErr), unknown
	}
	if statErr != nil {
		return connectionError(statErr), unknown
	}
	if after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) || hex.EncodeToString(hash.Sum(nil)) != f.commit.hash {
		return false, unknown
	}
	e.change(func(s *Snapshot) {
		item := &s.Files[index]
		item.State = "success"
		item.Error = nil
		item.commit.hash = ""
		item.commit.endpoint = ""
		item.BytesSent = "0"
		if item.SizeBytes != nil {
			item.BytesSent = *item.SizeBytes
		}
		item.CleanupPath = ""
		endpoint := serverEndpoint(server)
		remaining := e.cleanup[:0]
		for _, artifact := range e.cleanup {
			if artifact.Endpoint != endpoint || artifact.Path != f.CleanupPath {
				remaining = append(remaining, artifact)
			}
		}
		e.cleanup = remaining
		s.State = "uploading"
	})
	return false, nil
}
