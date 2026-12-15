package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/pelletier/go-toml/v2"
)

type App struct {
	ctx               context.Context
	mu                sync.Mutex
	home, source, exe string
	pending           *staged
	cancelCheck       context.CancelFunc
}
type Mod struct {
	Upgrade                         *DLLUpdate
	Nexus                           NexusInfo
	Name, Path, Kind, Alias, Source string
	Enabled                         bool
	Problem                         string
}
type Library struct {
	Mods    []Mod
	Profile string
}
type profile map[string]any

func (a *App) target() string { return filepath.Join(a.home, "RingMods.me3") }
func (a *App) load() (profile, Library, error) {
	l := Library{Profile: a.target(), Mods: []Mod{}}
	b, err := os.ReadFile(l.Profile)
	if errors.Is(err, os.ErrNotExist) {
		l.Profile = a.source
		b, err = os.ReadFile(l.Profile)
	}
	if err != nil {
		return nil, l, err
	}
	var p profile
	if err = toml.Unmarshal(b, &p); err != nil {
		return nil, l, err
	}
	games, _ := p["supports"].([]any)
	supported := false
	for _, g := range games {
		m, _ := g.(map[string]any)
		if m["game"] == "eldenring" {
			supported = true
		}
	}
	if !supported || p["profileVersion"] != "v1" {
		return nil, l, errors.New("需要 ME3 v1 艾尔登法环配置")
	}
	for _, kind := range []string{"natives", "packages"} {
		entries, ok := p[kind].([]any)
		if !ok && p[kind] != nil {
			return nil, l, fmt.Errorf("无法读取 %s", kind)
		}
		for _, raw := range entries {
			entry, _ := raw.(map[string]any)
			path, _ := entry["path"].(string)
			if !filepath.IsAbs(path) {
				return nil, l, fmt.Errorf("无法迁移相对路径：%s", path)
			}
			enabled, ok := entry["enabled"].(bool)
			if !ok {
				if entry["enabled"] != nil {
					return nil, l, errors.New("启用状态格式不正确")
				}
				enabled = true
			}
			m := Mod{Name: filepath.Base(path), Path: path, Kind: kind, Enabled: enabled}
			info, e := os.Stat(path)
			if e != nil {
				m.Problem = e.Error()
			} else if info.IsDir() != (kind == "packages") {
				m.Problem = "文件类型不符"
			}
			l.Mods = append(l.Mods, m)
		}
	}
	return p, l, nil
}
func (a *App) List() (Library, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	l, err := a.library()
	if err == nil {
		matches := installedDLLs(l)
		for i, m := range l.Mods {
			if m.Source != "" && !m.Enabled && m.Kind == "natives" {
				l.Mods[i].Upgrade = matches.match(m)
			}
		}
	}
	return l, err
}

func (a *App) library() (Library, error) {
	_, l, e := a.load()
	if e != nil {
		return l, e
	}
	_, e = a.decorate(l)
	return l, e
}

func (a *App) decorate(l Library) (map[string]string, error) {
	names, e := a.names()
	if e != nil {
		return nil, e
	}
	links, err := a.nexusData()
	if err != nil {
		return nil, err
	}
	for i, m := range l.Mods {
		l.Mods[i].Alias = names[m.Path]
		if rel, err := filepath.Rel(filepath.Join(a.home, "mods"), m.Path); err == nil && filepath.IsLocal(rel) {
			l.Mods[i].Source, _, _ = strings.Cut(rel, string(filepath.Separator))
		}
		l.Mods[i].Nexus = links.info(l.Mods[i])
	}
	return names, nil
}

func (a *App) names() (map[string]string, error) {
	names := map[string]string{}
	b, e := os.ReadFile(filepath.Join(a.home, "names.json"))
	if errors.Is(e, os.ErrNotExist) {
		return names, nil
	}
	if e != nil {
		return nil, e
	}
	if e = json.Unmarshal(b, &names); e != nil || names == nil {
		return nil, errors.New("显示名称文件 names.json 格式错误，请检查文件")
	}
	return names, nil
}

// 别名不写入 ME3，也不改变 DLL 文件名或相邻配置文件的位置。
func (a *App) Rename(path, name string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, l, e := a.load()
	if e != nil {
		return e
	}
	found := false
	for _, m := range l.Mods {
		if m.Path == path {
			found = true
			break
		}
	}
	if !found {
		return errors.New("模组已变更，请刷新")
	}
	name = strings.TrimSpace(name)
	if strings.ContainsAny(name, "\r\n\t\x00") {
		return errors.New("名称不能包含控制字符")
	}
	names, e := a.names()
	if e != nil {
		return e
	}
	if name == "" {
		delete(names, path)
	} else {
		names[path] = name
	}
	b, e := json.MarshalIndent(names, "", "  ")
	if e != nil {
		return e
	}
	return a.writeConfig("names.json", b, false)
}

func (a *App) command(args ...string) *exec.Cmd {
	c := exec.Command(a.exe, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return c
}
func (a *App) save(p profile) error {
	b, e := toml.Marshal(p)
	if e != nil {
		return e
	}
	return a.writeConfig("RingMods.me3", b, true)
}

func (a *App) writeConfig(name string, b []byte, verify bool) error {
	if e := os.MkdirAll(a.home, 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(a.home, "profile-*.me3")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	if verify {
		if out, e := a.command("-q", "profile", "show", "-f", f.Name()).CombinedOutput(); e != nil {
			return fmt.Errorf("ME3 校验失败：%w %s", e, out)
		}
	}
	return os.Rename(f.Name(), filepath.Join(a.home, name))
}
func (a *App) Toggle(path string, on bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	p, l, e := a.load()
	if e != nil {
		return e
	}
	for _, m := range l.Mods {
		if m.Path == path {
			if on && m.Problem != "" {
				return errors.New(m.Problem)
			}
			if on {
				for _, other := range l.Mods {
					if other.Path == path || !other.Enabled || other.Kind != m.Kind {
						continue
					}
					if m.Kind == "natives" && strings.EqualFold(m.Name, other.Name) {
						return fmt.Errorf("同名插件已启用，请先停用 %s", other.Path)
					}
					if m.Kind == "packages" {
						_, first := os.Stat(filepath.Join(path, "regulation.bin"))
						_, second := os.Stat(filepath.Join(other.Path, "regulation.bin"))
						if first == nil && second == nil {
							return fmt.Errorf("两个资源包都包含 regulation.bin，无法自动合并。请先停用 %s", other.Path)
						}
					}
				}
			}
			for _, raw := range p[m.Kind].([]any) {
				entry := raw.(map[string]any)
				if entry["path"] == path {
					entry["enabled"] = on
				}
			}
			return a.save(p)
		}
	}
	return errors.New("条目已改变，请刷新")
}
func (a *App) Launch() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, l, e := a.load()
	if e != nil {
		return e
	}
	for _, m := range l.Mods {
		if m.Enabled && m.Problem != "" {
			return errors.New(m.Problem)
		}
	}
	cmd := a.command("launch", "-g", "eldenring", "-p", l.Profile, "--online=false")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if e = cmd.Start(); e != nil {
		return fmt.Errorf("ME3 启动失败：%w", e)
	}
	// ME3 可能一直等到游戏退出才返回，采集器必须先独立启动。
	diagErr := a.recordSession(l.Mods)
	if e = cmd.Wait(); e != nil {
		return fmt.Errorf("ME3 启动失败：%w %s", e, strings.TrimSpace(out.String()))
	}
	if diagErr != nil {
		return fmt.Errorf("已执行 ME3 启动，但卡顿记录未启动：%w", diagErr)
	}
	return nil
}
