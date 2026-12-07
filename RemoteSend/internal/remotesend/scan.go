package remotesend

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

func localPlain(p string) error {
	for current := filepath.Clean(p); ; current = filepath.Dir(current) {
		attr, err := windows.GetFileAttributes(windows.StringToUTF16Ptr(current))
		if err != nil {
			return err
		}
		if attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return fmt.Errorf("不跟随符号链接或目录联接：%s", current)
		}
		if filepath.Dir(current) == current {
			break
		}
	}
	return nil
}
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
	files := []File{}
	seen := map[string]bool{}
	last := time.Now()
	for _, root := range roots {
		nested := false
		for _, parent := range roots {
			if strings.EqualFold(parent.LocalPath, root.LocalPath) {
				continue
			}
			if parent.IsDirectory && strings.HasPrefix(strings.ToLower(filepath.Clean(root.LocalPath)), strings.ToLower(filepath.Clean(parent.LocalPath))+string(filepath.Separator)) {
				nested = true
				break
			}
		}
		if nested {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		base := filepath.Dir(root.LocalPath)
		err := filepath.WalkDir(root.LocalPath, func(p string, entry fs.DirEntry, walkErr error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			key := strings.ToLower(filepath.Clean(p))
			if seen[key] {
				if entry != nil && entry.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			seen[key] = true
			f := MakeFile(p)
			relative, err := filepath.Rel(base, p)
			if err != nil {
				return err
			}
			f.RelativePath = filepath.ToSlash(relative)
			if p == root.LocalPath {
				f.ID = root.ID
			}
			if walkErr != nil {
				f.State = "failed"
				f.Error = Failure("LOCAL_FILE_FAILED", "无法扫描此目录或读取文件，请检查权限")
			}
			if !validRelative(f.RelativePath) {
				f.State = "failed"
				f.Error = Failure("LOCAL_FILE_FAILED", "此路径无法保持原名发送")
			}
			files = append(files, f)
			if time.Since(last) >= 200*time.Millisecond {
				last = time.Now()
				e.change(func(s *Snapshot) { s.ScannedItems = len(files) })
			}
			if entry != nil && entry.IsDir() && (walkErr != nil || f.State == "failed") {
				return filepath.SkipDir
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	e.change(func(s *Snapshot) { s.Files = files; s.ScannedItems = len(files); s.State = "connecting" })
	return nil
}
