package main

import (
	"os/exec"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestCatalogRequests(t *testing.T) {
	c, err := loadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		r    ItemRequest
		want uint64
	}{
		{ItemRequest{"weapon", 8030000, 1, 10}, 10<<48 | 1<<32 | 8030000},
		{ItemRequest{"armor", 40000, 1, 0}, 1<<32 | 0x10000000 | 40000},
		{ItemRequest{"talisman", 1000, 1, 0}, 1<<32 | 0x20000000 | 1000},
		{ItemRequest{"goods", 190, 100, 0}, 100<<32 | 0x400000be},
		{ItemRequest{"ash", 10000, 1, 0}, 1<<32 | 0x80000000 | 10000},
	} {
		if got, err := c.encode(tc.r); err != nil || got != tc.want {
			t.Fatalf("%v => %#x %v", tc.r, got, err)
		}
	}
	for _, r := range []ItemRequest{{"weapon", 8030000, 1, 26}, {"weapon", 8030000, 2, 0}, {"goods", 190, 1, 1}, {"goods", 190, 0, 0}, {"goods", 190, 1000, 0}, {"goods", 0x400000be, 1, 0}, {"armor", 190, 1, 0}, {"", 8030000, 1, 0}} {
		if _, err := c.encode(r); err == nil {
			t.Errorf("非法请求 %v", r)
		}
	}
}

func TestItemSession(t *testing.T) {
	a := new(App)
	items := []ItemRequest{{"goods", 190, 100, 0}, {"weapon", 8030000, 1, 10}, {"armor", 40000, 1, 0}}
	if _, err := a.GiveItems(items); err == nil {
		t.Fatal("未启动游戏时接受了领取")
	}
	cmd := exec.Command("me3.exe")
	a.items.prepare(cmd, []Mod{{Kind: "natives", Path: `D:\mods\ringmods_items.dll`, Enabled: true}})
	if a.items.key == "" || cmd.Env[len(cmd.Env)-1] != "RINGMODS_ITEMS_V2="+a.items.key {
		t.Fatal("未绑定本次离线启动")
	}
	name, _ := windows.UTF16PtrFromString(itemMappingPrefix + a.items.key)
	h, err := windows.CreateFileMapping(windows.InvalidHandle, nil, windows.PAGE_READWRITE, 0, 16, name)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	slot, err := mapItemSlot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.UnmapViewOfFile(uintptr(unsafe.Pointer(slot)))
	slot.state.Store(itemReady)
	if err = requestItem(slot, 123, 0); err == nil || slot.state.Load() != itemReady {
		t.Fatal("过期请求未撤回")
	}
	if _, err = a.GiveItems(append(items, ItemRequest{})); err == nil || slot.payload.Load() != 123 {
		t.Fatal("非法批次不应执行首项")
	}
	type reply struct {
		result ItemResult
		err    error
	}
	done := make(chan reply, 1)
	go func() { r, e := a.GiveItems(items); done <- reply{r, e} }()
	for i, payload := range []uint64{100<<32 | 0x400000be, 10<<48 | 1<<32 | 8030000} {
		for slot.state.Load()>>63 == 0 {
			select {
			case result := <-done:
				t.Fatalf("未收到请求：%+v", result)
			case <-time.After(time.Millisecond):
			}
		}
		if _, err = a.GiveItems(items); err == nil {
			t.Error("重复请求未拒绝")
		}
		if !slot.state.CompareAndSwap(slot.state.Load(), 1) || slot.payload.Load() != payload {
			t.Error("载荷错误")
		}
		if i == 0 {
			slot.state.Store(2)
		} else {
			slot.state.Store(14)
		}
	}
	out := <-done
	if out.err != nil || out.result.Completed != 1 || !strings.Contains(out.result.Problem, "猎犬长牙") || slot.state.Load() != itemReady {
		t.Fatalf("部分成功后未正确停止：%+v", out)
	}
}
