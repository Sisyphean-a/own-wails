package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func configSample(t *testing.T) (*App, string) {
	t.Helper()
	a := sample(t)
	dir := t.TempDir()
	mod := filepath.Join(dir, "test.dll")
	if e := os.WriteFile(mod, nil, 0600); e != nil {
		t.Fatal(e)
	}
	f, e := os.OpenFile(a.source, os.O_APPEND|os.O_WRONLY, 0)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.WriteString("\n[[natives]]\npath = '" + mod + "'\n"); e != nil {
		t.Fatal(e)
	}
	if e = f.Close(); e != nil {
		t.Fatal(e)
	}
	return a, mod
}
func putConfig(t *testing.T, mod, file, data string) string {
	t.Helper()
	path := filepath.Join(filepath.Dir(mod), file)
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(path, []byte(data), 0600); e != nil {
		t.Fatal(e)
	}
	return path
}
func TestConfigRoundTrip(t *testing.T) {
	a, mod := configSample(t)
	original := utf8BOM + "; 配置\r\n[game]\r\nspeed=1\r\n"
	path := putConfig(t, mod, "test.ini", original)
	d, e := a.ReadConfig(mod, "test.ini", false)
	if e != nil || d.HasBackup || d.Text != "; 配置\n[game]\nspeed=1\n" {
		t.Fatal(d, e)
	}
	next, e := a.SaveConfig(mod, "test.ini", d.Revision, strings.Replace(d.Text, "=1", "=2", 1))
	if e != nil || !next.HasBackup {
		t.Fatal(next, e)
	}
	b, e := os.ReadFile(path)
	if e != nil || string(b) != strings.Replace(original, "=1", "=2", 1) {
		t.Fatal(string(b), e)
	}
	if _, e = a.SaveConfig(mod, "test.ini", d.Revision, "oops"); !errors.Is(e, errConfigChanged) {
		t.Fatal(e)
	}
	locked, e := os.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	_, saveErr := a.SaveConfig(mod, "test.ini", next.Revision, "speed=3")
	if e = locked.Close(); e != nil {
		t.Fatal(e)
	}
	if saveErr == nil {
		t.Fatal("没有拒绝替换被占用的文件")
	}
	prev, e := a.ReadConfig(mod, "test.ini", true)
	if e != nil || prev != (ConfigDocument{Path: d.Path, Format: d.Format, Text: d.Text, Revision: d.Revision, HasBackup: true}) {
		t.Fatal(prev, e)
	}
	if _, e = a.SaveConfig(mod, "test.ini", next.Revision, prev.Text); e != nil {
		t.Fatal(e)
	}
	b, e = os.ReadFile(path)
	if e != nil || string(b) != original {
		t.Fatal(e)
	}
}
func TestConfigBoundaries(t *testing.T) {
	a, mod := configSample(t)
	files, e := a.ConfigFiles(mod)
	if e != nil || len(files) != 0 {
		t.Fatal(e, files)
	}
	for _, name := range []string{"config/data.json", "Test.toml", "lang/zh.json", "notes.txt", "test/extra.cfg"} {
		putConfig(t, mod, name, "{}")
	}
	files, e = a.ConfigFiles(mod)
	if e != nil || len(files) != 3 || !slices.Contains(files, filepath.FromSlash("config/data.json")) {
		t.Fatal(e, files)
	}
	for _, file := range []string{"test.dll", "notes.txt", "..\\Test.toml", "lang\\zh.json", a.source} {
		if _, e = a.ReadConfig(mod, file, false); e == nil {
			t.Fatal(file)
		}
	}
	if _, e = a.ConfigFiles(a.source); e == nil {
		t.Fatal("未注册模组")
	}
	for _, file := range []string{"Test.toml", filepath.FromSlash("config/data.json")} {
		d, e := a.ReadConfig(mod, file, false)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = a.SaveConfig(mod, file, d.Revision, "[bad"); e == nil {
			t.Fatal("无效格式", file)
		}
		again, e := a.ReadConfig(mod, file, false)
		if e != nil || d != again {
			t.Fatal(again, e)
		}
	}
	putConfig(t, mod, "game.ini", "\xff\x00")
	if _, e = a.ReadConfig(mod, "game.ini", false); e == nil {
		t.Fatal("二进制文件")
	}
}
func TestConfigRealCopies(t *testing.T) {
	if os.Getenv("RING_TEST_CONFIG") != "1" {
		t.Skip("需显式启用本地模组只读检查")
	}
	live := App{home: filepath.Join(os.Getenv("LOCALAPPDATA"), "RingMods")}
	l, e := live.List()
	if e != nil {
		t.Fatal(e)
	}
	for _, m := range l.Mods {
		files, e := live.ConfigFiles(m.Path)
		if e != nil {
			t.Fatal(e)
		}
		t.Log(m.Name, files)
		for _, name := range files {
			doc, e := live.ReadConfig(m.Path, name, false)
			if e != nil {
				t.Fatal(e)
			}
			original, e := os.ReadFile(doc.Path)
			if e != nil {
				t.Fatal(e)
			}
			a, mod := configSample(t)
			path := putConfig(t, mod, filepath.Base(name), string(original))
			updated, e := a.SaveConfig(mod, filepath.Base(name), doc.Revision, doc.Text+"\n")
			if e != nil {
				t.Fatal(name, e)
			}
			if _, e = a.SaveConfig(mod, filepath.Base(name), updated.Revision, doc.Text); e != nil {
				t.Fatal(name, e)
			}
			restored, e := os.ReadFile(path)
			if e != nil || string(original) != string(restored) {
				t.Fatal(name, e)
			}
		}
	}
}
