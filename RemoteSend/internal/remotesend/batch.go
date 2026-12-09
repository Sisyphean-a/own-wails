package remotesend

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	reconnectLimit = 3
	smallFileLimit = 256 * 1024
	fileWorkers    = 4
)

func fileSize(f File) int64 {
	if f.SizeBytes == nil {
		return 0
	}
	size, _ := strconv.ParseInt(*f.SizeBytes, 10, 64)
	return size
}

// Rule: 只合并相邻小文件；目录、大文件和同名目标形成顺序边界。
func uploadGroups(files []File) [][]int {
	var groups [][]int
	var group []int
	flush := func() {
		if len(group) > 0 {
			groups = append(groups, group)
			group = nil
		}
	}
	for i, f := range files {
		if f.State != "pending" {
			continue
		}
		if f.IsDirectory || fileSize(f) > smallFileLimit {
			flush()
			groups = append(groups, []int{i})
			continue
		}
		for _, previous := range group {
			if strings.EqualFold(files[previous].RelativePath, f.RelativePath) {
				flush()
				break
			}
		}
		group = append(group, i)
		if len(group) == fileWorkers {
			flush()
		}
	}
	flush()
	return groups
}

// Guarantee: 同一连接出错后先停止并等待所有写入/挑战退出，再消耗一次任务级重连预算。
func (e *Engine) uploadGroup(ctx context.Context, c *connection, server Server, root string, indexes []int) ([]int, bool, error) {
	round, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		index int
		fatal bool
		err   error
	}
	results := make(chan result, len(indexes))
	var disconnect sync.Once
	for _, index := range indexes {
		go func(index int) {
			fatal, err := e.transferFile(round, c, server, root, index, e.readFile(index))
			if fatal || errors.Is(err, context.Canceled) {
				disconnect.Do(func() {
					cancel()
					_ = c.raw.Close()
				})
			}
			results <- result{index, fatal, err}
		}(index)
	}
	var retry []int
	var lost, cancelled bool
	var failure error
	for range indexes {
		result := <-results
		lost = lost || result.fatal
		cancelled = cancelled || errors.Is(result.err, context.Canceled)
		if result.err != nil && !errors.Is(result.err, context.Canceled) {
			failure = result.err
		}
		if result.fatal || errors.Is(result.err, context.Canceled) {
			current := e.readFile(result.index)
			if current.State != "success" && current.State != "skipped" {
				e.resetInterruptedFile(result.index, current)
				retry = append(retry, result.index)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, lost, err
	}
	if cancelled && !lost {
		return nil, false, context.Canceled
	}
	sort.Ints(retry)
	return retry, lost, failure
}

func (e *Engine) uploadBatch(ctx context.Context, server Server, dir string) (resultErr error) {
	initial, _ := e.Snapshot("")
	groups := uploadGroups(initial.Files)
	if len(groups) == 0 {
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
	for _, indexes := range groups {
		for len(indexes) > 0 {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if c == nil {
				c, err = e.connectAuth(ctx, server, nil, &auth)
				if err != nil {
					if AsFault(err).Code != "CONNECTION_LOST" {
						return err
					}
					if err = reconnect(); err != nil {
						return err
					}
					continue
				}
			}
			if !resolvedConnection {
				resolved, pathErr := c.sftp.RealPath(dir)
				if pathErr != nil {
					if connectionError(pathErr) {
						if err = reconnect(); err != nil {
							return err
						}
						continue
					}
					return Failure("REMOTE_PATH_FAILED", "无法解析目标根目录")
				}
				info, pathErr := c.sftp.Stat(resolved)
				if pathErr != nil {
					if connectionError(pathErr) {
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
			retry, lost, groupErr := e.uploadGroup(ctx, c, server, canonical, indexes)
			if groupErr != nil {
				return groupErr
			}
			if len(retry) == 0 {
				// 清理断线也可能发生在已完成项之后，后续文件仍需新连接。
				if lost {
					if err = reconnect(); err != nil {
						return err
					}
				}
				break
			}
			if err = reconnect(); err != nil {
				return err
			}
			indexes = retry
		}
	}
	return nil
}
