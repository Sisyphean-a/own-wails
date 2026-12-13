package main

import (
	"golang.org/x/text/encoding/unicode"
	"strings"
	"testing"
)

func TestDisplayClock(t *testing.T) {
	raw := "CPUStartQPCTime,FrameTime,CPUBusy,GPUTime,GPUBusy,DisplayedTime,DisplayLatency,SwapChainAddress\r\n1200,16,15,16,10,135,20,A\r\n1216,135,134,135,12,NA,NA,A\r\n"
	encoded, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().String(raw)
	if err != nil {
		t.Fatal(err)
	}
	var frames []frame
	dropped, err := readFrames(strings.NewReader(encoded), func(f frame) { frames = append(frames, f) })
	if err != nil || dropped != 1 || len(frames) != 1 || frames[0].MS != 1220 || frames[0].DisplayedTime != 135 {
		t.Fatalf("%v %d %+v", err, dropped, frames)
	}
}

func TestCapture(t *testing.T) {
	var m monitor
	for i := 0; i <= 60000; i += 25 {
		m.Focus = append(m.Focus, focus{float64(i), i < 35800 || i > 36500})
	}
	var r report
	c := capture{monitor: &m, report: &r}
	for i := 1000; i < 59000; {
		d := 20
		switch i {
		case 21000:
			d = 100
		case 32000, 36000:
			d = 120
		}
		c.add(frame{MS: float64(i), DisplayedTime: float64(d)})
		i += d
	}
	c.finish()
	if len(r.Events) != 3 || r.Events[1].Focus != "foreground" || r.Events[2].Focus != "switch" {
		t.Fatal(r.Events)
	}
	if len(r.Windows) != 1 || r.Windows[0] != (span{17000, 51120}) {
		t.Fatal(r.Windows)
	}
	if r.Baseline == nil || *r.Baseline != (span{1000, 16000}) {
		t.Fatal(r.Baseline)
	}
	next := 17000.0
	for _, f := range r.Frames {
		if f.MS < 17000 {
			continue
		}
		if f.MS != next {
			t.Fatalf("帧重复或缺失: %v / %v", f.MS, next)
		}
		next += f.DisplayedTime
	}
	if next != 51140 {
		t.Fatal(next)
	}
}
