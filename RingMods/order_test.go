package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func orderSample(t *testing.T, extra string) *App {
	t.Helper()
	a := sample(t)
	dir := filepath.Dir(a.source)
	for _, file := range []string{"base.dll", "extra.dll", "pack1/chr/a.dcx", "pack2/CHR/A.dcx", "pack2/parts/a.dcx"} {
		path := filepath.Join(dir, file)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	text := fmt.Sprintf(`profileVersion = 'v1'
supports = [{game='eldenring'}]
[[natives]]
path = '%[1]s\base.dll'
optional = true
[[natives]]
path = '%[1]s\extra.dll'
%[2]s
[[packages]]
id = 'first'
path = '%[1]s\pack1'
[[packages]]
id = 'second'
path = '%[1]s\pack2'
load_after = [{id='first',optional=false}]
`, dir, extra)
	if err := os.WriteFile(a.source, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestManualOrder(t *testing.T) {
	a := orderSample(t, "enabled = false")
	p, l, err := a.load()
	if err != nil {
		t.Fatal(err)
	}
	m := l.Mods
	if swapAdjacent(p, l, m[1].Path, m[2].Path) == nil || swapAdjacent(p, l, m[1].Path, m[0].Path) == nil {
		t.Fatal("不能跨组或用过期顺序交换")
	}
	if err := swapAdjacent(p, l, m[0].Path, m[1].Path); err != nil {
		t.Fatal(err)
	}
	entries := p["natives"].([]any)
	first, second := entries[0].(map[string]any), entries[1].(map[string]any)
	if first["path"] != m[1].Path || first["enabled"] != false || second["path"] != m[0].Path || second["optional"] != true {
		t.Fatal("调整位置必须保留完整条目", entries)
	}
	a.exe = filepath.Join(a.home, "missing.exe")
	if a.SwapAdjacent(m[0].Path, m[1].Path) == nil {
		t.Fatal("ME3 校验失败不能保存")
	}
	_, after, err := a.load()
	if err != nil || after.Profile != a.source || after.Mods[0].Path != m[0].Path {
		t.Fatal(after, err)
	}
}

func TestOrderConstraints(t *testing.T) {
	for _, tc := range []struct{ rule, issue string }{
		{"load_after = [{id='base.dll',optional=false},{id='missing.dll',optional=true}]", ""},
		{"load_after = [{id='missing.dll',optional=false}]", "missing.dll"},
		{"load_after = [{id='base.dll',optional=false}]\nload_before = [{id='base.dll',optional=false}]", "循环"},
		{"load_early=true\nload_after = [{id='base.dll',optional=false}]", "提前加载"},
		{"enabled=false\nload_before = [{id='missing.dll',optional=false}]", ""},
	} {
		a := orderSample(t, tc.rule)
		r, err := a.CheckConflicts()
		if err != nil {
			t.Fatal(r, err)
		}
		if tc.issue == "" {
			if len(r.Blocking) != 0 {
				t.Fatal(r)
			}
		} else if _, err := a.launchConfig(); err == nil || !strings.Contains(err.Error(), tc.issue) {
			t.Fatal(tc.rule, err)
		}
	}
}

func TestResourceOverlaps(t *testing.T) {
	a := orderSample(t, "")
	r, err := a.CheckConflicts()
	if err != nil || len(r.Blocking) != 0 || len(r.Overlaps) != 1 || !strings.Contains(r.Overlaps[0], "1 个") {
		t.Fatal(r, err)
	}
}

func TestPreexistingRegulationConflict(t *testing.T) {
	a := orderSample(t, "")
	for _, pack := range []string{"pack1", "pack2"} {
		if err := os.WriteFile(filepath.Join(filepath.Dir(a.source), pack, "regulation.bin"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.launchConfig(); err == nil || !strings.Contains(err.Error(), "regulation.bin") {
		t.Fatal("已有配置也必须在启动前检查", err)
	}
}
