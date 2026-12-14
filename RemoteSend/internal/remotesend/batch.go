package remotesend

import (
	"context"
	"errors"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	reconnectLimit = 3
	smallFileLimit = 256 * 1024
	fileWorkers    = 8
)

func fileSize(f File) int64 {
	if f.SizeBytes == nil {
		return 0
	}
	size, _ := strconv.ParseInt(*f.SizeBytes, 10, 64)
	return size
}

// 大文件已有分块并发，独占窗口；目录和小文件共享动态窗口。
func uploadGroups(files []File) [][]int {
	var groups [][]int
	var group []int
	for i, f := range files {
		if f.State != "pending" {
			continue
		}
		if !f.IsDirectory && fileSize(f) > smallFileLimit {
			if len(group) > 0 {
				groups = append(groups, group)
				group = nil
			}
			groups = append(groups, []int{i})
			continue
		}
		group = append(group, i)
	}
	if len(group) > 0 {
		groups = append(groups, group)
	}
	return groups
}

// 扫描顺序保证父目录在前。只依赖本轮尚未完成的父目录和上一个同名目标。
func (e *Engine) uploadGroup(ctx context.Context, c *connection, server Server, root string, indexes []int) ([]int, bool, error) {
	type job struct {
		wait int
		next []int
		done bool
	}
	jobs := make([]job, len(indexes))
	last := make(map[string]int, len(indexes))
	var ready []int
	for i, index := range indexes {
		name := strings.ToUpper(e.readFile(index).RelativePath)
		for _, key := range []string{path.Dir(name), name} {
			if previous, ok := last[key]; ok {
				jobs[previous].next = append(jobs[previous].next, i)
				jobs[i].wait++
			}
		}
		last[name] = i
		if jobs[i].wait == 0 {
			ready = append(ready, i)
		}
	}

	round, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		job   int
		fatal bool
		err   error
	}
	results := make(chan result, fileWorkers)
	var disconnect sync.Once
	var lost bool
	var failure error
	active := 0
	for {
		for active < fileWorkers && len(ready) > 0 && round.Err() == nil {
			i := ready[0]
			ready = ready[1:]
			active++
			go func(i int) {
				index := indexes[i]
				fatal, err := e.transferFile(round, c, server, root, index, e.readFile(index))
				if fatal || err != nil {
					disconnect.Do(func() {
						cancel()
						_ = c.raw.Close()
					})
				}
				results <- result{i, fatal, err}
			}(i)
		}
		if active == 0 {
			break
		}
		r := <-results
		active--
		lost = lost || r.fatal
		if r.err != nil && !errors.Is(r.err, context.Canceled) {
			failure = r.err
		}
		if r.fatal || r.err != nil {
			index := indexes[r.job]
			current := e.readFile(index)
			if current.State != "success" && current.State != "skipped" {
				e.resetInterruptedFile(index, current)
				continue
			}
		}
		jobs[r.job].done = true
		for _, child := range jobs[r.job].next {
			jobs[child].wait--
			if jobs[child].wait == 0 {
				ready = append(ready, child)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, lost, err
	}
	if failure != nil {
		return nil, lost, failure
	}
	if !lost {
		return nil, false, round.Err()
	}
	// 所有写入和挑战均已退出，按原顺序恢复中断项与尚未调度的项。
	var retry []int
	for i, job := range jobs {
		if !job.done {
			retry = append(retry, indexes[i])
		}
	}
	return retry, true, nil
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
