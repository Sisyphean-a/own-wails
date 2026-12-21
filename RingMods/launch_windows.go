package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
	"ringmods/internal/winproc"
)

func (a *App) launchConfig() (Library, error) {
	p, l, err := a.load()
	if err != nil {
		return l, err
	}
	if issues := blockingIssues(p, l); len(issues) > 0 {
		return l, errors.New(strings.Join(issues, "\n"))
	}
	pid, err := winproc.PID("eldenring.exe")
	if err != nil {
		return l, fmt.Errorf("无法确认游戏状态，请检查任务管理器。\n%w", err)
	}
	if pid != 0 {
		return l, errors.New("艾尔登法环已在运行，请先退出游戏。")
	}
	return l, nil
}

func (a *App) Launch(withItems bool) error {
	if !a.launchMu.TryLock() {
		return errors.New("游戏正在启动或运行中，请勿重复启动。")
	}
	defer a.launchMu.Unlock()
	a.mu.Lock()
	_, err := a.launchConfig()
	a.mu.Unlock()
	if err != nil {
		return err
	}
	progress := func(message string) { runtime.EventsEmit(a.ctx, "launch:progress", message) }
	ctx, cancel := context.WithTimeout(a.ctx, 3*time.Minute)
	err = ensureSteam(ctx, steamStatus, startSteam, progress)
	cancel()
	if err != nil {
		return err
	}
	progress("正在启动游戏…")
	// 等待登录时允许修改配置；启动前重新核对实际使用的模组。
	a.mu.Lock()
	l, err := a.launchConfig()
	if err != nil {
		a.mu.Unlock()
		return err
	}
	if err = a.autoBackupBeforeLaunch(); err != nil {
		a.mu.Unlock()
		return err
	}
	cmd := a.command("launch", "-g", "eldenring", "-p", l.Profile, "--online=false")
	if err = a.prepareItems(cmd, l.Mods, withItems); err != nil {
		a.mu.Unlock()
		return err
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err = cmd.Start()
	a.mu.Unlock()
	if err != nil {
		return fmt.Errorf("无法打开 ME3，请检查 ME3 是否已安装。\n%w", err)
	}
	// ME3 可能一直等到游戏退出才返回，先独立启动采集，异步回收 ME3。
	diagErr := a.recordSession(l.Mods)
	done := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		done <- me3LaunchError(err, out.Bytes())
	}()
	if err := watchGame(a.ctx, done, progress); err != nil {
		return err
	}
	if diagErr != nil {
		return fmt.Errorf("游戏已启动，但卡顿记录未启动。\n%w", diagErr)
	}
	return nil
}

func me3LaunchError(err error, out []byte) error {
	if err != nil {
		return fmt.Errorf("ME3 未能正常运行，请检查 Steam 登录、游戏安装和模组配置。\n%w %s", err, bytes.TrimSpace(out))
	}
	// ME3 0.13 的外层命令可能在启动器初始化 Steam 失败后仍以 0 退出。
	if bytes.Contains(out, []byte("Steam is required to run this game")) {
		return fmt.Errorf("ME3 无法连接 Steam，请确认已登录且游戏库加载完成后重试。\n%s", bytes.TrimSpace(out))
	}
	return nil
}

func watchGame(ctx context.Context, done <-chan error, progress func(string)) error {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	timeout := time.NewTimer(3 * time.Minute)
	defer timeout.Stop()
	var game windows.Handle
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-done:
			if err != nil {
				return err
			}
			done = nil
		case <-timeout.C:
			return errors.New("未检测到游戏进程，请检查 Steam 和 ME3 提示，确认游戏未运行后再重试。")
		case <-tick.C:
		}
		if game != 0 {
			state, err := windows.WaitForSingleObject(game, 0)
			if err != nil {
				return fmt.Errorf("无法确认游戏是否退出。\n%w", err)
			}
			if state == windows.WAIT_OBJECT_0 {
				return nil
			}
			continue
		}
		pid, err := winproc.PID("eldenring.exe")
		if err != nil {
			return fmt.Errorf("无法确认游戏状态，请检查任务管理器。\n%w", err)
		}
		if pid == 0 {
			continue
		}
		game, err = windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
		if err != nil {
			return fmt.Errorf("检测到游戏，但无法跟踪运行状态，请勿重复启动。\n%w", err)
		}
		defer windows.CloseHandle(game)
		timeout.Stop()
		progress("游戏运行中")
	}
}
