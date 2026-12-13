package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
)

type ConfigDocument struct {
	Text, Revision, Path, Format string
	HasBackup                    bool
}

// 只枚举已注册模组的相邻配置及常见配置子目录，不递归读取语言包和游戏数据。
func (a *App) configFiles(mod string) (string, []string, error) {
	_, l, e := a.load()
	if e != nil {
		return "", nil, e
	}
	var base string
	var dirs = []string{"config", "configs", "settings"}
	for _, m := range l.Mods {
		if m.Path != mod {
			continue
		}
		if m.Problem != "" {
			return "", nil, errors.New(m.Problem)
		}
		base = m.Path
		if m.Kind == "natives" {
			base = filepath.Dir(m.Path)
			dirs = append(dirs, strings.ToLower(strings.TrimSuffix(m.Name, filepath.Ext(m.Name))))
		}
		break
	}
	if base == "" {
		return "", nil, errors.New("未找到该模组，请刷新列表")
	}
	root, e := os.OpenRoot(base)
	if e != nil {
		return "", nil, e
	}
	defer root.Close()
	files := []string{}
	queue := []string{"."}
	for len(queue) > 0 {
		dir := queue[0]
		queue = queue[1:]
		entries, e := fs.ReadDir(root.FS(), filepath.ToSlash(dir))
		if e != nil {
			return "", nil, e
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() {
				if dir == "." && slices.Contains(dirs, strings.ToLower(name)) {
					queue = append(queue, name)
				}
				continue
			}
			if !entry.Type().IsRegular() {
				continue
			}
			switch strings.ToLower(filepath.Ext(name)) {
			case ".ini", ".cfg", ".toml", ".json":
				files = append(files, filepath.Join(dir, name))
			}
		}
	}
	return base, files, nil
}
func (a *App) ConfigFiles(mod string) ([]string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, files, e := a.configFiles(mod)
	return files, e
}

// Wails 需要同时持有文件、JSON 字符串和编辑缓冲区，限制误选超大数据文件。
const configLimit = 2 << 20
const utf8BOM = "\xef\xbb\xbf"

func readText(root *os.Root, name string) ([]byte, error) {
	info, e := root.Lstat(name)
	if e != nil {
		return nil, e
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("不允许编辑链接或特殊文件")
	}
	f, e := root.Open(name)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, configLimit+1))
	if e != nil {
		return nil, e
	}
	if len(b) > configLimit {
		return nil, errors.New("配置超过 2 MiB，请用外部编辑器打开")
	}
	if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return nil, errors.New("不是 UTF-8 文本，为避免乱码已停止读取")
	}
	return b, nil
}
func revision(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func document(path string, b []byte, backup bool) ConfigDocument {
	text := string(b)
	format := "UTF-8"
	if strings.HasPrefix(text, utf8BOM) {
		text = strings.TrimPrefix(text, utf8BOM)
		format += " BOM"
	}
	if strings.Contains(text, "\r\n") {
		format += " · CRLF"
		text = strings.ReplaceAll(text, "\r\n", "\n")
	} else {
		format += " · LF"
	}
	return ConfigDocument{Text: text, Revision: revision(b), Path: path, Format: format, HasBackup: backup}
}
func (a *App) configTarget(mod, file string) (*os.Root, string, string, error) {
	dir, files, e := a.configFiles(mod)
	if e != nil {
		return nil, "", "", e
	}
	if !slices.Contains(files, file) {
		return nil, "", "", errors.New("该配置已不存在或不属于当前模组，请重新打开")
	}
	root, e := os.OpenRoot(dir)
	path := filepath.Join(dir, file)
	return root, path, revision([]byte(strings.ToLower(path))) + ".bak", e
}
func (a *App) ReadConfig(mod, file string, backup bool) (ConfigDocument, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	root, path, key, e := a.configTarget(mod, file)
	if e != nil {
		return ConfigDocument{}, e
	}
	defer root.Close()
	dir := filepath.Join(a.home, "config-backups")
	_, e = os.Lstat(filepath.Join(dir, key))
	hasBackup := e == nil
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return ConfigDocument{}, e
	}
	if backup {
		store, e := os.OpenRoot(dir)
		if e != nil {
			return ConfigDocument{}, e
		}
		defer store.Close()
		b, e := readText(store, key)
		if e != nil {
			return ConfigDocument{}, e
		}
		return document(path, b, true), nil
	}
	b, e := readText(root, file)
	if e != nil {
		return ConfigDocument{}, e
	}
	return document(path, b, hasBackup), nil
}

