package stutter

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const threadInterval = 50 * time.Millisecond

// 64 位 Windows 的 SYSTEM_THREAD_INFORMATION，紧跟进程记录。
// 只保留目标 PID 的统计值，入口地址仅用于匹配模块，不写入报告。
type systemThread struct {
	Kernel, User, Created       int64
	WaitTime                    uint32
	Start, PID, TID             uintptr
	Priority, BasePriority      int32
	Switches, State, WaitReason uint32
}

type moduleRange struct {
	base, end uintptr
	name      string
}
type threadSampler struct {
	pid          uint32
	buf          []byte
	modules      []moduleRange
	seen         map[uint32]threadEntry
	moduleErrors map[string]int
}

type threadEntry struct {
	created int64
	name    string
}

var queryThread = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQueryInformationThread")
var threadOwner = kernel.NewProc("GetProcessIdOfThread")

// Win11 的批量快照不提供可靠的入口地址，按线程创建时间缓存查询结果。
func (s *threadSampler) entryModule(id uint32, refresh func() error) (string, error) {
	h, err := windows.OpenThread(windows.THREAD_QUERY_INFORMATION, false, id)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	pid, _, e := threadOwner.Call(uintptr(h))
	if pid == 0 {
		return "", e
	}
	if uint32(pid) != s.pid {
		return "", errors.New("线程归属已变化")
	}
	const threadQuerySetWin32StartAddress = 9
	var addr uintptr
	status, _, _ := queryThread.Call(uintptr(h), threadQuerySetWin32StartAddress, uintptr(unsafe.Pointer(&addr)), unsafe.Sizeof(addr), 0)
	if status != 0 {
		return "", fmt.Errorf("查询线程入口：%#x", status)
	}
	if name := s.module(addr); name != "" {
		return name, nil
	}
	if err := refresh(); err != nil {
		return "", err
	}
	if name := s.module(addr); name != "" {
		return name, nil
	}
	return "", errors.New("入口不在已知模块内")
}

func (s *threadSampler) loadModules() error {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPMODULE, s.pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	var e windows.ModuleEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	var list []moduleRange
	for err = windows.Module32First(h, &e); err == nil; err = windows.Module32Next(h, &e) {
		list = append(list, moduleRange{e.ModBaseAddr, e.ModBaseAddr + uintptr(e.ModBaseSize), windows.UTF16ToString(e.Module[:])})
	}
	if err != windows.ERROR_NO_MORE_FILES {
		return err
	}
	s.modules = list
	return nil
}

func (s *threadSampler) module(addr uintptr) string {
	for _, m := range s.modules {
		if addr >= m.base && addr < m.end {
			return m.name
		}
	}
	return ""
}

type threadPoint struct {
	id                      uint32
	created, cpu            int64
	switches, state, reason uint32
	module                  string
}
type threadSample struct {
	ms      float64
	read    int64
	faults  uint32
	threads []threadPoint
}

func (s *threadSampler) sample() (threadSample, error) {
	var point threadSample
	var size uint32
	for {
		err := windows.NtQuerySystemInformation(windows.SystemProcessInformation, unsafe.Pointer(unsafe.SliceData(s.buf)), uint32(len(s.buf)), &size)
		if errors.Is(err, windows.STATUS_INFO_LENGTH_MISMATCH) {
			s.buf = make([]byte, size+size/8)
			continue
		}
		if err != nil {
			return point, err
		}
		break
	}
	point.ms = now()
	data := s.buf[:size]
	const head = int(unsafe.Sizeof(windows.SYSTEM_PROCESS_INFORMATION{}))
	const stride = int(unsafe.Sizeof(systemThread{}))
	for len(data) >= head {
		p := (*windows.SYSTEM_PROCESS_INFORMATION)(unsafe.Pointer(&data[0]))
		n := int(p.NextEntryOffset)
		if n == 0 {
			n = len(data)
		}
		if n < head || n > len(data) {
			return point, errors.New("进程记录长度异常")
		}
		if p.UniqueProcessID != uintptr(s.pid) {
			data = data[n:]
			continue
		}
		if unsafe.Sizeof(uintptr(0)) != 8 || int(p.NumberOfThreads) > (n-head)/stride {
			return point, errors.New("不支持的线程记录布局")
		}
		point.read, point.faults = p.ReadTransferCount, p.HardFaultCount
		point.threads = make([]threadPoint, 0, p.NumberOfThreads)
		if s.seen == nil {
			s.seen = make(map[uint32]threadEntry)
			s.moduleErrors = make(map[string]int)
		}
		refresh := sync.OnceValue(s.loadModules)
		for i := 0; i < int(p.NumberOfThreads); i++ {
			t := (*systemThread)(unsafe.Pointer(&data[head+i*stride]))
			if t.PID != uintptr(s.pid) {
				return point, errors.New("线程 PID 与目标不一致")
			}
			id := uint32(t.TID)
			entry, known := s.seen[id]
			if !known || entry.created != t.Created {
				name, err := s.entryModule(id, refresh)
				if err != nil {
					s.moduleErrors[err.Error()]++
				}
				entry = threadEntry{t.Created, name}
				// 游戏刚创建时加载器可能尚未就绪，不把临时枚举失败固化为整局未知。
				if !errors.Is(err, windows.ERROR_PARTIAL_COPY) && !errors.Is(err, windows.ERROR_BAD_LENGTH) {
					s.seen[id] = entry
				}
			}
			point.threads = append(point.threads, threadPoint{id, t.Created, t.User + t.Kernel, t.Switches, t.State, t.WaitReason, entry.name})
		}
		return point, nil
	}
	return point, errProcessGone
}

