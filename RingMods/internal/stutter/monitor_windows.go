package stutter

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel     = windows.NewLazySystemDLL("kernel32.dll")
	counter    = kernel.NewProc("QueryPerformanceCounter")
	frequency  = kernel.NewProc("QueryPerformanceFrequency")
	user       = windows.NewLazySystemDLL("user32.dll")
	foreground = user.NewProc("GetForegroundWindow")
	owner      = user.NewProc("GetWindowThreadProcessId")
	cfg        = windows.NewLazySystemDLL("cfgmgr32.dll")
	register   = cfg.NewProc("CM_Register_Notification")
	unregister = cfg.NewProc("CM_Unregister_Notification")
	pdh        = windows.NewLazySystemDLL("pdh.dll")
	openQuery  = pdh.NewProc("PdhOpenQueryW")
	closeQuery = pdh.NewProc("PdhCloseQuery")
	add        = pdh.NewProc("PdhAddEnglishCounterW")
	collect    = pdh.NewProc("PdhCollectQueryData")
	value      = pdh.NewProc("PdhGetFormattedCounterValue")
	hz         int64
)

func now() float64 {
	var t int64
	counter.Call(uintptr(unsafe.Pointer(&t)))
	return float64(t) * 1000 / float64(hz)
}

var noGame = errors.New("未找到 eldenring.exe")

func findGame() (uint32, error) {
	h, e := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if e != nil {
		return 0, e
	}
	defer windows.CloseHandle(h)
	var p windows.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	var pid uint32
	for e = windows.Process32First(h, &p); e == nil; e = windows.Process32Next(h, &p) {
		if strings.EqualFold(windows.UTF16ToString(p.ExeFile[:]), "eldenring.exe") {
			if pid != 0 {
				return 0, fmt.Errorf("有多个 eldenring.exe")
			}
			pid = p.ProcessID
		}
	}
	if e != windows.ERROR_NO_MORE_FILES {
		return 0, e
	}
	if pid == 0 {
		return 0, noGame
	}
	return pid, nil
}

type focus struct {
	MS   float64
	Game bool
}
type device struct {
	MS            float64
	Class, Action string
}
type sample struct{ MS, CPU, DPC, Interrupt, PagesIn, DiskReadBps, DiskLatencySec, GameReadBps, GameCPU float64 }
type monitor struct {
	mu            sync.Mutex
	Focus         []focus
	Devices       []device
	Samples       []sample
	recentThreads []threadSample
	ThreadError   string         `json:",omitempty"`
	ModuleErrors  map[string]int `json:",omitempty"`
}

func (m *monitor) watch(pid uint32, stop <-chan struct{}, ready chan<- error) error {
	game, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(game)
	exited := func() (bool, error) {
		state, e := windows.WaitForSingleObject(game, 0)
		return state == windows.WAIT_OBJECT_0, e
	}
	frequency.Call(uintptr(unsafe.Pointer(&hz)))
	// 只接收设备接口到达和移除，不读取手柄输入或序列号。
	callback := windows.NewCallback(func(handle, kind, action, data, size uintptr) uintptr {
		if action <= 1 {
			m.mu.Lock()
			m.Devices = append(m.Devices, device{now(), []string{"USB", "HID"}[kind], []string{"arrival", "removal"}[action]})
			m.mu.Unlock()
		}
		return 0
	})
	for i, id := range []string{"{A5DCBF10-6530-11D2-901F-00C04FB951ED}", "{4D1E55B2-F16F-11CF-88CB-001111000030}"} {
		// CM_NOTIFY_FILTER 的联合体由 WCHAR InstanceId[200] 决定大小。
		var f struct {
			Size, Flags, Type, Reserved uint32
			GUID                        windows.GUID
			Pad                         [384]byte
		}
		f.Size = uint32(unsafe.Sizeof(f))
		guid, e := windows.GUIDFromString(id)
		if e != nil {
			return e
		}
		f.GUID = guid
		var h uintptr
		if r, _, _ := register.Call(uintptr(unsafe.Pointer(&f)), uintptr(i), callback, uintptr(unsafe.Pointer(&h))); r != 0 {
			return fmt.Errorf("设备通知: %#x", r)
		}
		defer unregister.Call(h)
	}
	var q uintptr
	if r, _, _ := openQuery.Call(0, 0, uintptr(unsafe.Pointer(&q))); r != 0 {
		return fmt.Errorf("PDH: %#x", r)
	}
	defer closeQuery.Call(q)
	paths := []string{
		`\Processor(_Total)\% Processor Time`, `\Processor(_Total)\% DPC Time`, `\Processor(_Total)\% Interrupt Time`, `\Memory\Pages Input/sec`, `\PhysicalDisk(_Total)\Disk Read Bytes/sec`, `\PhysicalDisk(_Total)\Avg. Disk sec/Transfer`, `\Process(eldenring)\IO Read Bytes/sec`, `\Process(eldenring)\% Processor Time`}
	handles := make([]uintptr, len(paths))
	for i, path := range paths {
		s, e := windows.UTF16PtrFromString(path)
		if e != nil {
			return e
		}
		if r, _, _ := add.Call(q, uintptr(unsafe.Pointer(s)), 0, uintptr(unsafe.Pointer(&handles[i]))); r != 0 {
			return fmt.Errorf("%s: %#x", path, r)
		}
	}
	if r, _, _ := collect.Call(q); r != 0 {
		return fmt.Errorf("PDH 初采: %#x", r)
	}
	sampler := threadSampler{pid: pid}
	defer func() { m.ModuleErrors = sampler.moduleErrors }()
	threads := time.NewTicker(threadInterval)
	defer threads.Stop()
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	metrics := time.NewTicker(250 * time.Millisecond)
	defer metrics.Stop()
	poll := func() {
		w, _, _ := foreground.Call()
		var p uint32
		owner.Call(w, uintptr(unsafe.Pointer(&p)))
		m.mu.Lock()
		m.Focus = append(m.Focus, focus{now(), p == pid})
		m.mu.Unlock()
	}
	poll()
	ready <- nil
	for {
		select {
		case <-stop:
			poll()
			return nil
		case <-tick.C:
			poll()
		case <-threads.C:
			point, err := sampler.sample()
			if err != nil {
				if ended, e := exited(); ended && e == nil {
					return nil
				}
				m.ThreadError = err.Error()
				threads.Stop()
				continue
			}
			m.recordThreads(point)
		case <-metrics.C:
			if ended, e := exited(); ended || e != nil {
				return e
			}
			if r, _, _ := collect.Call(q); r != 0 {
				return fmt.Errorf("PDH 采集: %#x", r)
			}
			s := sample{MS: now()}
			fields := []*float64{&s.CPU, &s.DPC, &s.Interrupt, &s.PagesIn, &s.DiskReadBps, &s.DiskLatencySec, &s.GameReadBps, &s.GameCPU}
			for i, h := range handles {
				var v struct {
					Status uint32
					Value  float64
				}
				if r, _, _ := value.Call(h, 0x8200, 0, uintptr(unsafe.Pointer(&v))); r != 0 || v.Status > 1 {
					if ended, e := exited(); ended && e == nil {
						return nil
					}
					return fmt.Errorf("%s: %#x 状态 %#x", paths[i], r, v.Status)
				}
				*fields[i] = v.Value
			}
			m.Samples = append(m.Samples, s)
		}
	}
}
