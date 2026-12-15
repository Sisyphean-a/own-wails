package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type Candidate struct {
	Upgrade        *DLLUpdate
	Kind, Relative string
	Regulation     bool
	Resources      []string
}
type Preview struct {
	Token, Name string
	Items       []Candidate
	Warnings    []string
}
type staged struct {
	Preview
	dir, target string
}

func resourceDir(name string) bool {
	switch strings.ToLower(name) {
	case "chr", "parts", "map", "menu", "msg", "sfx", "sound", "event", "script", "obj", "asset", "param", "action", "material", "movie", "cutscene", "facegen", "gaitem", "grass", "sd", "shader", "talk", "timeact", "weather":
		return true
	}
	return false
}

// 只有目标目录明确的散装文件才自动归位，地图、语言包等需要额外路径信息。
func looseDir(name string) string {
	switch {
	case strings.HasSuffix(name, ".partsbnd.dcx"):
		return "parts"
	case strings.HasSuffix(name, ".chrbnd.dcx"), strings.HasPrefix(name, "c") && (strings.HasSuffix(name, ".anibnd.dcx") || strings.HasSuffix(name, ".behbnd.dcx") || strings.HasSuffix(name, ".texbnd.dcx")):
		return "chr"
	case strings.HasSuffix(name, ".emevd.dcx"):
		return "event"
	}
	return ""
}

func identify(dir string) ([]Candidate, []string, error) {
	roots := map[string]bool{}
	var items []Candidate
	var notices []string
	var loose []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			if d.Name() == "__MACOSX" {
				return filepath.SkipDir
			}
			return nil
		}
		name := strings.ToLower(d.Name())
		if strings.HasPrefix(name, "._") {
			return nil
		}
		rel, e := filepath.Rel(dir, path)
		if e != nil {
			return e
		}
		switch name {
		case "dinput8.dll", "winmm.dll", "dxgi.dll", "version.dll", "xinput1_3.dll", "dsound.dll", "modengine2.dll", "steam_api64.dll", "eldenring.exe":
			notices = append(notices, "未注册游戏文件或代理加载器："+rel)
			return nil
		}
		switch filepath.Ext(name) {
		case ".txt", ".md", ".ini", ".toml", ".log", ".url", ".lnk", ".pdf":
			return nil
		case ".dll":
			items = append(items, Candidate{Kind: "natives", Relative: rel})
			return nil
		case ".exe", ".bat", ".cmd", ".ps1", ".me3", ".asi", ".zip", ".rar", ".7z":
			notices = append(notices, "不会执行或展开："+rel)
			return nil
		}
		parent := filepath.Dir(rel)
		if name == "regulation.bin" {
			roots[parent] = true
			return nil
		}
		prefix := "."
		for part := range strings.SplitSeq(parent, string(filepath.Separator)) {
			if resourceDir(part) {
				if _, ok := roots[prefix]; !ok {
					roots[prefix] = false
				}
				return nil
			}
			prefix = filepath.Join(prefix, part)
		}
		if looseDir(name) != "" {
			loose = append(loose, rel)
		} else if filepath.Ext(name) == ".dcx" {
			notices = append(notices, "无法确定资源目录："+rel)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	for _, rel := range loose {
		parent := filepath.Dir(rel)
		name := filepath.Base(rel)
		target := filepath.Join(dir, parent, looseDir(strings.ToLower(name)), name)
		if _, e := os.Lstat(target); !errors.Is(e, os.ErrNotExist) {
			return nil, nil, fmt.Errorf("散装文件与已有资源重名：%s", rel)
		}
		if e := os.MkdirAll(filepath.Dir(target), 0700); e != nil {
			return nil, nil, e
		}
		if e := os.Rename(filepath.Join(dir, rel), target); e != nil {
			return nil, nil, e
		}
		if _, ok := roots[parent]; !ok {
			roots[parent] = false
		}
	}
	if len(loose) > 0 {
		notices = append(notices, fmt.Sprintf("按文件后缀归位了 %d 个散装资源，请核对作者说明", len(loose)))
	}
	for path, reg := range roots {
		c := Candidate{Kind: "packages", Relative: path, Regulation: reg}
		children, e := os.ReadDir(filepath.Join(dir, path))
		if e != nil {
			return nil, nil, e
		}
		for _, child := range children {
			if child.IsDir() && resourceDir(child.Name()) {
				c.Resources = append(c.Resources, child.Name())
			}
		}
		items = append(items, c)
	}
	slices.SortFunc(items, func(a, b Candidate) int { return strings.Compare(a.Relative, b.Relative) })
	if len(items) == 0 {
		reason := "未识别出 DLL 或游戏资源。请解压后选择含 chr、parts、regulation.bin 等内容的目录"
		if len(notices) > 0 {
			reason += "。" + notices[0]
		}
		return nil, nil, errors.New(reason)
	}
	return items, notices, nil
}

