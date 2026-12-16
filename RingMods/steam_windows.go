package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows/registry"
	"ringmods/internal/winproc"
)

type steamState int

const (
	steamStopped steamState = iota
	steamStarting
	steamReady
)

func steamStatus() (steamState, error) {
	pid, err := winproc.PID("steam.exe")
	if err != nil || pid == 0 {
		return steamStopped, err
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Valve\Steam\ActiveProcess`, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return steamStarting, nil
	}
	if err != nil {
		return steamStarting, err
	}
	defer key.Close()
	// 客户端初始化期间，尚未写入的值与 0 都表示未就绪。
	read := func(name string) (uint64, error) {
		value, _, err := key.GetIntegerValue(name)
		if errors.Is(err, registry.ErrNotExist) {
			return 0, nil
		}
		return value, err
	}
	active, err := read("pid")
	if err != nil || active != uint64(pid) {
		return steamStarting, err
	}
	user, err := read("ActiveUser")
	if err != nil || user == 0 {
		return steamStarting, err
	}
	// ActiveUser 在游戏库加载完成前就可能非零。只把客户端明确报告的加载状态作为阻塞信号。
	path, err := steamPath()
	if err != nil {
		return steamStarting, err
	}
	log, err := os.ReadFile(filepath.Join(filepath.Dir(path), "logs", "steamui_login.txt"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return steamStarting, err
	}
	if steamLibraryLoading(log) {
		return steamStarting, nil
	}
	return steamReady, nil
}

func steamLibraryLoading(log []byte) bool {
	const marker = "] SetLoginState: "
	i := bytes.LastIndex(log, []byte(marker))
	return i >= 0 && bytes.HasPrefix(log[i+len(marker):], []byte("WaitingForLibraryReady"))
}

func steamPath() (string, error) {
	for _, loc := range []struct {
		root  registry.Key
		value string
		view  uint32
	}{
		{registry.CURRENT_USER, "SteamExe", 0},
		{registry.LOCAL_MACHINE, "InstallPath", registry.WOW64_32KEY},
	} {
		key, err := registry.OpenKey(loc.root, `Software\Valve\Steam`, registry.QUERY_VALUE|loc.view)
		if errors.Is(err, registry.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		path, _, err := key.GetStringValue(loc.value)
		key.Close()
		if errors.Is(err, registry.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if loc.value == "InstallPath" {
			path = filepath.Join(path, "steam.exe")
		}
		if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Base(path), "steam.exe") {
			continue
		}
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return filepath.Clean(path), nil
		}
	}
	return "", os.ErrNotExist
}

func startSteam() error {
	path, err := steamPath()
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("未找到 Steam，请先安装 Steam 并登录，或手动打开已安装的客户端后重试。")
	}
	if err != nil {
		return fmt.Errorf("无法读取 Steam 安装位置，请手动打开 Steam 后重试。\n%w", err)
	}
	cmd := exec.Command(path)
	cmd.Dir = filepath.Dir(path)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("无法启动 Steam，请手动打开 Steam 后重试。\n%w", err)
	}
	return cmd.Process.Release()
}

func ensureSteam(ctx context.Context, inspect func() (steamState, error), start func() error, progress func(string)) error {
	for first := true; ; first = false {
		state, err := inspect()
		if err != nil {
			return fmt.Errorf("无法确认 Steam 登录状态，请检查客户端后重试。\n%w", err)
		}
		if state == steamReady {
			return nil
		}
		// 更新期间客户端可能自行重启；一次点击只拉起一次。
		if first {
			if state == steamStopped {
				progress("正在启动 Steam…")
				if err := start(); err != nil {
					return err
				}
			}
			progress("等待 Steam 就绪…")
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.Canceled) {
				return ctx.Err()
			}
			return errors.New("等待 Steam 超时，请打开 Steam 确认已完成更新和登录，再启动游戏。")
		case <-time.After(time.Second):
		}
	}
}