var errProcessGone = errors.New("目标进程已退出")

type threadStat struct {
	TID                     uint32
	EntryModule             string `json:",omitempty"`
	CPUms                   float64
	Switches                uint32
	Running, Ready, Waiting int
	LastWaitReason          uint32 `json:",omitempty"`
}
type threadWindow struct {
	Start, End float64
	ReadBytes  int64
	HardFaults uint32
	Samples    int
	OldestTID  uint32
	Threads    []threadStat
}

// 使用实际采样边界，不把一帧的显示时长当成线程执行时长。
func summarizeThreads(points []threadSample, start, end float64) *threadWindow {
	first := sort.Search(len(points), func(i int) bool { return points[i].ms > start }) - 1
	last := sort.Search(len(points), func(i int) bool { return points[i].ms > end }) - 1
	if first < 0 || last <= first {
		return nil
	}
	a, b := points[first], points[last]
	if start-a.ms > float64(threadInterval.Milliseconds())*2 || end-b.ms > float64(threadInterval.Milliseconds())*2 {
		return nil
	}
	w := &threadWindow{Start: a.ms, End: b.ms, ReadBytes: b.read - a.read, HardFaults: b.faults - a.faults, Samples: last - first}
	initial := make(map[uint32]threadPoint, len(a.threads))
	for _, t := range a.threads {
		initial[t.id] = t
	}
	index := make(map[uint32]int, len(b.threads))
	var oldest int64
	for _, t := range b.threads {
		old, ok := initial[t.id]
		if !ok || old.created != t.created {
			continue
		}
		if oldest == 0 || t.created < oldest {
			oldest = t.created
			w.OldestTID = t.id
		}
		index[t.id] = len(w.Threads)
		w.Threads = append(w.Threads, threadStat{TID: t.id, EntryModule: t.module, CPUms: float64(t.cpu-old.cpu) / 10000, Switches: t.switches - old.switches})
	}
	for _, p := range points[first+1 : last+1] {
		for _, t := range p.threads {
			i, ok := index[t.id]
			if !ok {
				continue
			}
			v := &w.Threads[i]
			switch t.state {
			case 2:
				v.Running++
			case 1, 3, 7:
				v.Ready++
			case 5:
				v.Waiting++
				v.LastWaitReason = t.reason
			}
		}
	}
	active := w.Threads[:0]
	for _, v := range w.Threads {
		if v.TID == w.OldestTID || v.Switches > 0 || v.CPUms > 0 || v.Ready+v.Running > 0 {
			active = append(active, v)
		}
	}
	w.Threads = active
	sort.Slice(w.Threads, func(i, j int) bool { return w.Threads[i].CPUms > w.Threads[j].CPUms })
	return w
}

func (m *monitor) threadWindow(start, end float64) *threadWindow {
	m.mu.Lock()
	points := m.recentThreads
	m.mu.Unlock()
	return summarizeThreads(points, start, end)
}

func (m *monitor) recordThreads(p threadSample) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// 留出与快照同长的管道延迟余量，避免 15 秒基线的左端点被提前淘汰。
	for len(m.recentThreads) > 1 && m.recentThreads[1].ms < p.ms-30000 {
		m.recentThreads = m.recentThreads[1:]
	}
	m.recentThreads = append(m.recentThreads, p)
}
