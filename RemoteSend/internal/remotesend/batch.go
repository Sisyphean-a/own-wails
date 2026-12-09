package remotesend

import (
	"context"
	"time"

	"golang.org/x/crypto/ssh"
)

const reconnectLimit = 3

func (e *Engine) uploadBatch(ctx context.Context, server Server, dir string) (resultErr error) {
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
	c, err := e.takeUploadConnection(ctx, server)
	if err != nil {
		return err
	}
	defer func() {
		if c != nil {
			if resultErr == nil {
				e.keepUploadConnection(ctx, server, c)
			} else {
				c.Close()
			}
		}
	}()
	var auth ssh.AuthMethod
	attempts := 0
	canonical := ""
	resolvedConnection := false
	e.change(func(s *Snapshot) { s.ReconnectLimit = reconnectLimit })
	reconnect := func() error {
		if c != nil {
			c.Close()
			c = nil
		}
		resolvedConnection = false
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
			}
			if !resolvedConnection {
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
				resolvedConnection = true
				e.change(func(s *Snapshot) { s.State = "uploading"; s.RemoteDirectory = canonical })
			}
			fatal, err := e.transferFile(ctx, c, server, canonical, i, current)
			if err != nil {
				return err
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
			e.resetInterruptedFile(i, current)
		}
	}
	return nil
}
