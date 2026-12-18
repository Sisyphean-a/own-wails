package main

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"ringmods/internal/winproc"
)

const gameConfigName = "GraphicsConfig.xml"

var (
	renamePath = os.Rename
	gamePID    = winproc.PID
)

func (a *App) RestoreBackup(name string) (string, error) {
	if !a.restoreMu.TryLock() {
		return "", errors.New("存档正在恢复，请稍候。")
	}
	defer a.restoreMu.Unlock()
	if !a.launchMu.TryLock() {
		return "", errors.New("游戏正在启动或运行中，请退出后再恢复存档。")
	}
	defer a.launchMu.Unlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.restoreBackup(name)
}

func ensureGameExited() error {
	pid, err := gamePID("eldenring.exe")
	if err != nil {
		return fmt.Errorf("无法确认游戏是否退出，请检查任务管理器后再试。\n%w", err)
	}
	if pid != 0 {
		return errors.New("检测到艾尔登法环正在运行，请退出游戏后再恢复存档。")
	}
	return nil
}

func (a *App) restoreBackup(name string) (result string, retErr error) {
	if err := ensureGameExited(); err != nil {
		return "", err
	}
	appdata, source, err := a.saveLocation()
	if err != nil {
		return "", err
	}
	backups, err := a.backupDir()
	if err != nil {
		return "", err
	}
	if name == "" || name != filepath.Base(name) || name == "." || name == ".." ||
		filepath.VolumeName(name) != "" || strings.ContainsAny(name, `/\:`) ||
		strings.ContainsRune(name, 0) || !strings.EqualFold(filepath.Ext(name), ".zip") {
		return "", errors.New("备份文件名无效。")
	}
	zipPath := filepath.Join(backups, name)
	if filepath.Dir(zipPath) != backups {
		return "", errors.New("备份路径无效。")
	}
	bi, err := os.Lstat(backups)
	if err != nil {
		return "", err
	}
	if !bi.IsDir() || bi.Mode()&fs.ModeSymlink != 0 {
		return "", errors.New("备份目录不是普通目录。")
	}
	zi, err := os.Lstat(zipPath)
	if err != nil {
		return "", err
	}
	if !zi.Mode().IsRegular() || zi.Mode()&fs.ModeSymlink != 0 {
		return "", errors.New("备份文件不是普通文件。")
	}
	si, err := os.Lstat(source)
	if err != nil {
		return "", err
	}
	if !si.IsDir() || si.Mode()&fs.ModeSymlink != 0 {
		return "", errors.New("当前存档目录不是普通目录。")
	}

	txDir, err := os.MkdirTemp(appdata, ".RingMods-restore-*")
	if err != nil {
		return "", err
	}
	cleanup := true
	defer func() {
		if cleanup {
			if err := os.RemoveAll(txDir); err != nil {
				cleanupErr := fmt.Errorf("清理恢复临时目录失败（%s）：%w", txDir, err)
				if retErr == nil && result != "" {
					retErr = fmt.Errorf("存档已恢复，但%s", cleanupErr)
				} else {
					retErr = errors.Join(retErr, cleanupErr)
				}
			}
		}
	}()
	stage := filepath.Join(txDir, "new")
	if err := os.Mkdir(stage, 0700); err != nil {
		return "", err
	}
	if err := extractBackup(zipPath, stage); err != nil {
		return "", fmt.Errorf("备份不可恢复：%w", err)
	}
	// 当前根目录配置优先保留；其余内容按备份做完整目录替换。
	if err := preserveCurrentConfig(source, stage); err != nil {
		return "", err
	}
	if err := ensureGameExited(); err != nil {
		return "", err
	}
	safety, err := backupSaves(source, backups, "恢复前自动备份", false)
	if err != nil {
		return "", fmt.Errorf("恢复前备份当前存档失败：%w", err)
	}
	if err := ensureGameExited(); err != nil {
		return "", err
	}

	old := filepath.Join(txDir, "old")
	if err := renamePath(source, old); err != nil {
		return "", fmt.Errorf("无法替换当前存档目录，未作更改：%w", err)
	}
	if err := renamePath(stage, source); err != nil {
		if rbErr := renamePath(old, source); rbErr != nil {
			cleanup = false
			return "", fmt.Errorf("恢复失败且回滚失败：%w；原存档保留在 %s，恢复前备份在 %s；回滚错误：%v", err, old, safety, rbErr)
		}
		return "", fmt.Errorf("恢复失败，已回滚原存档：%w（恢复前备份：%s）", err, safety)
	}
	return safety, nil
}

func preserveCurrentConfig(source, stage string) error {
	root, err := os.OpenRoot(source)
	if err != nil {
		return err
	}
	info, err := root.Lstat(gameConfigName)
	if errors.Is(err, os.ErrNotExist) {
		root.Close()
		return nil
	}
	if err != nil {
		root.Close()
		return err
	}
	if !info.Mode().IsRegular() || info.Mode()&fs.ModeSymlink != 0 {
		root.Close()
		return errors.New("当前配置文件不是普通文件。")
	}
	data, err := root.ReadFile(gameConfigName)
	root.Close()
	if err != nil {
		return err
	}
	target, err := os.OpenRoot(stage)
	if err != nil {
		return err
	}
	defer target.Close()
	return target.WriteFile(gameConfigName, data, 0600)
}