// 预览和安装共用同一份暂存内容；前端只能提交本次扫描中已列出的索引。
func (a *App) Inspect(src string) (result Preview, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pending != nil {
		return result, errors.New("请先完成上一次安装")
	}
	lib, e := a.library()
	if e != nil {
		return result, e
	}
	if !filepath.IsAbs(src) {
		return result, errors.New("请选择本地文件")
	}
	info, e := os.Lstat(src)
	if e != nil {
		return result, e
	}
	base := filepath.Base(src)
	if !info.IsDir() {
		switch strings.ToLower(filepath.Ext(base)) {
		case ".zip", ".7z", ".rar":
			base = strings.TrimSuffix(base, filepath.Ext(base))
		case ".dll", ".dcx":
		default:
			if !strings.EqualFold(base, "regulation.bin") {
				return result, errors.New("请选择 ZIP、7z、RAR、DLL、DCX、regulation.bin 或解压目录")
			}
		}
	}
	if !filepath.IsLocal(base) || strings.ContainsAny(base, `\/:`) || strings.HasSuffix(base, ".") || strings.HasSuffix(base, " ") {
		return result, errors.New("无效的模组名称")
	}
	storage := filepath.Join(a.home, "mods")
	if e = os.MkdirAll(storage, 0700); e != nil {
		return result, e
	}
	target := filepath.Join(storage, base)
	if _, e = os.Lstat(target); e == nil {
		return result, fmt.Errorf("%s 已存在，不会覆盖。若新版已导入，请在列表中选择它，查看是否可替换旧版", base)
	} else if !errors.Is(e, os.ErrNotExist) {
		return result, e
	}
	dir, e := os.MkdirTemp(a.home, "preview-")
	if e != nil {
		return result, e
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(dir))
		}
	}()
	if e = unpack(src, dir); e != nil {
		return result, fmt.Errorf("读取失败：%w。加密、分卷或特殊格式请先手动解压", e)
	}
	items, warnings, e := identify(dir)
	if e != nil {
		return result, e
	}
	matches := installedDLLs(lib)
	for i, item := range items {
		if item.Kind != "natives" || len(matches[strings.ToLower(filepath.Base(item.Relative))]) == 0 {
			continue
		}
		next := stagedDLL(dir, target, item)
		items[i].Upgrade = matches.match(next)
	}
	result = Preview{Token: filepath.Base(dir), Name: base, Items: items, Warnings: warnings}
	a.pending = &staged{result, dir, target}
	return result, nil
}

func (a *App) Discard(token string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pending == nil {
		return nil
	}
	if a.pending.Token != token {
		return errors.New("预览已变更")
	}
	if e := os.RemoveAll(a.pending.dir); e != nil {
		return e
	}
	a.pending = nil
	return nil
}

func (a *App) Install(token string, indices []int) (paths []string, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.pending
	if s == nil || token != s.Token {
		return nil, errors.New("预览已失效，请重新导入")
	}
	if len(indices) == 0 {
		return nil, errors.New("请选择要加载的组件")
	}
	p, _, e := a.load()
	if e != nil {
		return nil, e
	}
	seen := map[int]bool{}
	for _, i := range indices {
		if i < 0 || i >= len(s.Items) || seen[i] {
			return nil, errors.New("选择的组件无效")
		}
		seen[i] = true
		c := s.Items[i]
		path := filepath.Join(s.target, c.Relative)
		entries, _ := p[c.Kind].([]any)
		for _, raw := range entries {
			m := raw.(map[string]any)
			if strings.EqualFold(m["path"].(string), path) {
				return nil, fmt.Errorf("已注册：%s", path)
			}
		}
		p[c.Kind] = append(entries, map[string]any{"path": path, "enabled": false})
		paths = append(paths, path)
	}
	if e = a.commitPackage(s, p); e != nil {
		return nil, e
	}
	return paths, nil
}

func (a *App) commitPackage(s *staged, p profile) error {
	if _, e := os.Lstat(s.target); e == nil {
		return errors.New("目标目录已存在，不会覆盖")
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	if e := os.Rename(s.dir, s.target); e != nil {
		return e
	}
	a.pending = nil
	if e := a.save(p); e != nil {
		return errors.Join(e, os.RemoveAll(s.target))
	}
	return nil
}
