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

	"golang.org/x/crypto/ssh"
)

const reconnectLimit = 3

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
func (e *Engine) uploadBatch(ctx context.Context, server Server, dir string) error {
	initial, _ := e.Snapshot("")
	pending := false
	for _, f := range initial.Files {
		if f.State == "pending" {
			pending = true
			break
		}
	}
	if !pending {
		return nil
	}
	var c *connection
	defer func() {
		if c != nil {
			c.Close()
		}
	}()
	var auth ssh.AuthMethod
	attempts := 0
	canonical := ""
	e.change(func(s *Snapshot) { s.ReconnectLimit = reconnectLimit })
	reconnect := func() error {
		if c != nil {
			c.Close()
			c = nil
		}
		if attempts >= reconnectLimit {
			return Failure("CONNECTION_LOST", "网络重连已达 3 次，未完成项目已停止；可手动重试")
		}
		attempts++
		e.change(func(s *Snapshot) { s.State = "reconnecting"; s.ReconnectAttempt = attempts })
		timer := time.NewTimer(time.Duration(1<<uint(attempts-1)) * time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		}
	}
	for i := range initial.Files {
		current := initial.Files[i]
		if current.State != "pending" {
			continue
		}
		for {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if c == nil {
				next, err := e.connectAuth(ctx, server, nil, &auth)
				if err != nil {
					if AsFault(err).Code != "CONNECTION_LOST" {
						return err
					}
					if err = reconnect(); err != nil {
						return err
					}
					continue
				}
				c = next
				resolved, err := c.sftp.RealPath(dir)
				if err != nil {
					if connectionError(err) {
						if err = reconnect(); err != nil {
							return err
						}
						continue
					}
					return Failure("REMOTE_PATH_FAILED", "无法解析目标根目录")
				}
				info, err := c.sftp.Stat(resolved)
				if err != nil {
					if connectionError(err) {
						if err = reconnect(); err != nil {
							return err
						}
						continue
					}
					return Failure("REMOTE_PATH_FAILED", "目标根目录不存在或无法访问")
				}
				if !info.IsDir() || (canonical != "" && canonical != resolved) {
					return Failure("REMOTE_PATH_FAILED", "目标根目录不是目录或重连后规范位置改变，已停止")
				}
				canonical = resolved
				e.change(func(s *Snapshot) { s.State = "uploading"; s.RemoteDirectory = canonical })
			}
			// Rule: 提交结果不确定时只核实内容，不重新写入或自动确认覆盖。
			if current.CommitHash != "" {
				fatal, err := e.verifyCommit(ctx, c, server, canonical, i, current)
				if fatal {
					if retryErr := reconnect(); retryErr != nil {
						return retryErr
					}
					continue
				}
				if err != nil {
					e.file(i, func(f *File) { f.State = "failed"; f.Error = AsFault(err) })
				}
				break
			}
			fatal, err := e.uploadOne(ctx, c, server, canonical, i, current)
			if err != nil {
				e.file(i, func(f *File) {
					f.Error = AsFault(err)
					f.State = "failed"
					if ctx.Err() != nil {
						f.State = "cancelled"
					}
				})
			}
			if ctx.Err() != nil || errors.Is(err, context.Canceled) {
				return context.Canceled
			}
			if !fatal {
				break
			}
			snapshot, _ := e.Snapshot("")
			current = snapshot.Files[i]
			// Rule: 已跳过/完成的项目不因清理断线重传；重连后继续下一项。
			finished := current.State == "skipped" || current.State == "success"
			if err = reconnect(); err != nil {
				return err
			}
			if finished {
				break
			}
			if current.CommitHash == "" {
				e.file(i, func(f *File) { f.State = "pending"; f.BytesSent = "0"; f.Error = nil })
			}
		}
	}
	return nil
}
func (e *Engine) verifyCommit(ctx context.Context, c *connection, server Server, root string, index int, f File) (bool, error) {
	target := path.Join(root, f.RelativePath)
	unknown := &Fault{Code: "COMMIT_UNKNOWN", Message: "无法确认断线前的提交结果，未自动重传或覆盖，请核实远端文件", RemotePath: f.RemotePath}
	if f.CommitEndpoint != serverEndpoint(server) || target != f.RemotePath {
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
	if after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) || hex.EncodeToString(hash.Sum(nil)) != f.CommitHash {
		return false, unknown
	}
	e.change(func(s *Snapshot) {
		item := &s.Files[index]
		item.State = "success"
		item.Error = nil
		item.CommitHash = ""
		item.CommitEndpoint = ""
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
