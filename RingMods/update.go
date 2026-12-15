package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// 更新只替换一个加载入口。页面可能包含多个插件或不同游戏分支，不能只靠页面 ID 决定替换。
type DLLUpdate struct {
	OldPath, NewPath, From, To string
	Page                       int
	Enabled, MapSettings       bool
}

type dllIndex map[string][]Mod

func installedDLLs(l Library) dllIndex {
	index := dllIndex{}
	for _, m := range l.Mods {
		if m.Kind == "natives" {
			key := strings.ToLower(m.Name)
			index[key] = append(index[key], m)
		}
	}
	return index
}
func (index dllIndex) match(next Mod) *DLLUpdate {
	if next.Nexus.ID == 0 || next.Problem != "" || next.Enabled {
		return nil
	}
	var plan *DLLUpdate
	for _, old := range index[strings.ToLower(next.Name)] {
		if strings.EqualFold(old.Path, next.Path) {
			continue
		}
		if old.Problem != "" || old.Nexus.ID != next.Nexus.ID || versionState(old.Nexus.Local, next.Nexus.Local) != "update" {
			if old.Enabled {
				return nil
			}
			continue
		}
		if plan != nil {
			return nil
		}
		plan = &DLLUpdate{OldPath: old.Path, NewPath: next.Path, From: old.Nexus.Local, To: next.Nexus.Local, Page: old.Nexus.ID, Enabled: old.Enabled, MapSettings: old.Nexus.ID == 10062 && strings.EqualFold(old.Name, "MapForGoblins.dll")}
	}
	return plan
}
func stagedDLL(dir, target string, c Candidate) Mod {
	m := Mod{Kind: c.Kind, Name: filepath.Base(c.Relative), Path: filepath.Join(dir, c.Relative), Source: filepath.Base(target)}
	m.Nexus = nexusStore{}.info(m)
	m.Path = filepath.Join(target, c.Relative)
	return m
}

// 无令牌时只允许合并管理器目录内已注册、未启用的新版。令牌模式下目标必须来自暂存索引。
func (a *App) UpdateDLL(token string, index int, plan DLLUpdate, keepMap bool) (err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	changed := errors.New("版本、来源或加载状态已变化，请刷新后重新确认")
	p, l, e := a.load()
	if e != nil {
		return e
	}
	names, e := a.decorate(l)
	if e != nil {
		return e
	}
	var next Mod
	var stage *staged
	if token != "" {
		stage = a.pending
		if stage == nil || stage.Token != token || index < 0 || index >= len(stage.Items) {
			return changed
		}
		item := stage.Items[index]
		if item.Upgrade == nil || *item.Upgrade != plan {
			return changed
		}
		next = stagedDLL(stage.dir, stage.target, item)
		if info, e := os.Lstat(filepath.Join(stage.dir, item.Relative)); e != nil || !info.Mode().IsRegular() {
			return changed
		}
	} else {
		for _, m := range l.Mods {
			if m.Path == plan.NewPath && m.Source != "" && m.Kind == "natives" {
				next = m
				break
			}
		}
	}
	fresh := installedDLLs(l).match(next)
	if fresh == nil || *fresh != plan || keepMap && !fresh.MapSettings {
		return changed
	}
	entries := p["natives"].([]any)
	var old map[string]any
	duplicate := -1
	for i, raw := range entries {
		entry := raw.(map[string]any)
		path := entry["path"].(string)
		if strings.EqualFold(path, plan.OldPath) {
			if old != nil || path != plan.OldPath {
				return changed
			}
			old = entry
		}
		if strings.EqualFold(path, next.Path) {
			if duplicate >= 0 || stage != nil || path != next.Path {
				return changed
			}
			duplicate = i
		}
	}
	if old == nil || (stage == nil && duplicate < 0) {
		return changed
	}
	old["path"] = next.Path
	if duplicate >= 0 {
		p["natives"] = append(entries[:duplicate], entries[duplicate+1:]...)
	}
	// 先备份当前清单，保留旧条目的加载顺序、可选标记及其他 ME3 字段。
	before, e := os.ReadFile(l.Profile)
	if e != nil {
		return e
	}
	if e = a.writeConfig("before-update.me3.bak", before, false); e != nil {
		return fmt.Errorf("备份加载配置失败：%w", e)
	}
	if alias := names[plan.OldPath]; alias != "" && names[next.Path] == "" {
		original, e := os.ReadFile(filepath.Join(a.home, "names.json"))
		if e != nil {
			return e
		}
		names[next.Path] = alias
		b, e := json.MarshalIndent(names, "", "  ")
		if e != nil {
			return e
		}
		if e = a.writeConfig("names.json", b, false); e != nil {
			return e
		}
		defer func() {
			if err != nil {
				err = errors.Join(err, a.writeConfig("names.json", original, false))
			}
		}()
	}
	if keepMap {
		dest := filepath.Dir(next.Path)
		if stage != nil {
			dest = filepath.Dir(filepath.Join(stage.dir, stage.Items[index].Relative))
		}
		resolved, e := filepath.EvalSymlinks(dest)
		if e != nil {
			return e
		}
		if !strings.EqualFold(resolved, dest) {
			return errors.New("不向链接目录迁移地图设置，请取消沿用设置后重试")
		}
		rollback, e := copyMapSettings(filepath.Dir(plan.OldPath), dest)
		if e != nil {
			return fmt.Errorf("沿用地图设置失败：%w", e)
		}
		if stage == nil {
			defer func() {
				if err != nil {
					err = errors.Join(err, rollback())
				}
			}()
		}
	}
	if stage != nil {
		return a.commitPackage(stage, p)
	}
	return a.save(p)
}

