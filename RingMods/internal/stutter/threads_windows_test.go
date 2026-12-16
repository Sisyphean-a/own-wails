package stutter

import (
	"os"
	"testing"
	"time"
	"unsafe"
)

func TestThreadWindow(t *testing.T) {
	a := threadSample{ms: 900, read: 100, faults: 2, threads: []threadPoint{{id: 1, created: 11, cpu: 30000, switches: 100}, {id: 2, created: 12}, {id: 3, created: 13}}}
	b := threadSample{ms: 950, threads: []threadPoint{{id: 1, state: 5, reason: 6}, {id: 2, state: 1}}}
	c := threadSample{ms: 1000, read: 4196, faults: 3, threads: []threadPoint{{id: 1, created: 11, cpu: 40000, switches: 105, state: 5, reason: 6}, {id: 2, created: 12, cpu: 450000, state: 2, module: "test.dll"}, {id: 3, created: 14, cpu: 900000}}}
	points := []threadSample{a, b, c}
	w := summarizeThreads(points, 910, 1010)
	if w == nil || w.ReadBytes != 4096 || w.HardFaults != 1 || w.OldestTID != 1 || len(w.Threads) != 2 {
		t.Fatalf("%+v", w)
	}
	hot, waiting := w.Threads[0], w.Threads[1]
	if hot.EntryModule != "test.dll" || hot.CPUms != 45 || hot.Ready != 1 || hot.Running != 1 || waiting.Switches != 5 || waiting.Waiting != 2 || waiting.CPUms != 1 {
		t.Fatalf("%+v", w)
	}
	if summarizeThreads(points, 1001, 1300) != nil || summarizeThreads(points, 800, 1000) != nil {
		t.Fatal("缺样不应归因")
	}
}

func TestCurrentProcessThreads(t *testing.T) {
	frequency.Call(uintptr(unsafe.Pointer(&hz)))
	s := threadSampler{pid: uint32(os.Getpid())}
	a, err := s.sample()
	if err != nil {
		t.Fatal(err)
	}
	if len(s.modules) == 0 {
		t.Fatalf("未解析自身模块：%v", s.moduleErrors)
	}
	if len(a.threads) == 0 || a.ms <= 0 {
		t.Fatal("未采到当前进程的线程")
	}
	started := time.Now()
	for i := 0; i < 40; i++ {
		p, err := s.sample()
		if err != nil {
			t.Fatal(err)
		}
		if p.ms <= a.ms || p.read < a.read {
			t.Fatal("时钟或进程计数器异常")
		}
	}
	t.Logf("%d 个线程，%d 个模块，平均采样 %s", len(a.threads), len(s.modules), time.Since(started)/40)
}
