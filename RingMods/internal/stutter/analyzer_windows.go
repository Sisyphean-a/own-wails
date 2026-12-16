package stutter

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"golang.org/x/sys/windows"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/text/encoding/unicode"
)

type frame struct {
	MS, CPUStart, FrameTime, CPUBusy, GPUTime, GPUBusy, DisplayedTime float64
	Chain                                                             string
}
type event struct {
	MS, Duration float64
	Focus        string
	Thread       *threadWindow `json:",omitempty"`
}
type span struct{ Start, End float64 }
type report struct {
	PID            uint32
	Started        time.Time
	StartMS        float64
	Count, Dropped int
	MaxDisplay     float64
	Incomplete     string `json:",omitempty"`
	Events         []event
	Baseline       *span
	BaselineThread *threadWindow `json:",omitempty"`
	Windows        []span
	Frames         []frame
}

func readFrames(in io.Reader, accept func(frame)) (int, error) {
	b := bufio.NewReader(in)
	if p, _ := b.Peek(2); string(p) == "\xff\xfe" {
		in = unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM).NewDecoder().Reader(b)
	} else {
		in = b
	}
	r := csv.NewReader(in)
	header, e := r.Read()
	if e != nil {
		return 0, e
	}
	var idx []int
	for _, name := range []string{"CPUStartQPCTime", "FrameTime", "CPUBusy", "GPUTime", "GPUBusy", "DisplayedTime", "DisplayLatency", "SwapChainAddress"} {
		i := slices.Index(header, name)
		if i < 0 {
			return 0, fmt.Errorf("PresentMon 缺列 %s: %v", name, header)
		}
		idx = append(idx, i)
	}
	r.ReuseRecord = true
	dropped := 0
	for {
		row, e := r.Read()
		if e == io.EOF {
			return dropped, nil
		}
		if e != nil {
			return dropped, e
		}
		if row[idx[5]] == "NA" {
			dropped++
			continue
		}
		var v [7]float64
		for i := range v {
			n, e := strconv.ParseFloat(row[idx[i]], 64)
			if e != nil || math.IsNaN(n) || math.IsInf(n, 0) {
				return dropped, fmt.Errorf("%s 无效: %q", header[idx[i]], row[idx[i]])
			}
			v[i] = n
		}
		// 显示间隔从上屏开始，不是 CPU 开始绘制或管道收到该行的时刻。
		accept(frame{v[0] + v[6], v[0], v[1], v[2], v[3], v[4], v[5], row[idx[7]]})
	}
}

func classify(f []focus, a, b float64) string {
	i := sort.Search(len(f), func(i int) bool { return f[i].MS > a }) - 1
	if i < 0 {
		return "unknown"
	}
	game := f[i].Game
	for f[i].MS < b {
		i++
		if i == len(f) || f[i].MS-f[i-1].MS > 100 {
			return "unknown"
		}
		if f[i].Game != game {
			return "switch"
		}
	}
	if game {
		return "foreground"
	}
	return "background"
}

type bufferedFrame struct {
	frame
	saved bool
}

type capture struct {
	recent                       []bufferedFrame
	last, normalStart, keepUntil float64
	report                       *report
	monitor                      *monitor
}

func (c *capture) add(f frame) {
	r := c.report
	r.Count++
	end := f.MS + f.DisplayedTime
	r.MaxDisplay = max(r.MaxDisplay, f.DisplayedTime)
	if c.last == 0 || f.MS-c.last > 50 {
		c.normalStart = f.MS
	}
	c.last = f.MS
	// 未触发时只滚动保留前 15 秒。重叠区间内的帧只写一次。
	for len(c.recent) > 0 && c.recent[0].MS+c.recent[0].DisplayedTime < f.MS-15000 {
		c.recent = c.recent[1:]
	}
	c.recent = append(c.recent, bufferedFrame{frame: f})
	if f.DisplayedTime > 50 {
		r.Events = append(r.Events, event{MS: f.MS, Duration: f.DisplayedTime, Focus: "unknown", Thread: c.monitor.threadWindow(f.MS, end)})
		c.normalStart = end
		// 较短的长帧也保留相邻帧，便于对照下一帧的 CPU/GPU 时间。
		c.save(f.MS-250, end+250)
	}
	if f.DisplayedTime > 100 {
		w := span{f.MS - 15000, end + 15000}
		n := len(r.Windows)
		if n > 0 && r.Windows[n-1].End >= w.Start {
			r.Windows[n-1].End = max(w.End, r.Windows[n-1].End)
		} else {
			r.Windows = append(r.Windows, w)
		}
		c.save(w.Start, w.End)
	}
	if r.Baseline == nil && end-c.normalStart >= 15000 {
		start := max(c.normalStart, c.recent[0].MS)
		c.monitor.mu.Lock()
		fg := classify(c.monitor.Focus, start, end) == "foreground"
		c.monitor.mu.Unlock()
		if fg && end-start >= 15000 {
			r.Baseline = &span{start, end}
			r.BaselineThread = c.monitor.threadWindow(start, end)
			c.save(start, end)
		}
	}
	if f.MS <= c.keepUntil {
		c.save(f.MS, c.keepUntil)
	}
}