func validateZipPath(name string, dir bool) (string, error) {
	raw := name
	if dir {
		if !strings.HasSuffix(raw, "/") {
			return "", fmt.Errorf("ZIP 目录条目格式错误：%q", name)
		}
		raw = strings.TrimSuffix(raw, "/")
	} else if strings.HasSuffix(raw, "/") {
		return "", fmt.Errorf("ZIP 文件条目格式错误：%q", name)
	}
	if raw == "" || raw == "." || !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
		return "", fmt.Errorf("ZIP 条目名称无效：%q", name)
	}
	if strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, `\`) || strings.Contains(raw, ":") {
		return "", fmt.Errorf("ZIP 条目路径越界：%q", name)
	}
	if path.Clean(raw) != raw || !fs.ValidPath(raw) {
		return "", fmt.Errorf("ZIP 条目路径无效：%q", name)
	}
	for _, part := range strings.Split(raw, "/") {
		if part == "" || part == "." || part == ".." ||
			strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") ||
			strings.ContainsAny(part, `<>"|?*`) || isReservedName(part) {
			return "", fmt.Errorf("ZIP 条目名称无效：%q", name)
		}
		for _, r := range part {
			if r < 0x20 {
				return "", fmt.Errorf("ZIP 条目名称无效：%q", name)
			}
		}
	}
	return raw, nil
}

func isReservedName(part string) bool {
	base := part
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	base = strings.ToUpper(strings.TrimRight(base, " ."))
	switch base {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	if len(base) == 4 {
		prefix := base[:3]
		if prefix == "COM" || prefix == "LPT" {
			return base[3] >= '1' && base[3] <= '9'
		}
	}
	return false
}

type zipItem struct {
	file *zip.File
	name string
	dir  bool
}

func extractBackup(zipPath, stage string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("不是有效的 ZIP 备份：%w", err)
	}
	defer zr.Close()
	nodes := make(map[string]string)
	files := make(map[string]bool)
	var items []zipItem
	addNode := func(name string, isFile bool) error {
		key := strings.ToLower(name)
		if old, ok := nodes[key]; ok {
			if old != name {
				return fmt.Errorf("ZIP 含大小写冲突路径：%q 与 %q", old, name)
			}
			if files[key] != isFile {
				return fmt.Errorf("ZIP 含文件与目录冲突路径：%q", name)
			}
			if isFile {
				return fmt.Errorf("ZIP 含重复条目：%q", name)
			}
			return nil
		}
		nodes[key] = name
		files[key] = isFile
		return nil
	}
	for _, f := range zr.File {
		dir := f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/")
		name, err := validateZipPath(f.Name, dir)
		if err != nil {
			return err
		}
		if f.Flags&1 != 0 {
			return fmt.Errorf("ZIP 条目已加密：%q", f.Name)
		}
		mode := f.FileInfo().Mode()
		if mode&fs.ModeSymlink != 0 {
			return fmt.Errorf("ZIP 含链接条目：%q", f.Name)
		}
		if dir {
			if mode&fs.ModeType != fs.ModeDir || f.UncompressedSize64 != 0 {
				return fmt.Errorf("ZIP 目录条目无效：%q", f.Name)
			}
		} else if !mode.IsRegular() {
			return fmt.Errorf("ZIP 含非普通文件条目：%q", f.Name)
		}
		parts := strings.Split(name, "/")
		for i := 1; i < len(parts); i++ {
			prefix := strings.Join(parts[:i], "/")
			if err := addNode(prefix, false); err != nil {
				return err
			}
		}
		if err := addNode(name, !dir); err != nil {
			return err
		}
		items = append(items, zipItem{file: f, name: name, dir: dir})
	}
	if len(items) == 0 {
		return errors.New("ZIP 备份为空。")
	}

	root, err := os.OpenRoot(stage)
	if err != nil {
		return err
	}
	defer root.Close()
	hasSave := false
	for _, item := range items {
		if item.dir {
			rc, err := item.file.Open()
			if err != nil {
				return fmt.Errorf("ZIP 目录条目损坏（%s）：%w", item.name, err)
			}
			n, copyErr := io.Copy(io.Discard, rc)
			rcErr := rc.Close()
			if copyErr != nil {
				return fmt.Errorf("ZIP 内容完整性校验失败（%s）：%w", item.name, copyErr)
			}
			if rcErr != nil {
				return fmt.Errorf("ZIP 内容完整性校验失败（%s）：%w", item.name, rcErr)
			}
			if n != 0 || uint64(n) != item.file.UncompressedSize64 {
				return fmt.Errorf("ZIP 目录条目含数据：%s", item.name)
			}
			if err := root.MkdirAll(item.name, 0700); err != nil {
				return err
			}
			continue
		}
		if parent := path.Dir(item.name); parent != "." {
			if err := root.MkdirAll(parent, 0700); err != nil {
				return err
			}
		}
		rc, err := item.file.Open()
		if err != nil {
			return fmt.Errorf("ZIP 条目损坏（%s）：%w", item.name, err)
		}
		w, err := root.OpenFile(item.name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			rc.Close()
			return err
		}
		n, copyErr := io.Copy(w, rc)
		closeErr := w.Close()
		rcErr := rc.Close()
		if copyErr != nil {
			return fmt.Errorf("ZIP 内容完整性校验失败（%s）：%w", item.name, copyErr)
		}
		if rcErr != nil {
			return fmt.Errorf("ZIP 内容完整性校验失败（%s）：%w", item.name, rcErr)
		}
		if closeErr != nil {
			return closeErr
		}
		if uint64(n) != item.file.UncompressedSize64 {
			return fmt.Errorf("ZIP 条目大小不一致：%s", item.name)
		}
		ext := strings.ToLower(path.Ext(item.name))
		if n > 0 && (ext == ".sl2" || ext == ".co2") {
			hasSave = true
		}
	}
	if !hasSave {
		return errors.New("备份中没有非空的 .sl2 或 .co2 存档。")
	}
	return nil
}
