package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/windows"
)

const autoBackupSettings = "saves-settings.json"

type BackupLibrary struct {
	Auto      bool
	Directory string
	Entries   []BackupEntry
}

type BackupEntry struct {
	Name    string
	Note    string
	Created string
	Size    int64
}

func (a *App) saveLocation() (appdata, source string, err error) {
	appdata = os.Getenv("APPDATA")
	if !filepath.IsAbs(appdata) || !filepath.IsAbs(a.home) {
		return "", "", errors.New("无法定位存档或管理器目录。")
	}
	return filepath.Clean(appdata), filepath.Join(filepath.Clean(appdata), "EldenRing"), nil
}

func (a *App) backupDir() (string, error) {
	if !filepath.IsAbs(a.home) {
		return "", errors.New("无法定位管理器目录。")
	}
	return filepath.Join(filepath.Clean(a.home), "backups"), nil
}

func (a *App) BackupSaves(note string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, source, err := a.saveLocation()
	if err != nil {
		return "", err
	}
	dest, err := a.backupDir()
	if err != nil {
		return "", err
	}
	return backupSaves(source, dest, note, true)
}

func (a *App) ListBackups() (BackupLibrary, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	dir, err := a.backupDir()
	if err != nil {
		return BackupLibrary{}, err
	}
	auto, err := readAutoBackup(filepath.Dir(dir))
	if err != nil {
		return BackupLibrary{}, err
	}
	lib := BackupLibrary{Auto: auto, Directory: dir, Entries: []BackupEntry{}}
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return lib, nil
	}
	if err != nil {
		return BackupLibrary{}, err
	}
	if !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
		return BackupLibrary{}, errors.New("备份目录不是普通目录。")
	}
	items, err := os.ReadDir(dir)
	if err != nil {
		return BackupLibrary{}, err
	}
	type item struct {
		entry BackupEntry
		mod   time.Time
	}
	found := make([]item, 0, len(items))
	for _, de := range items {
		if de.IsDir() || !strings.EqualFold(filepath.Ext(de.Name()), ".zip") {
			continue
		}
		fi, err := de.Info()
		if err != nil {
			return BackupLibrary{}, err
		}
		if !fi.Mode().IsRegular() || fi.Mode()&fs.ModeSymlink != 0 {
			continue
		}
		note := ""
		if zr, err := zip.OpenReader(filepath.Join(dir, de.Name())); err == nil {
			if utf8.ValidString(zr.Comment) {
				note = zr.Comment
			}
			zr.Close()
		}
		found = append(found, item{
			entry: BackupEntry{
				Name:    de.Name(),
				Note:    note,
				Created: fi.ModTime().Local().Format(time.DateTime),
				Size:    fi.Size(),
			},
			mod: fi.ModTime(),
		})
	}
	sort.Slice(found, func(i, j int) bool {
		if !found[i].mod.Equal(found[j].mod) {
			return found[i].mod.After(found[j].mod)
		}
		return found[i].entry.Name > found[j].entry.Name
	})
	for _, v := range found {
		lib.Entries = append(lib.Entries, v.entry)
	}
	return lib, nil
}

func (a *App) SetAutoBackup(enabled bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !filepath.IsAbs(a.home) {
		return errors.New("无法定位管理器目录。")
	}
	b, err := json.Marshal(struct {
		AutoBackup bool `json:"autoBackup"`
	}{enabled})
	if err != nil {
		return err
	}
	return a.writeConfig(autoBackupSettings, append(b, '\n'), false)
}

// autoBackupBeforeLaunch 在 a.mu 已锁定时调用，供 Launch 在读取配置后、启动 ME3 前执行。
func (a *App) autoBackupBeforeLaunch() error {
	dir, err := a.backupDir()
	if err != nil {
		return fmt.Errorf("无法读取自动备份设置，已取消启动：%w", err)
	}
	enabled, err := readAutoBackup(filepath.Dir(dir))
	if err != nil {
		return fmt.Errorf("无法读取自动备份设置，已取消启动：%w", err)
	}
	if !enabled {
		return nil
	}
	_, source, err := a.saveLocation()
	if err != nil {
		return fmt.Errorf("启动前自动备份失败，已取消启动：%w", err)
	}
	if _, err = backupSaves(source, dir, "启动前自动备份", true); err != nil {
		return fmt.Errorf("启动前自动备份失败，已取消启动：%w", err)
	}
	return nil
}

func readAutoBackup(home string) (bool, error) {
	b, err := os.ReadFile(filepath.Join(home, autoBackupSettings))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var v struct {
		AutoBackup bool `json:"autoBackup"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return false, fmt.Errorf("自动备份设置文件损坏：%w", err)
	}
	return v.AutoBackup, nil
}

// 游戏可能正在自动保存。压缩后重读整个目录核对内容，只发布完整的一致副本。
func backupSaves(source, dest, note string, requireSave bool) (string, error) {
	if !utf8.ValidString(note) {
		return "", errors.New("备份备注不是有效的 UTF-8。")
	}
	info, err := os.Lstat(source)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
		return "", errors.New("存档目录不是普通目录。")
	}
	root, err := os.OpenRoot(source)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if di, err := os.Lstat(dest); err == nil {
		if !di.IsDir() || di.Mode()&fs.ModeSymlink != 0 {
			return "", errors.New("备份目录不是普通目录。")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err = os.MkdirAll(dest, 0700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dest, time.Now().Format("EldenRing-20060102-150405-")+"*.partial")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	z := zip.NewWriter(tmp)
	if err = z.SetComment(note); err != nil {
		return "", err
	}
	before, err := saveSnapshot(root.FS(), z, requireSave)
	if err != nil {
		return "", err
	}
	if err = z.Close(); err != nil {
		return "", err
	}
	if err = tmp.Close(); err != nil {
		return "", err
	}
	after, err := saveSnapshot(root.FS(), nil, requireSave)
	if err != nil {
		return "", err
	}
	if !maps.Equal(before, after) {
		return "", errors.New("备份期间存档发生变化，请退出游戏后重试。")
	}
	path := strings.TrimSuffix(tmp.Name(), ".partial") + ".zip"
	// MoveFile 不会替换已有备份。
	if err = windows.MoveFile(windows.StringToUTF16Ptr(tmp.Name()), windows.StringToUTF16Ptr(path)); err != nil {
		return "", err
	}
	return path, nil
}

func saveSnapshot(source fs.FS, z *zip.Writer, requireSave bool) (map[string][sha256.Size]byte, error) {
	files := make(map[string][sha256.Size]byte)
	hasSave := false
	err := fs.WalkDir(source, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("存档目录含链接或特殊文件：%s", name)
		}
		f, err := source.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		hash := sha256.New()
		var out io.Writer = hash
		if z != nil {
			entry, err := z.Create(name)
			if err != nil {
				return err
			}
			out = io.MultiWriter(hash, entry)
		}
		n, err := io.Copy(out, f)
		if err != nil {
			return err
		}
		ext := strings.ToLower(filepath.Ext(name))
		if n > 0 && (ext == ".sl2" || ext == ".co2") {
			hasSave = true
		}
		files[name] = [sha256.Size]byte(hash.Sum(nil))
		return nil
	})
	if err != nil {
		return nil, err
	}
	if requireSave && !hasSave {
		return nil, errors.New("没有找到非空的 .sl2 或 .co2 存档。")
	}
	return files, nil
}
