package main

import (
	"crypto/rand"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 仅绑定本次 --online=false 启动，退出管理器后不接管旧游戏。
type itemSession struct {
	mu  sync.Mutex
	key string
}

//go:embed items/target/release/ringmods_items.dll
var itemDLL []byte

func (a *App) prepareItems(cmd *exec.Cmd, mods []Mod, enabled bool) error {
	s := &a.items
	s.mu.Lock()
	defer s.mu.Unlock()
	s.key = ""
	external := false
	for _, m := range mods {
		if m.Enabled && m.Kind == "natives" && strings.EqualFold(filepath.Base(m.Path), "ringmods_items.dll") {
			external = true
			break
		}
	}
	if enabled && external {
		return errors.New("内置物品功能和外置 ringmods_items.dll 不能同时启用。请关闭内置开关，或停用模组列表中的外置插件。")
	}
	if enabled {
		name := filepath.Join("builtin", "ringmods_items.dll")
		path := filepath.Join(a.home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return fmt.Errorf("无法创建内置组件目录：%w", err)
		}
		// 每次从程序内原子替换，不复用磁盘上可能过期的组件。
		if err := a.writeConfig(name, itemDLL, false); err != nil {
			return fmt.Errorf("无法写入内置物品组件：%w", err)
		}
		cmd.Args = append(cmd.Args, "--native", path)
	}
	if enabled || external {
		var key [16]byte
		rand.Read(key[:])
		s.key = fmt.Sprintf("%x", key)
	}
	cmd.Env = append(cmd.Environ(), "RINGMODS_ITEMS_V2="+s.key)
	return nil
}

var openMapping = windows.NewLazySystemDLL("kernel32.dll").NewProc("OpenFileMappingW")

// V2 与固定领取版隔离，防止旧插件把其他物品请求误发成卢恩弯弧。
const itemMappingPrefix = `Local\RingMods.Items.V2.`
const itemReady = 3

type itemSlot struct {
	state   atomic.Uint64
	payload atomic.Uint64
}

func (a *App) GiveItems(items []ItemRequest) (result ItemResult, err error) {
	s := &a.items
	if !s.mu.TryLock() {
		return result, errors.New("正在处理物品请求或启动游戏，请勿重复点击。")
	}
	defer s.mu.Unlock()
	if len(items) == 0 {
		return result, errors.New("请先选择物品。")
	}
	c, err := loadCatalog()
	if err != nil {
		return result, err
	}
	payloads := make([]uint64, len(items))
	for i, r := range items {
		payloads[i], err = c.encode(r)
		if err != nil {
			return result, fmt.Errorf("第 %d 项：%w", i+1, err)
		}
	}
	if s.key == "" {
		return result, errors.New("请在「工具 → 物品获取」开启内置物品功能，再从当前管理器离线启动游戏。")
	}
	name, err := windows.UTF16PtrFromString(itemMappingPrefix + s.key)
	if err != nil {
		return result, err
	}
	h, _, err := openMapping.Call(windows.FILE_MAP_WRITE, 0, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		return result, fmt.Errorf("未连接到物品组件，请确认插件支持 V2、游戏已加载且启动后未重启管理器：%w", err)
	}
	defer windows.CloseHandle(windows.Handle(h))
	slot, err := mapItemSlot(windows.Handle(h))
	if err != nil {
		return result, err
	}
	defer windows.UnmapViewOfFile(uintptr(unsafe.Pointer(slot)))
	for i, payload := range payloads {
		if problem := requestItem(slot, payload, 2*time.Second); problem != nil {
			result.Problem = fmt.Sprintf("第 %d 项「%s」：%v", i+1, c.byID[uint32(payload)], problem)
			break
		}
		result.Completed++
	}
	return result, nil
}

func mapItemSlot(h windows.Handle) (*itemSlot, error) {
	view, err := windows.MapViewOfFile(h, windows.FILE_MAP_WRITE, 0, 0, unsafe.Sizeof(itemSlot{}))
	if err != nil {
		return nil, err
	}
	// Win32 返回的是页对齐的外部地址，非 Go 堆指针，直到解除映射前始终有效。
	return *(**itemSlot)(unsafe.Pointer(&view)), nil
}

var itemRefusals = map[uint64]string{
	4:  "请求已过期，未执行领取。",
	6:  "插件无法读取游戏状态（GameMan）。",
	7:  "插件无法确认当前会话（CSSessionManager），已拒绝领取。",
	8:  "游戏报告处于在线模式，已拒绝领取。",
	9:  "游戏正在传送或进入新周目，请等待场景切换完成。",
	10: "检测到多人大厅或联机会话活动，已拒绝领取。",
	11: "尚未找到本地角色，请进入游戏世界后再试。",
	12: "插件无法取得物品管理器（MapItemMan）。",
	13: "当前游戏参数中找不到此物品或质变，请换一个条目。",
	14: "该武器不支持所选强化等级，请调低等级后重试。",
	15: "物品请求参数无效，请检查插件和管理器版本。",
	16: "当前无法读取游戏物品参数，请等待加载完成。",
	17: "请求数量超过此道具的背包与木箱总容量，请减少数量。",
}

// 与 items/src/lib.rs 的状态机对应。只允许一个在途请求，超时不重试。
func requestItem(slot *itemSlot, payload uint64, wait time.Duration) error {
	const pending uint64 = 1 << 63
	if !slot.state.CompareAndSwap(itemReady, 1) {
		switch slot.state.Load() {
		case 0, 5:
			return errors.New("插件尚未就绪或不支持此游戏版本（仅适配文件版本 2.7.2.0）。")
		}
		return errors.New("上一次请求未确认，请先核对背包并重启游戏。")
	}
	// 发布截止时间前写完载荷，插件只接管已发布的请求。
	slot.payload.Store(payload)
	request := pending | uint64((windows.DurationSinceBoot() + wait).Milliseconds())
	slot.state.Store(request)
	deadline := time.Now().Add(wait)
	for {
		state := slot.state.Load()
		if state == 2 {
			slot.state.Store(itemReady)
			return nil
		}
		if reason, refused := itemRefusals[state]; refused {
			slot.state.Store(itemReady)
			return errors.New(reason)
		}
		if !time.Now().Before(deadline) {
			if slot.state.CompareAndSwap(request, itemReady) {
				return errors.New("游戏未及时响应，已取消领取。")
			}
			return errors.New("无法确认领取结果，请核对背包和木箱，勿重复操作。")
		}
		time.Sleep(15 * time.Millisecond)
	}
}
