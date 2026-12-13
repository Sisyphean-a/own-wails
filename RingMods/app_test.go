package main

import (
	"archive/zip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func archive(t *testing.T, dir string, names ...string) string {
	t.Helper()
	path := filepath.Join(dir, "示例.zip")
	f, e := os.Create(path)
	if e != nil {
		t.Fatal(e)
	}
	z := zip.NewWriter(f)
	for _, name := range names {
		w, e := z.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = w.Write([]byte("test")); e != nil {
			t.Fatal(e)
		}
	}
	if e = z.Close(); e != nil {
		t.Fatal(e)
	}
	if e = f.Close(); e != nil {
		t.Fatal(e)
	}
	return path
}
func sample(t *testing.T) *App {
	dir := t.TempDir()
	a := &App{home: filepath.Join(dir, "home"), source: filepath.Join(dir, "original.me3")}
	if e := os.WriteFile(a.source, []byte("profileVersion = 'v1'\n[[supports]]\ngame = 'eldenring'\n"), 0600); e != nil {
		t.Fatal(e)
	}
	return a
}
func installOne(a *App, src string) (string, error) {
	p, e := a.Inspect(src)
	if e != nil {
		return "", e
	}
	paths, e := a.Install(p.Token, []int{0})
	if e != nil {
		return "", e
	}
	return filepath.Base(paths[0]), nil
}
func TestReject(t *testing.T) {
	for _, names := range [][]string{{"../escape.dll"}, {"C:/bad.dll"}, {"dinput8.dll"}, {"readme.txt"}, {"setup.exe"}, {"a.dll", "a.dll"}} {
		a := sample(t)
		src := archive(t, t.TempDir(), names...)
		_, e := a.Inspect(src)
		if e == nil || strings.Contains(e.Error(), "ME3") {
			t.Fatalf("%v: %v", names, e)
		}
		entries, e := os.ReadDir(filepath.Join(a.home, "mods"))
		if e != nil || len(entries) != 0 {
			t.Fatal(entries, e)
		}
	}
}
func TestValidationRollback(t *testing.T) {
	a := sample(t)
	a.exe = filepath.Join(a.home, "missing.exe")
	if _, e := installOne(a, archive(t, t.TempDir(), "one.dll")); e == nil {
		t.Fatal("missing ME3")
	}
	l, e := a.List()
	if e != nil || len(l.Mods) != 0 || l.Profile != a.source {
		t.Fatal(l, e)
	}
	entries, e := os.ReadDir(filepath.Join(a.home, "mods"))
	if e != nil || len(entries) != 0 {
		t.Fatal(entries, e)
	}
}
func TestME3(t *testing.T) {
	exe, e := exec.LookPath("me3.exe")
	if e != nil {
		t.Skip("需要 ME3")
	}
	a := sample(t)
	a.exe = exe
	if path := os.Getenv("RING_TEST_PROFILE"); path != "" {
		a.source = path
	}
	orig, e := os.ReadFile(a.source)
	if e != nil {
		t.Fatal(e)
	}
	l, e := a.List()
	if e != nil {
		t.Fatal(e)
	}
	n := len(l.Mods)
	t.Log("原条目数", n)
	src := archive(t, t.TempDir(), "some/test.dll", "some/test.ini")
	if _, e = installOne(a, src); e != nil {
		t.Fatal(e)
	}
	if _, e = installOne(a, src); e == nil {
		t.Fatal("重复导入")
	}
	l, e = a.List()
	if e != nil || len(l.Mods) != n+1 {
		t.Fatal(l, e)
	}
	var m Mod
	for _, item := range l.Mods {
		if item.Name == "test.dll" {
			m = item
		}
	}
	if m.Path == "" || m.Enabled {
		t.Fatal(l)
	}
	if _, e = os.Stat(filepath.Join(filepath.Dir(m.Path), "test.ini")); e != nil {
		t.Fatal(e)
	}
	if e = a.Toggle(m.Path, true); e != nil {
		t.Fatal(e)
	}
	folder := t.TempDir()
	if e = os.Mkdir(filepath.Join(folder, "chr"), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(folder, "chr", "test.dcx"), nil, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = installOne(a, folder); e != nil {
		t.Fatal(e)
	}
	l, e = a.List()
	if e != nil || len(l.Mods) != n+2 || l.Mods[n+1].Kind != "packages" {
		t.Fatal(l, e)
	}
	found := false
	for _, item := range l.Mods {
		if item.Path == m.Path && item.Enabled {
			found = true
		}
	}
	if !found {
		t.Fatal(l)
	}
	if e = a.Toggle(m.Path, false); e != nil {
		t.Fatal(e)
	}
	l, e = a.List()
	if e != nil || len(l.Mods) != n+2 {
		t.Fatal(l, e)
	}
	for _, item := range l.Mods {
		if item.Path == m.Path && item.Enabled {
			t.Fatal("插件仍启用")
		}
	}
	standalone := filepath.Join(t.TempDir(), "single.dll")
	if e = os.WriteFile(standalone, []byte("test"), 0600); e != nil {
		t.Fatal(e)
	}
	if name, err := installOne(a, standalone); err != nil || name != "single.dll" {
		t.Fatal(name, err)
	}
	after, e := os.ReadFile(a.source)
	if e != nil || string(orig) != string(after) {
		t.Fatal("原配置变化", e)
	}
}
