package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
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

func TestBuiltinItemsLaunch(t *testing.T) {
	a := &App{home: t.TempDir()}
	a.items.key = "old"
	cmd := exec.Command("me3.exe")
	if err := a.prepareItems(cmd, nil, false); err != nil || a.items.key != "" || len(cmd.Args) != 1 {
		t.Fatalf("关闭后仍保留物品会话或加载参数：%v %v", cmd.Args, err)
	}
	dir := filepath.Join(a.home, "builtin")
	if err := os.WriteFile(dir, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.prepareItems(cmd, nil, true); err == nil || a.items.key != "" || len(cmd.Args) != 1 {
		t.Fatal("组件目录不可写时仍允许启动")
	}
}

func TestItemSession(t *testing.T) {
	a := new(App)
	items := []ItemRequest{{"goods", 190, 100, 0}, {"weapon", 8030000, 1, 10}, {"armor", 40000, 1, 0}}
	if _, err := a.GiveItems(items); err == nil {
		t.Fatal("未启动游戏时接受了领取")
	}
	cmd := exec.Command("me3.exe")
	a.home = t.TempDir()
	legacy := []Mod{{Kind: "natives", Path: `D:\mods\RingMods_Items.dll`, Enabled: true}}
	if err := a.prepareItems(cmd, legacy, true); err == nil {
		t.Fatal("允许同时加载旧插件")
	}
	external := exec.Command("me3.exe")
	if err := a.prepareItems(external, legacy, false); err != nil {
		t.Fatalf("关闭内置组件后无法单独使用外置插件：%v", err)
	}
	if len(external.Args) != 1 || a.items.key == "" || external.Env[len(external.Env)-1] != "RINGMODS_ITEMS_V2="+a.items.key {
		t.Fatal("外置插件应复用配置中的 DLL 并获得独立 V2 会话")
	}
	legacy[0].Enabled = false
	path := filepath.Join(a.home, "builtin", "ringmods_items.dll")
	if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.prepareItems(cmd, legacy, true); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(b, itemDLL) || len(cmd.Args) != 3 || cmd.Args[1] != "--native" || cmd.Args[2] != path {
		t.Fatalf("未加载配套组件：%v %v", cmd.Args, err)
	}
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
