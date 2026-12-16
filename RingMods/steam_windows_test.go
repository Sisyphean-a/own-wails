package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestSteamStartup(t *testing.T) {
	for _, tc := range []struct {
		name   string
		states []steamState
		starts int
	}{
		{"复用已登录客户端", []steamState{steamReady}, 0},
		{"等现有客户端登录", []steamState{steamStarting, steamReady}, 0},
		{"更新重启不重复拉起", []steamState{steamStopped, steamStarting, steamStopped, steamReady}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
				defer cancel()
				starts, checks := 0, 0
				err := ensureSteam(ctx, func() (steamState, error) {
					checks++
					return tc.states[checks-1], nil
				}, func() error { starts++; return nil }, func(string) {})
				if err != nil || starts != tc.starts || checks != len(tc.states) {
					t.Fatalf("启动次数 %d，检查次数 %d，错误 %v", starts, checks, err)
				}
			})
		})
	}
}

func TestSteamFailureStopsLaunch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		missing := errors.New("未安装")
		start := func() error { return missing }
		progress := func(string) {}
		if err := ensureSteam(ctx, func() (steamState, error) { return steamStopped, nil }, start, progress); !errors.Is(err, missing) {
			t.Fatalf("启动失败未传递：%v", err)
		}
		if err := ensureSteam(ctx, func() (steamState, error) { return steamStarting, nil }, start, progress); err == nil || ctx.Err() != context.DeadlineExceeded {
			t.Fatalf("未登录时应等待至超时：%v", err)
		}
	})
}
