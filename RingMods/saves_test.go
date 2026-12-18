package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type saveTestEntry struct {
	name  string
	data  string
	store bool
	dir   bool
	link  bool
}

func saveTestApp(t *testing.T) (*App, string, string) {
	t.Helper()
	dir := t.TempDir()
	appdata := filepath.Join(dir, "AppData")
	if err := os.MkdirAll(appdata, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APPDATA", appdata)
	a := &App{home: filepath.Join(dir, "RingMods")}
	return a, appdata, filepath.Join(appdata, "EldenRing")
}

func saveTestWrite(t *testing.T, name, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func saveTestRead(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func saveTestZip(t *testing.T, name string, entries []saveTestEntry) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.store {
			h.Method = zip.Store
		}
		if e.dir {
			h.SetMode(fs.ModeDir | 0755)
		}
		if e.link {
			h.SetMode(fs.ModeSymlink | 0777)
		}
		wr, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if !e.dir && e.data != "" {
			if _, err := wr.Write([]byte(e.data)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func saveTestZipContents(t *testing.T, name string) map[string]string {
	t.Helper()
	zr, err := zip.OpenReader(name)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	out := make(map[string]string)
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name] = string(b)
	}
	return out
}

func saveTestNoTemp(t *testing.T, appdata string) {
	t.Helper()
	entries, err := os.ReadDir(appdata)
	if err != nil {
		t.Fatal(err)
	}
	for _, de := range entries {
		if strings.HasPrefix(de.Name(), ".RingMods-restore-") {
			t.Fatalf("残留恢复临时目录：%s", de.Name())
		}
	}
}

func TestBackupSavesAndList(t *testing.T) {
	a, _, src := saveTestApp(t)
	if err := os.MkdirAll(filepath.Join(src, "123"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := a.BackupSaves(""); err == nil {
		t.Fatal("空目录不应生成备份")
	}
	entries, err := os.ReadDir(filepath.Join(a.home, "backups"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("失败后残留文件：%v %v", entries, err)
	}
	save := filepath.Join(src, "123", "ER0000.sl2")
	config := filepath.Join(src, "GraphicsConfig.xml")
	saveTestWrite(t, save, "第一份")
	saveTestWrite(t, config, "配置")
	p1, err := a.BackupSaves("第一份备注")
	if err != nil {
		t.Fatal(err)
	}
	saveTestWrite(t, save, "第二份")
	p2, err := a.BackupSaves("第二份备注")
	if err != nil {
		t.Fatal(err)
	}
	if p1 == p2 {
		t.Fatal("两次备份路径重复")
	}
	backups := filepath.Join(a.home, "backups")
	if filepath.Dir(p1) != backups || filepath.Dir(p2) != backups {
		t.Fatalf("备份未写入目录：%s %s", p1, p2)
	}
	for path, want := range map[string]string{p1: "第一份", p2: "第二份"} {
		got := saveTestZipContents(t, path)
		if got["123/ER0000.sl2"] != want || got["GraphicsConfig.xml"] != "配置" {
			t.Fatalf("备份内容错误：%v", got)
		}
	}
	lib, err := a.ListBackups()
	if err != nil {
		t.Fatal(err)
	}
	if lib.Auto || lib.Directory != backups || len(lib.Entries) != 2 {
		t.Fatalf("备份列表错误：%+v", lib)
	}
	notes := map[string]string{filepath.Base(p1): "第一份备注", filepath.Base(p2): "第二份备注"}
	for _, e := range lib.Entries {
		if notes[e.Name] != e.Note {
			t.Fatalf("备注错误：%+v", e)
		}
		fi, err := os.Stat(filepath.Join(backups, e.Name))
		if err != nil || e.Size != fi.Size() {
			t.Fatalf("大小错误：%+v %v", e, err)
		}
		if _, err := time.Parse(time.DateTime, e.Created); err != nil {
			t.Fatalf("创建时间格式错误：%+v %v", e, err)
		}
	}
}

func TestAutoBackupSettingAndLaunch(t *testing.T) {
	a, _, src := saveTestApp(t)
	lib, err := a.ListBackups()
	if err != nil {
		t.Fatal(err)
	}
	if lib.Auto {
		t.Fatal("自动备份默认应关闭")
	}
	if err := a.SetAutoBackup(true); err != nil {
		t.Fatal(err)
	}
	other := &App{home: a.home}
	lib, err = other.ListBackups()
	if err != nil || !lib.Auto {
		t.Fatalf("自动备份设置未持久化：%+v %v", lib, err)
	}
	if err := a.autoBackupBeforeLaunch(); err == nil || !strings.Contains(err.Error(), "启动前自动备份失败") {
		t.Fatalf("缺少存档时应阻止启动：%v", err)
	}
	saveTestWrite(t, filepath.Join(src, "123", "ER0000.sl2"), "存档")
	if err := a.autoBackupBeforeLaunch(); err != nil {
		t.Fatal(err)
	}
	lib, err = a.ListBackups()
	if err != nil || len(lib.Entries) != 1 || lib.Entries[0].Note != "启动前自动备份" {
		t.Fatalf("启动前备份未生成：%+v %v", lib, err)
	}
	if err := a.SetAutoBackup(false); err != nil {
		t.Fatal(err)
	}
	if err := a.autoBackupBeforeLaunch(); err != nil {
		t.Fatal(err)
	}
	lib, err = a.ListBackups()
	if err != nil || len(lib.Entries) != 1 {
		t.Fatalf("关闭后不应再备份：%+v %v", lib, err)
	}
}

func TestRestoreBackup(t *testing.T) {
	oldGame := gamePID
	gamePID = func(string) (uint32, error) { return 0, nil }
	t.Cleanup(func() { gamePID = oldGame })
	a, appdata, src := saveTestApp(t)
	savePath := filepath.Join(src, "123", "ER0000.sl2")
	configPath := filepath.Join(src, "GraphicsConfig.xml")
	saveTestWrite(t, savePath, "旧存档")
	saveTestWrite(t, configPath, "旧配置")
	original, err := a.BackupSaves("原始备份")
	if err != nil {
		t.Fatal(err)
	}
	saveTestWrite(t, savePath, "当前存档")
	saveTestWrite(t, configPath, "当前配置")
	extra := filepath.Join(src, "123", "extra.bak")
	saveTestWrite(t, extra, "额外文件")
	safety, err := a.RestoreBackup(filepath.Base(original))
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(safety) {
		t.Fatalf("安全备份路径无效：%s", safety)
	}
	if got := saveTestRead(t, savePath); got != "旧存档" {
		t.Fatalf("存档未恢复：%q", got)
	}
	if got := saveTestRead(t, configPath); got != "当前配置" {
		t.Fatalf("当前配置未保留：%q", got)
	}
	if _, err := os.Stat(extra); !os.IsNotExist(err) {
		t.Fatalf("目录替换未移除旧文件：%v", err)
	}
	backup := saveTestZipContents(t, safety)
	if backup["123/ER0000.sl2"] != "当前存档" || backup["GraphicsConfig.xml"] != "当前配置" || backup["123/extra.bak"] != "额外文件" {
		t.Fatalf("恢复前备份内容错误：%v", backup)
	}
	if _, err := os.Stat(original); err != nil {
		t.Fatalf("原备份不应被删除：%v", err)
	}
	lib, err := a.ListBackups()
	if err != nil || len(lib.Entries) != 2 {
		t.Fatalf("备份列表错误：%+v %v", lib, err)
	}
	foundSafety := false
	for _, e := range lib.Entries {
		if filepath.Join(lib.Directory, e.Name) == safety {
			foundSafety = true
			if e.Note != "恢复前自动备份" {
				t.Fatalf("恢复前备份备注错误：%+v", e)
			}
		}
	}
	if !foundSafety {
		t.Fatal("列表缺少恢复前备份")
	}
	// 通过相同入口撤销恢复，证明安全副本能找回被移除的文件。
	if _, err := a.RestoreBackup(filepath.Base(safety)); err != nil {
		t.Fatal(err)
	}
	if saveTestRead(t, savePath) != "当前存档" || saveTestRead(t, extra) != "额外文件" {
		t.Fatal("安全备份未能撤销目录替换")
	}
	saveTestNoTemp(t, appdata)
}

func TestRestoreBackupRejectsInvalidInput(t *testing.T) {
	oldGame := gamePID
	gamePID = func(string) (uint32, error) { return 0, nil }
	t.Cleanup(func() { gamePID = oldGame })
	a, appdata, src := saveTestApp(t)
	savePath := filepath.Join(src, "123", "ER0000.sl2")
	configPath := filepath.Join(src, "GraphicsConfig.xml")
	saveTestWrite(t, savePath, "旧存档")
	saveTestWrite(t, configPath, "旧配置")
	valid, err := a.BackupSaves("原始")
	if err != nil {
		t.Fatal(err)
	}
	saveTestWrite(t, savePath, "当前存档")
	saveTestWrite(t, configPath, "当前配置")
	backups := filepath.Join(a.home, "backups")
	crcZip := filepath.Join(backups, "crc.zip")
	saveTestZip(t, crcZip, []saveTestEntry{{name: "123/ER0000.sl2", data: "SAVE-BODY-0123456789", store: true}})
	crc, err := os.ReadFile(crcZip)
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(crc, []byte("SAVE-BODY-0123456789"))
	if i < 0 {
		t.Fatal("找不到测试 ZIP 内容")
	}
	crc[i] ^= 1
	if err := os.WriteFile(crcZip, crc, 0600); err != nil {
		t.Fatal(err)
	}
	badZips := map[string][]saveTestEntry{
		"slip.zip":      {{name: "../evil.sl2", data: "坏"}},
		"abs.zip":       {{name: "/evil.sl2", data: "坏"}},
		"backslash.zip": {{name: `123\ER0000.sl2`, data: "坏"}},
		"dupe.zip":      {{name: "123/ER0000.sl2", data: "一"}, {name: "123/er0000.sl2", data: "二"}},
		"conflict.zip":  {{name: "123", data: "文件"}, {name: "123/ER0000.sl2", data: "存档"}},
		"nosave.zip":    {{name: "notes.txt", data: "无存档"}},
		"empty.zip":     {},
		"link.zip":      {{name: "123/ER0000.sl2", data: "目标", link: true}},
		"config.zip":    {{name: "GraphicsConfig.xml/x", data: "冲突"}, {name: "123/ER0000.sl2", data: "存档"}},
	}
	for name, entries := range badZips {
		saveTestZip(t, filepath.Join(backups, name), entries)
	}
	before, err := os.ReadDir(backups)
	if err != nil {
		t.Fatal(err)
	}
	for name := range badZips {
		if _, err := a.RestoreBackup(name); err == nil {
			t.Fatalf("%s 应被拒绝", name)
		}
	}
	if _, err := a.RestoreBackup("crc.zip"); err == nil {
		t.Fatal("CRC 损坏的备份应被拒绝")
	}
	for _, name := range []string{"", "../x.zip", "x.txt", "missing.zip", `a\b.zip`} {
		if _, err := a.RestoreBackup(name); err == nil {
			t.Fatalf("非法名称 %q 应被拒绝", name)
		}
	}
	if got := saveTestRead(t, savePath); got != "当前存档" {
		t.Fatalf("失败后存档被修改：%q", got)
	}
	if got := saveTestRead(t, configPath); got != "当前配置" {
		t.Fatalf("失败后配置被修改：%q", got)
	}
	after, err := os.ReadDir(backups)
	if err != nil || len(after) != len(before) {
		t.Fatalf("失败后不应生成安全备份：%d %d %v", len(before), len(after), err)
	}
	saveTestNoTemp(t, appdata)

	gamePID = func(string) (uint32, error) { return 123, nil }
	if _, err := a.RestoreBackup(filepath.Base(valid)); err == nil || !strings.Contains(err.Error(), "运行") {
		t.Fatalf("运行游戏时应拒绝恢复：%v", err)
	}
	gamePID = func(string) (uint32, error) { return 0, errors.New("枚举失败") }
	if _, err := a.RestoreBackup(filepath.Base(valid)); err == nil {
		t.Fatal("无法确认游戏状态时应拒绝恢复")
	}
	gamePID = func(string) (uint32, error) { return 0, nil }
	a.restoreMu.Lock()
	if _, err := a.RestoreBackup(filepath.Base(valid)); err == nil {
		t.Fatal("恢复进行中时应拒绝并发恢复")
	}
	a.restoreMu.Unlock()
	a.launchMu.Lock()
	if _, err := a.RestoreBackup(filepath.Base(valid)); err == nil {
		t.Fatal("启动过程中应拒绝恢复")
	}
	a.launchMu.Unlock()
	if got := saveTestRead(t, savePath); got != "当前存档" {
		t.Fatalf("拒绝后存档被修改：%q", got)
	}
}

func TestRestoreBackupRollback(t *testing.T) {
	oldGame := gamePID
	gamePID = func(string) (uint32, error) { return 0, nil }
	t.Cleanup(func() { gamePID = oldGame })
	oldRename := renamePath
	t.Cleanup(func() { renamePath = oldRename })

	a, appdata, src := saveTestApp(t)
	savePath := filepath.Join(src, "123", "ER0000.sl2")
	saveTestWrite(t, savePath, "旧存档")
	original, err := a.BackupSaves("原始")
	if err != nil {
		t.Fatal(err)
	}
	saveTestWrite(t, savePath, "当前存档")
	calls := 0
	renamePath = func(from, to string) error {
		calls++
		if calls == 2 {
			return errors.New("模拟替换失败")
		}
		return os.Rename(from, to)
	}
	if _, err := a.RestoreBackup(filepath.Base(original)); err == nil || !strings.Contains(err.Error(), "已回滚") {
		t.Fatalf("替换失败应回滚：%v", err)
	}
	if got := saveTestRead(t, savePath); got != "当前存档" {
		t.Fatalf("回滚后应保留当前存档：%q", got)
	}
	lib, err := a.ListBackups()
	if err != nil || len(lib.Entries) != 2 {
		t.Fatalf("恢复前备份应保留：%+v %v", lib, err)
	}
	saveTestNoTemp(t, appdata)

	calls = 0
	renamePath = func(from, to string) error {
		calls++
		if calls >= 2 {
			return errors.New("模拟替换与回滚失败")
		}
		return os.Rename(from, to)
	}
	_, err = a.RestoreBackup(filepath.Base(original))
	if err == nil || !strings.Contains(err.Error(), "回滚失败") || !strings.Contains(err.Error(), "恢复前备份") {
		t.Fatalf("回滚失败应明确保留位置：%v", err)
	}
	if _, err := os.Stat(savePath); !os.IsNotExist(err) {
		t.Fatalf("回滚失败时原目录应保留在临时位置：%v", err)
	}
	entries, err := os.ReadDir(appdata)
	if err != nil {
		t.Fatal(err)
	}
	kept := false
	for _, de := range entries {
		if strings.HasPrefix(de.Name(), ".RingMods-restore-") {
			kept = true
			if got := saveTestRead(t, filepath.Join(appdata, de.Name(), "old", "123", "ER0000.sl2")); got != "当前存档" {
				t.Fatalf("保留的原存档错误：%q", got)
			}
		}
	}
	if !kept {
		t.Fatal("回滚失败时应保留临时目录供恢复")
	}
}
