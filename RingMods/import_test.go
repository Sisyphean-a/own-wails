package main

import (
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestArchiveFormats(t *testing.T) {
	// 最小样本：7z 包含一个资源和一个模拟插件，RAR4 只包含模拟插件。
	for ext, data := range map[string]string{
		"7z":  "N3q8ryccAAR3WCKjkAAAAAAAAAAhAAAAAAAAAKJW+JQBAA1yZXNvdXJjZXBsdWdpbgAAAIEzB64PzxYxDAfIQ39Bsfr931/lO9ZHrqolJlsr1wybXUSzqFKG97cAnmX3VaF8cQbaLxnPAPzz0ahl+N8RfGO5MKQ1D5I0NKHpsERDmU4F4dtBMK8OuajJEcmD1v231zk2UqGaPn5uhv4VtyTRIylY5ozjWn3Am6TNlgAXBhIBCX4ABwsBAAEjAwEBBV0AEAAADIDuCgGdCNBxAAA=",
		"rar": "UmFyIRoHAM+QcwAADQAAAAAAAADKXHQAgDAABgAAAAYAAAAClCdu6QAAAAAUMBAAIAAAAE91dGVyL3BsdWdpbi5kbGxwbHVnaW4EsHsAAAcA",
	} {
		t.Run(ext, func(t *testing.T) {
			a := sample(t)
			src := filepath.Join(t.TempDir(), "示例."+ext)
			b, e := base64.StdEncoding.DecodeString(data)
			if e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(src, b, 0600); e != nil {
				t.Fatal(e)
			}
			p, e := a.Inspect(src)
			if e != nil {
				t.Fatal(e)
			}
			if len(p.Items) == 0 || p.Items[len(p.Items)-1].Relative != filepath.Join("Outer", "plugin.dll") {
				t.Fatal(p)
			}
			if ext == "7z" && (len(p.Items) != 2 || p.Items[0].Relative != filepath.Join("Outer", "mod")) {
				t.Fatal(p)
			}
			if e = a.Discard(p.Token); e != nil {
				t.Fatal(e)
			}
			if _, e = os.Stat(filepath.Join(a.home, p.Token)); !os.IsNotExist(e) {
				t.Fatal("取消后残留暂存目录")
			}
			if _, e = a.Install(p.Token, []int{0}); e == nil {
				t.Fatal("已取消的预览仍可安装")
			}
		})
	}
}
func TestSelectionAndNames(t *testing.T) {
	a := sample(t)
	var e error
	a.exe, e = exec.LookPath("me3.exe")
	if e != nil {
		t.Skip("需要 ME3")
	}
	src := archive(t, t.TempDir(), "A/mod/chr/one.dcx", "A/mod/regulation.bin", "A/mod/parts/two.dcx", "A/main.dll", "A/main.ini", "B/mod/regulation.bin", "B/main.dll", "dinput8.dll", "setup.exe")
	p, e := a.Inspect(src)
	if e != nil {
		t.Fatal(e)
	}
	if len(p.Items) != 4 || len(p.Warnings) != 2 || !p.Items[1].Regulation || !p.Items[3].Regulation {
		t.Fatal(p)
	}
	for _, bad := range [][]int{nil, {-1}, {0, 0}, {4}} {
		if _, e = a.Install(p.Token, bad); e == nil {
			t.Fatal(bad)
		}
	}
	paths, e := a.Install(p.Token, []int{0, 1, 3})
	if e != nil {
		t.Fatal(e)
	}
	l, e := a.List()
	if e != nil || len(l.Mods) != 3 {
		t.Fatal(l, e)
	}
	for _, m := range l.Mods {
		if m.Enabled || m.Problem != "" {
			t.Fatal(m)
		}
	}
	if _, e = os.Stat(filepath.Join(filepath.Dir(paths[0]), "main.ini")); e != nil {
		t.Fatal(e)
	}
	if e = a.Toggle(paths[1], true); e != nil {
		t.Fatal(e)
	}
	if e = a.Toggle(paths[2], true); e == nil || !strings.Contains(e.Error(), "regulation.bin") {
		t.Fatal(e)
	}
	before, e := os.ReadFile(a.target())
	if e != nil {
		t.Fatal(e)
	}
	if e = a.Rename(paths[1], "  角色美化  "); e != nil {
		t.Fatal(e)
	}
	reopened := &App{home: a.home, source: a.source, exe: a.exe}
	l, e = reopened.List()
	if e != nil || l.Mods[1].Alias != "角色美化" || l.Mods[2].Alias != "" {
		t.Fatal(l, e)
	}
	if e = reopened.Rename(paths[1], ""); e != nil {
		t.Fatal(e)
	}
	l, e = reopened.List()
	if e != nil || l.Mods[1].Alias != "" {
		t.Fatal(l, e)
	}
	after, e := os.ReadFile(a.target())
	if e != nil || string(before) != string(after) {
		t.Fatal("改名影响了配置")
	}
}
func TestLooseResources(t *testing.T) {
	a := sample(t)
	p, e := a.Inspect(archive(t, t.TempDir(), "汉化/msg/zhocn/item.msgbnd.dcx", "外观/bd.partsbnd.dcx", "外观/c0000.chrbnd.dcx"))
	if e != nil {
		t.Fatal(e)
	}
	if len(p.Items) != 2 {
		t.Fatal(p)
	}
	for _, rel := range []string{"外观/parts/bd.partsbnd.dcx", "外观/chr/c0000.chrbnd.dcx", "汉化/msg/zhocn/item.msgbnd.dcx"} {
		if _, e = os.Stat(filepath.Join(a.home, p.Token, rel)); e != nil {
			t.Fatal(e)
		}
	}
	if e = a.Discard(p.Token); e != nil {
		t.Fatal(e)
	}
	dir := filepath.Join(t.TempDir(), "parts")
	if e = os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(dir, "test.dcx"), nil, 0600); e != nil {
		t.Fatal(e)
	}
	p, e = a.Inspect(dir)
	if e != nil || len(p.Items) != 1 || p.Items[0].Relative != "." {
		t.Fatal(p, e)
	}
}
