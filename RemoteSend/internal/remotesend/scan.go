package remotesend

import (
	"context"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func validRelative(p string) bool {
	if p == "" || strings.ContainsAny(p, "\\\x00") || path.IsAbs(p) {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." || strings.Contains(part, ":") {
			return false
		}
	}
	return true
}
func (e *Engine) scan(ctx context.Context, roots []File) error {
	e.change(func(s *Snapshot) { s.State = "scanning" })
	snapshot, _ := e.Snapshot("")
	files := []File{}
	links := []LocalLink{}
	seen := map[string]bool{}
	seenLinks := map[string]bool{}
	active := map[localIdentity]bool{}
	last := time.Now()
	var walk func(string, string, string) error
	walk = func(p, relative, id string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		key := strings.ToLower(filepath.Clean(p))
		if seen[key] {
			return nil
		}
		seen[key] = true
		f, opened := describeLocal(p, snapshot.FollowDirectoryLinks)
		f.RelativePath = relative
		if id != "" {
			f.ID = id
		}
		if opened != nil {
			defer opened.Close()
		}
		if !validRelative(relative) {
			f.State = "failed"
			f.Error = Failure("LOCAL_FILE_FAILED", "此路径无法保持原名发送")
		}
		if f.source != nil {
			if f.IsDirectory && active[f.source.identity] {
				f.State = "failed"
				f.Error = Failure("LOCAL_LINK_CYCLE", "目录链接返回了上层目录，已停止此分支扫描")
			}
			for _, link := range f.source.links {
				key := strings.ToLower(link.Path)
				if seenLinks[key] {
					continue
				}
				seenLinks[key] = true
				link.OutsideSelection = true
				for _, root := range roots {
					if withinLocal(link.Target, root.LocalPath) {
						link.OutsideSelection = false
						break
					}
				}
				links = append(links, link)
			}
		}
		if f.State == "failed" {
			f.source = nil
		}
		index := len(files)
		files = append(files, f)
		if time.Since(last) >= 200*time.Millisecond {
			last = time.Now()
			e.change(func(s *Snapshot) { s.ScannedItems = len(files) })
		}
		if f.State == "failed" || !f.IsDirectory {
			return nil
		}
		active[f.source.identity] = true
		defer delete(active, f.source.identity)
		// Flow: 从已确认位置的目录句柄枚举，保留逻辑名称，不按物理目标全局去重而丢失别名目录。
		entries, err := opened.ReadDir(-1)
		if err != nil {
			files[index].State = "failed"
			files[index].Error = Failure("LOCAL_FILE_FAILED", "无法扫描此目录，请检查权限")
			return nil
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, entry := range entries {
			if err := walk(filepath.Join(p, entry.Name()), path.Join(relative, entry.Name()), ""); err != nil {
				return err
			}
		}
		return nil
	}
	for _, root := range roots {
		nested := false
		for _, parent := range roots {
			if sameLocal(parent.LocalPath, root.LocalPath) {
				continue
			}
			// Rule: 仅折叠按本次策略已能读取的父目录，不能因被拒绝的父级丢掉用户另选的子项。
			if parent.IsDirectory && withinLocal(root.LocalPath, parent.LocalPath) {
				nested = true
				break
			}
		}
		if nested {
			continue
		}
		if err := walk(root.LocalPath, filepath.Base(root.LocalPath), root.ID); err != nil {
			return err
		}
	}
	e.change(func(s *Snapshot) {
		s.Files = files
		s.ScannedItems = len(files)
		s.LocalLinks = links
		s.State = "connecting"
	})
	if len(links) > 0 {
		_, err := e.ask(ctx, "local_links", "确认上传链接内容", "以下链接的实际内容将上传为普通文件和目录；请核对实际位置及“选区外”标记。授权仅用于本次任务。", map[string]string{}, nil)
		// Effect: 映射只在确认期间广播，避免大量链接随每个文件进度反复传给界面。
		e.change(func(s *Snapshot) { s.LocalLinks = []LocalLink{} })
		if err != nil {
			return err
		}
	}
	return nil
}