func (c *capture) save(start, end float64) {
	c.keepUntil = max(c.keepUntil, end)
	for i := len(c.recent) - 1; i >= 0; i-- {
		f := &c.recent[i]
		if f.MS < start {
			break
		}
		if !f.saved {
			c.report.Frames = append(c.report.Frames, f.frame)
			f.saved = true
		}
	}
}

func (c *capture) finish() {
	r := c.report
	sort.SliceStable(r.Frames, func(i, j int) bool { return r.Frames[i].MS < r.Frames[j].MS })
	for i, e := range r.Events {
		r.Events[i].Focus = classify(c.monitor.Focus, e.MS-500, e.MS+e.Duration+500)
	}
}

func Run(argv []string) error {
	flags := flag.NewFlagSet("RingMods --stutter", flag.ExitOnError)
	pm := flags.String("presentmon", filepath.Join(os.Getenv("ProgramFiles"), "AMD", "CNext", "CNext", "PresentMon-x64.exe"), "AMD PresentMon 路径")
	seconds := flags.Int("seconds", 180, "自动采集秒数")
	out := flags.String("out", "stutter-"+time.Now().Format("20060102-150405")+".json", "报告路径")
	session := flags.Bool("session", false, "采集至游戏退出")
	waitGame := flags.Duration("wait", 0, "等待游戏进程启动的时长")
	source := flags.String("replay", "", "用既有 JSON 生成事件时间线")
	var logs logPaths
	flags.StringVar(&logs.erd, "erd-log", "", "erdGameTools.log 路径")
	flags.StringVar(&logs.mapDir, "map-logs", "", "MapForGoblins 日志目录")
	flags.Parse(argv)
	md := strings.TrimSuffix(*out, filepath.Ext(*out)) + ".md"
	if *source != "" {
		return replay(*source, logs, md)
	}
	if *seconds <= 0 || *waitGame < 0 {
		return errors.New("无效采集或等待时长")
	}
	deadline := time.Now().Add(*waitGame)
	pid, e := findGame()
	for errors.Is(e, noGame) && time.Now().Before(deadline) {
		time.Sleep(500 * time.Millisecond)
		pid, e = findGame()
	}
	if e != nil {
		return e
	}
	name := fmt.Sprintf("GameStutter%d", pid)
	lock, e := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr("Local\\"+name))
	if lock != 0 {
		defer windows.CloseHandle(lock)
	}
	if e != nil {
		return fmt.Errorf("无法独占该游戏采集会话: %w", e)
	}
	args := []string{"--process_id", fmt.Sprint(pid), "--session_name", name, "--output_stdout", "--qpc_time_ms"}
	if !*session {
		args = append(args, "--timed", strconv.Itoa(*seconds), "--terminate_after_timed")
	}
	cmd := exec.Command(*pm, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	cmd.Stderr = os.Stderr
	pipe, e := cmd.StdoutPipe()
	if e != nil {
		return e
	}
	var m monitor
	ready, done := make(chan error), make(chan error, 1)
	stop := make(chan struct{})
	go func() { done <- m.watch(pid, stop, ready) }()
	select {
	case e := <-done:
		return e
	case <-ready:
	}
	r := report{PID: pid, Started: time.Now(), StartMS: now()}
	if e = cmd.Start(); e != nil {
		close(stop)
		<-done
		return e
	}
	fmt.Printf("%s PID %d · %s\n", r.Started.Format(time.DateTime), pid, *out)
	c := capture{report: &r, monitor: &m}
	framesDone := make(chan error, 1)
	go func() {
		var err error
		r.Dropped, err = readFrames(pipe, c.add)
		framesDone <- err
		if err != nil {
			_, _ = io.Copy(io.Discard, pipe)
		}
	}()
	var monitorErr, readErr error
	stopTrace := func() {
		// 此版本 PresentMon 在普通权限下不能可靠检测目标进程退出。
		stopPM := exec.Command(*pm, "--session_name", name, "--terminate_existing_session")
		stopPM.SysProcAttr = cmd.SysProcAttr
		if output, err := stopPM.CombinedOutput(); err != nil {
			monitorErr = errors.Join(monitorErr, fmt.Errorf("停止采集失败：%w %s", err, output), cmd.Process.Kill())
		}
	}
	select {
	case monitorErr = <-done:
		stopTrace()
		readErr = <-framesDone
	case readErr = <-framesDone:
		close(stop)
		monitorErr = <-done
		if readErr != nil {
			stopTrace()
		}
		if *session && readErr == nil {
			monitorErr = errors.Join(monitorErr, errors.New("游戏退出前采集流已结束"))
		}
	}
	monitorErr = errors.Join(monitorErr, readErr, cmd.Wait())
	if r.Count == 0 {
		return errors.Join(errors.New("没有显示帧"), monitorErr)
	}
	if monitorErr != nil {
		r.Incomplete = monitorErr.Error()
	}
	c.finish()
	file, e := os.OpenFile(*out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	e = json.NewEncoder(file).Encode(struct {
		*report
		*monitor
	}{&r, &m})
	closeErr := file.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	fmt.Printf("%d 帧，最长 %.2f ms，>50ms %d 次，快照区间 %d，正常对照 %v，设备变更 %d\n", r.Count, r.MaxDisplay, len(r.Events), len(r.Windows), r.Baseline != nil, len(m.Devices))
	return errors.Join(monitorErr, timeline(md, logs, &r, &m))
}