func replaceText(root *os.Root, file string, b []byte, expected string) error {
	temp := filepath.Join(filepath.Dir(file), ".ringmods-"+rand.Text()+".tmp")
	f, e := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	defer root.Remove(temp)
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	if e = errors.Join(e, f.Close()); e != nil {
		return e
	}
	if expected != "" {
		current, e := readText(root, file)
		if e != nil {
			return e
		}
		if revision(current) != expected {
			return errConfigChanged
		}
	}
	return root.Rename(temp, file)
}

var errConfigChanged = errors.New("配置已被其他程序修改，请先复制你的改动，再重新读取")

func (a *App) SaveConfig(mod, file, expected, text string) (ConfigDocument, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	root, path, key, e := a.configTarget(mod, file)
	if e != nil {
		return ConfigDocument{}, e
	}
	defer root.Close()
	old, e := readText(root, file)
	if e != nil {
		return ConfigDocument{}, e
	}
	if revision(old) != expected {
		return ConfigDocument{}, errConfigChanged
	}
	if !utf8.ValidString(text) || strings.ContainsAny(text, "\x00\r") || strings.TrimSpace(text) == "" {
		return ConfigDocument{}, errors.New("请填写非空的 UTF-8 配置文本")
	}
	switch strings.ToLower(filepath.Ext(file)) {
	case ".toml":
		var data map[string]any
		if e = toml.Unmarshal([]byte(text), &data); e != nil {
			return ConfigDocument{}, fmt.Errorf("TOML 格式错误：%w", e)
		}
	case ".json":
		var data json.RawMessage
		if e = json.Unmarshal([]byte(text), &data); e != nil {
			return ConfigDocument{}, fmt.Errorf("JSON 格式错误：%w", e)
		}
	}
	if bytes.HasPrefix(old, []byte(utf8BOM)) {
		text = utf8BOM + text
	}
	crlf := bytes.Count(old, []byte("\r\n"))
	if crlf != bytes.Count(old, []byte("\r")) || crlf > 0 && crlf != bytes.Count(old, []byte("\n")) {
		return ConfigDocument{}, errors.New("原文件含混合或非标准换行，请用外部编辑器统一换行后重新读取")
	}
	if crlf > 0 {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	b := []byte(text)
	if len(b) > configLimit {
		return ConfigDocument{}, errors.New("配置不能超过 2 MiB")
	}
	if bytes.Equal(old, b) {
		return ConfigDocument{}, errors.New("配置内容没有变化")
	}
	dir := filepath.Join(a.home, "config-backups")
	if e = os.MkdirAll(dir, 0700); e != nil {
		return ConfigDocument{}, e
	}
	store, e := os.OpenRoot(dir)
	if e != nil {
		return ConfigDocument{}, e
	}
	defer store.Close()
	previous, readErr := readText(store, key)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return ConfigDocument{}, fmt.Errorf("无法读取上次备份，未保存：%w", readErr)
	}
	if e = replaceText(store, key, old, ""); e != nil {
		return ConfigDocument{}, fmt.Errorf("备份失败，未保存：%w", e)
	}
	if e = replaceText(root, file, b, expected); e != nil {
		// 目标文件被占用或发生冲突时，不让失败的保存挤掉可用的上一版。
		var rollback error
		if readErr == nil {
			rollback = replaceText(store, key, previous, "")
		} else {
			rollback = store.Remove(key)
		}
		if rollback != nil {
			return ConfigDocument{}, errors.Join(e, fmt.Errorf("还原备份失败：%w", rollback))
		}
		return ConfigDocument{}, e
	}
	return document(path, b, true), nil
}