var hiddenMarkers = regexp.MustCompile(`(?i)^MapForGoblins_hidden_s[0-9]+\.txt$`)

// 作者要求保留旧 INI，由新版启动时补键。只复制指定数据文件，不迁移 DLL、日志或整个旧目录。
func copyMapSettings(src, dest string) (undo func() error, err error) {
	from, e := os.OpenRoot(src)
	if e != nil {
		return nil, e
	}
	defer from.Close()
	to, e := os.OpenRoot(dest)
	if e != nil {
		return nil, e
	}
	defer to.Close()
	entries, e := os.ReadDir(src)
	if e != nil {
		return nil, e
	}
	var copied []string
	const ini = "MapForGoblins.ini"
	const backup = ini + ".before-update.bak"
	backed := false
	rollback := func() error {
		target, e := os.OpenRoot(dest)
		if e != nil {
			return e
		}
		defer target.Close()
		for _, name := range copied {
			e = errors.Join(e, target.Remove(name))
		}
		if backed {
			e = errors.Join(e, target.Rename(backup, ini))
		}
		return e
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, rollback())
		}
	}()
	for _, entry := range entries {
		name := entry.Name()
		isINI := strings.EqualFold(name, ini)
		if !isINI && !hiddenMarkers.MatchString(name) {
			continue
		}
		data, e := readText(from, name)
		if e != nil {
			return nil, e
		}
		if _, e = to.Lstat(name); e == nil {
			if !isINI {
				continue
			}
			current, e := readText(to, name)
			if e != nil {
				return nil, e
			}
			if revision(current) == revision(data) {
				continue
			}
			if e = createCopy(to, backup, current); e != nil {
				return nil, e
			}
			if e = replaceText(to, ini, data, revision(current)); e != nil {
				return nil, errors.Join(e, to.Remove(backup))
			}
			backed = true
		} else if errors.Is(e, os.ErrNotExist) {
			if e = createCopy(to, name, data); e != nil {
				return nil, e
			}
			copied = append(copied, name)
		} else {
			return nil, e
		}
	}
	return rollback, nil
}
func createCopy(root *os.Root, name string, data []byte) error {
	f, e := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(data)
	if e = errors.Join(e, f.Close()); e != nil {
		return errors.Join(e, root.Remove(name))
	}
	return nil
}
