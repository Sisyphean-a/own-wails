package stutter

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type activity struct {
	at    time.Time
	label string
}

func readActivities(path string, loc *time.Location) ([]activity, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var acts []activity
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		line := lines.Text()
		var label string
		switch {
		case strings.Contains(line, "[mapphase] 0 ->") && strings.HasSuffix(line, "(open)"):
			label = "地图打开"
		case strings.Contains(line, "[mapphase]") && strings.HasSuffix(line, "-> 0 (gone)"):
			label = "地图关闭"
		case strings.Contains(line, "[COLLECTED] Set changed:"):
			label = "收集列表变化"
		case strings.Contains(line, "Character unloaded."):
			label = "角色卸载"
		case strings.Contains(line, "Game ready detected."):
			label = "角色加载就绪"
		default:
			continue
		}
		stamp, _, ok := strings.Cut(line, "]")
		if !ok {
			return nil, fmt.Errorf("%s: 缺少时间戳", path)
		}
		at, e := time.ParseInLocation("2006-01-02 15:04:05.000", strings.TrimPrefix(stamp, "["), loc)
		if e != nil {
			return nil, fmt.Errorf("%s: %w", path, e)
		}
		acts = append(acts, activity{at, label})
	}
	return acts, lines.Err()
}

func contextAt(acts []activity, start time.Time, duration float64) string {
	end := start.Add(time.Duration(duration * 1e6))
	i := sort.Search(len(acts), func(i int) bool { return !acts[i].at.Before(start.Add(-5 * time.Second)) })
	var parts []string
	for ; i < len(acts) && !acts[i].at.After(end.Add(5*time.Second)); i++ {
		a := acts[i]
		parts = append(parts, fmt.Sprintf("%+.3fs %s", a.at.Sub(start).Seconds(), a.label))
	}
	if len(parts) == 0 {
		return "未匹配到日志事件"
	}
	return strings.Join(parts, "；")
}

type logPaths struct{ erd, mapDir string }

func threadText(w *threadWindow) string {
	if w == nil || len(w.Threads) == 0 {
		return "线程样本不足"
	}
	hot := w.Threads[0]
	name := strings.ReplaceAll(hot.EntryModule, "|", "／")
	if name == "" {
		name = "入口未知"
	}
	var oldest string
	for _, t := range w.Threads {
		if t.TID == w.OldestTID {
			oldest = fmt.Sprintf("最早线程 #%d 运行/就绪/等待 %d/%d/%d", t.TID, t.Running, t.Ready, t.Waiting)
			break
		}
	}
	return fmt.Sprintf("窗口 %.0fms（%d 次）；最忙 #%d %s，CPU %.1fms，切换 %d 次；%s；读取 %.1f KiB，硬缺页 %d", w.End-w.Start, w.Samples, hot.TID, name, hot.CPUms, hot.Switches, oldest, float64(w.ReadBytes)/1024, w.HardFaults)
}

func timeline(path string, logs logPaths, r *report, m *monitor) error {
	if len(m.Focus) == 0 || r.Started.IsZero() {
		return errors.New("缺少时钟基准")
	}
	anchor := r.StartMS
	if anchor == 0 {
		anchor = m.Focus[0].MS
	}
	wall := func(ms float64) time.Time { return r.Started.Add(time.Duration((ms - anchor) * 1e6)) }
	var b strings.Builder
	fmt.Fprintf(&b, "# 艾尔登法环 · %s\n\n%d 帧，超过 50ms 共 %d 次，最长 %.1fms。设备变化 %d 次。\n\n", r.Started.Format("2006-01-02 15:04:05"), r.Count, len(r.Events), r.MaxDisplay, len(m.Devices))
	b.WriteString("地图与收集事件来自 MapForGoblins，角色事件来自 ErdGameTools。时间相对长帧开始，前后各 5 秒；相邻不代表因果。角色重新加载不能单独区分传送、死亡或读档。\n\n")
	if r.Incomplete != "" {
		fmt.Fprintf(&b, "> 采集未完整结束：%s\n\n", r.Incomplete)
	}
	var paths []string
	if logs.erd != "" {
		paths = append(paths, logs.erd)
	} else {
		b.WriteString("- 未启用 ErdGameTools 日志来源\n")
	}
	if logs.mapDir == "" {
		b.WriteString("- 未启用 MapForGoblins 日志来源\n")
	}
	last := wall(m.Focus[len(m.Focus)-1].MS).Add(5 * time.Second)
	for day := r.Started.Add(-5 * time.Second); logs.mapDir != "" && day.Format(time.DateOnly) <= last.Format(time.DateOnly); day = day.AddDate(0, 0, 1) {
		paths = append(paths, filepath.Join(logs.mapDir, "MapForGoblins_"+day.Format(time.DateOnly)+".log"))
	}
	var acts []activity
	for _, p := range paths {
		a, e := readActivities(p, r.Started.Location())
		if e != nil {
			fmt.Fprintf(&b, "- 日志不可用：%s\n", e)
			continue
		}
		fmt.Fprintf(&b, "- %s：%d 条可识别记录（整份日志）\n", filepath.Base(p), len(a))
		acts = append(acts, a...)
	}
	for _, d := range m.Devices {
		action := map[string]string{"arrival": "接入", "removal": "移除"}[d.Action]
		acts = append(acts, activity{wall(d.MS), d.Class + action})
	}
	sort.SliceStable(acts, func(i, j int) bool { return acts[i].at.Before(acts[j].at) })
	if m.ThreadError != "" {
		fmt.Fprintf(&b, "\n> 线程采样中断：%s\n", m.ThreadError)
	}
	for reason, n := range m.ModuleErrors {
		fmt.Fprintf(&b, "\n- %d 次线程入口查询失败：%s\n", n, reason)
	}
	b.WriteString("\n线程状态为 50ms 间隔的抽样次数，不是持续时间。仅比较窗口首尾都存在的线程。入口模块不是调用栈，创建最早的线程不一定是主线程。读取量包含缓存和其他 I/O，不能等同于物理磁盘读取。\n")
	fmt.Fprintf(&b, "\n正常对照：%s\n", threadText(r.BaselineThread))
	b.WriteString("\n|本地时间|显示间隔|焦点|附近事件|线程与进程采样|\n|---|---:|---|---|---|\n")
	labels := map[string]string{"foreground": "前台", "background": "后台", "switch": "切屏附近", "unknown": "不确定"}
	for _, e := range r.Events {
		t := wall(e.MS)
		fmt.Fprintf(&b, "|%s|%.1f ms|%s|%s|%s|\n", t.Format("15:04:05.000"), e.Duration, labels[e.Focus], contextAt(acts, t, e.Duration), threadText(e.Thread))
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	_, e = f.WriteString(b.String())
	return errors.Join(e, f.Close())
}

func replay(path string, logs logPaths, out string) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	var data struct {
		report
		monitor
	}
	if e = json.NewDecoder(f).Decode(&data); e != nil {
		return e
	}
	return timeline(out, logs, &data.report, &data.monitor)
}
