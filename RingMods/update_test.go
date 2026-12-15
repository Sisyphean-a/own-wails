package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDLLMatch(t *testing.T) {
	old := Mod{Kind: "natives", Path: "old", Name: "Plugin.dll", Enabled: true, Nexus: NexusInfo{ID: 12, Local: "1.9"}}
	next := Mod{Kind: "natives", Path: "new", Name: "plugin.dll", Nexus: NexusInfo{ID: 12, Local: "v1.10"}}
	matches := installedDLLs(Library{Mods: []Mod{old}})
	if plan := matches.match(next); plan == nil || !plan.Enabled {
		t.Fatal(plan)
	}
	for _, change := range []func(*Mod){func(m *Mod) { m.Nexus.ID = 0 }, func(m *Mod) { m.Nexus.ID = 13 }, func(m *Mod) { m.Name = "other.dll" }, func(m *Mod) { m.Nexus.Local = "1.9" }, func(m *Mod) { m.Nexus.Local = "1.8" }, func(m *Mod) { m.Nexus.Local = "beta" }, func(m *Mod) { m.Enabled = true }} {
		n := next
		change(&n)
		if matches.match(n) != nil {
			t.Fatal(n)
		}
	}
	other := old
	other.Path = "other"
	other.Enabled = false
	if installedDLLs(Library{Mods: []Mod{old, other}}).match(next) != nil {
		t.Fatal("存在多个旧版时不应推断替换对象")
	}
}

const mapDLL = "MapForGoblins.dll"
const mapINI = "MapForGoblins.ini"
const hiddenFile = "MapForGoblins_hidden_s2.txt"

func setupUpdate(t *testing.T) (*App, Preview) {
	t.Helper()
	exe, e := exec.LookPath("me3.exe")
	if e != nil {
		t.Skip("需要 ME3")
	}
	a := sample(t)
	a.exe = exe
	old := filepath.Join(t.TempDir(), mapDLL)
	putConfig(t, old, mapDLL, "old")
	putConfig(t, old, mapINI, "show_ammo=false\r\n")
	putConfig(t, old, hiddenFile, "hidden")
	if e = os.WriteFile(a.source, []byte("profileVersion='v1'\n[[supports]]\ngame='eldenring'\n[[natives]]\nload_early=true\npath='"+old+"'\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = a.Rename(old, "地图"); e != nil {
		t.Fatal(e)
	}
	if e = a.SetNexus(old, "10062", "2.1.6", false); e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	src := archive(t, dir, mapDLL, mapINI, "README.txt")
	named := filepath.Join(dir, "Vanilla or Randomizer - v2.1.7 10062 v2.1.7 2026-12-14T20-07Z Ls9XqlomK.zip")
	if e = os.Rename(src, named); e != nil {
		t.Fatal(e)
	}
	preview, e := a.Inspect(named)
	if e != nil || len(preview.Items) != 1 || preview.Items[0].Upgrade == nil {
		t.Fatal(preview, e)
	}
	return a, preview
}
func updateBytes(t *testing.T, path string) []byte {
	t.Helper()
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func TestDLLUpdate(t *testing.T) {
	for _, existing := range []bool{false, true} {
		a, preview := setupUpdate(t)
		plan := *preview.Items[0].Upgrade
		original := updateBytes(t, a.source)
		token := preview.Token
		if existing {
			if _, e := a.Install(token, []int{0}); e != nil {
				t.Fatal(e)
			}
			token = ""
			l, e := a.List()
			if e != nil || len(l.Mods) != 2 || l.Mods[1].Upgrade == nil || *l.Mods[1].Upgrade != plan {
				t.Fatal(l, e)
			}
		}
		bad := plan
		bad.NewPath = a.source
		if e := a.UpdateDLL(token, 0, bad, true); e == nil {
			t.Fatal("接受了无效目标")
		}
		if e := a.UpdateDLL(token, 0, plan, true); e != nil {
			t.Fatal(e)
		}
		l, e := a.List()
		if e != nil || len(l.Mods) != 1 {
			t.Fatal(l, e)
		}
		m := l.Mods[0]
		if m.Path != plan.NewPath || !m.Enabled || m.Nexus.Local != "v2.1.7" || m.Alias != "地图" || m.Upgrade != nil {
			t.Fatal(m)
		}
		p, _, e := a.load()
		if e != nil || p["natives"].([]any)[0].(map[string]any)["load_early"] != true {
			t.Fatal(p, e)
		}
		if !bytes.Equal(original, updateBytes(t, a.source)) || string(updateBytes(t, plan.OldPath)) != "old" {
			t.Fatal("原版被修改")
		}
		for file, want := range map[string]string{mapDLL: "test", mapINI: "show_ammo=false\r\n", mapINI + ".before-update.bak": "test", hiddenFile: "hidden"} {
			if got := string(updateBytes(t, filepath.Join(filepath.Dir(m.Path), file))); got != want {
				t.Fatal(file, got)
			}
		}
		if e = a.UpdateDLL(token, 0, plan, true); e == nil {
			t.Fatal("重复更新")
		}
	}
}
func TestDLLUpdateRollback(t *testing.T) {
	for _, existing := range []bool{false, true} {
		a, preview := setupUpdate(t)
		plan := *preview.Items[0].Upgrade
		token := preview.Token
		if existing {
			if _, e := a.Install(token, []int{0}); e != nil {
				t.Fatal(e)
			}
			token = ""
		}
		a.exe = filepath.Join(a.home, "missing.exe")
		if e := a.UpdateDLL(token, 0, plan, true); e == nil {
			t.Fatal("校验失败未报错")
		}
		names, e := a.names()
		if e != nil || names[plan.NewPath] != "" {
			t.Fatal(names, e)
		}
		l, e := a.List()
		if e != nil || l.Mods[0].Path != plan.OldPath {
			t.Fatal(l, e)
		}
		if existing {
			if len(l.Mods) != 2 || string(updateBytes(t, filepath.Join(filepath.Dir(plan.NewPath), mapINI))) != "test" {
				t.Fatal(l)
			}
			for _, name := range []string{hiddenFile, mapINI + ".before-update.bak"} {
				if _, e = os.Stat(filepath.Join(filepath.Dir(plan.NewPath), name)); !os.IsNotExist(e) {
					t.Fatal(name, e)
				}
			}
		} else if _, e = os.Stat(plan.NewPath); !os.IsNotExist(e) {
			t.Fatal(e)
		}
	}
}
func TestDLLUpdateChanged(t *testing.T) {
	a, preview := setupUpdate(t)
	plan := *preview.Items[0].Upgrade
	if e := a.Toggle(plan.OldPath, false); e != nil {
		t.Fatal(e)
	}
	if e := a.UpdateDLL(preview.Token, 0, plan, false); e == nil {
		t.Fatal("预览后旧条目发生变化")
	}
	if e := a.Discard(preview.Token); e != nil {
		t.Fatal(e)
	}
}
