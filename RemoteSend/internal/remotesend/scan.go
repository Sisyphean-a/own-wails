package remotesend

import (
	"context"
	"io"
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

// Rule: 路径按逻辑名称索引，不合并不同别名指向的同一物理目录。
type localPathSet map[string]bool

func (paths localPathSet) contains(p string, includeSelf bool) bool {
	p = strings.ToLower(filepath.Clean(p))
	if includeSelf && paths[p] {
		return true
	}
	for {
		parent := filepath.Dir(p)
		if parent == p {
			return false
		}
		if paths[parent] {
			return true
		}
		p = parent
	}
}

func (e *Engine) scan(ctx context.Context, roots []File) error {
	e.change(func(s *Snapshot) { s.State = "scanning" })
	snapshot, _ := e.Snapshot("")
	files := []File{}
	links := []LocalLink{}
	seen := map[string]bool{}
	seenLinks := map[string]bool{}
	active := map[localIdentity]bool{}
	selectedPaths, selectedDirectories := localPathSet{}, localPathSet{}
	for _, root := range roots {
		key := strings.ToLower(filepath.Clean(root.LocalPath))
		selectedPaths[key] = true
		if root.IsDirectory && root.State != "failed" {
			selectedDirectories[key] = true
		}
	}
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
				link.OutsideSelection = !selectedPaths.contains(link.Target, true)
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
		// Flow: 分批从已确认的目录句柄取名称，释放 DirEntry 后再递归；保留原名称排序。
		var names []string
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			entries, err := opened.ReadDir(128)
			for _, entry := range entries {
				names = append(names, entry.Name())
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				files[index].State = "failed"
				files[index].Error = Failure("LOCAL_FILE_FAILED", "无法扫描此目录，请检查权限")
				return nil
			}
		}
		sort.Strings(names)
		for i, name := range names {
			names[i] = ""
			if err := walk(filepath.Join(p, name), path.Join(relative, name), ""); err != nil {
				return err
			}
		}
		return nil
	}
	for _, root := range roots {
		// Rule: 被拒绝的父级不能遮蔽用户另选的可读取子项。
		if selectedDirectories.contains(root.LocalPath, false) {
			continue
		}
		if err := walk(root.LocalPath, filepath.Base(root.LocalPath), root.ID); err != nil {
			return err
		}
	}
	e.change(func(s *Snapshot) { s.LocalLinks = links })
	e.replaceFiles(files)
	if len(links) > 0 {
		answer, err := e.ask(ctx, "local_links", "检测到本地目录链接", "请核对实际位置及“选区外”标记。取消勾选将跳过链接及其内容，不影响其他文件。本次选择不修改原链接。", map[string]string{}, nil)
		// Effect: 映射只在确认期间广播，避免大量链接随每个文件进度反复传给界面。
		e.change(func(s *Snapshot) { s.LocalLinks = []LocalLink{} })
		if err != nil {
			return err
		}
		if answer.Decision == "skip" {
			// 保留扫描时固定的普通文件，不重新扫描可能已改向的路径。
			filtered := append([]File(nil), files...)
			for i := range filtered {
				f := &filtered[i]
				if f.State == "pending" && f.source != nil && len(f.source.links) > 0 {
					f.State = "skipped"
					f.source = nil
				}
			}
			e.change(func(s *Snapshot) { s.FollowDirectoryLinks = false })
			e.replaceFiles(filtered)
		}
	}
	return nil
}
