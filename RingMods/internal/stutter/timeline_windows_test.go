package stutter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTimelineAcrossMidnight(t *testing.T) {
	dir := t.TempDir()
	for name, line := range map[string]string{
		"MapForGoblins_2026-12-13.log": "[2026-12-13 23:59:59.800] [mapforgoblins] [info] [mapphase] 3 -> 0 (gone)",
		"MapForGoblins_2026-12-14.log": "[2026-12-14 00:00:08.900] [mapforgoblins] [info] [mapphase] 0 -> 3 (open)",
		"erdGameTools.log":             "[2026-12-14 00:00:00.200] [erdGameTools] [info] Character unloaded. Waiting for next in-game load.",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(line), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r := report{Started: time.Date(2026, 12, 13, 23, 59, 57, 0, time.Local), StartMS: 1000, Events: []event{{MS: 4000, Duration: 325, Focus: "foreground"}}}
	m := monitor{Focus: []focus{{990, true}, {14000, true}}}
	path := filepath.Join(dir, "result.md")
	if err := timeline(path, logPaths{filepath.Join(dir, "erdGameTools.log"), dir}, &r, &m); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "前台|-0.200s 地图关闭；+0.200s 角色卸载") || strings.Contains(string(data), "地图打开") {
		t.Fatalf("%v %s", err, data)
	}
}
