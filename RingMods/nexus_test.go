package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNexusVersions(t *testing.T) {
	for _, tc := range [][3]string{{"1.9", "v1.10", "update"}, {"v2.0.0", "2", "same"}, {"1.0.12", "1.0.9", "ahead"}, {"", "1.0", "unknown"}, {"1.0-beta", "1.0", "review"}, {"1.04", "1.4", "same"}, {"stable", "stable", "same"}} {
		if got := versionState(tc[0], tc[1]); got != tc[2] {
			t.Errorf("%q: %s", tc, got)
		}
	}
	for _, s := range []string{"https://nexusmods.com/eldenring/mods/9636/?tab=files", "9636"} {
		if id, e := parsePage(s); id != 9636 || e != nil {
			t.Fatal(id, e)
		}
	}
	for _, s := range []string{"https://www.nexusmods.com.evil/eldenring/mods/9636", "https://www.nexusmods.com/skyrim/mods/1", "file:///mods/23", "0", "2147483648", "https://nexusmods.com/eldenring/mods/9636/files"} {
		if _, e := parsePage(s); e == nil {
			t.Fatal(s)
		}
	}
	for src, want := range map[string]nexusLink{"Better Camera 10664 1.2 2026-09-02T13-48Z 56LnTNDCe": {10664, "1.2"}, "Example-333-2-1-3-1700000000": {333, "2.1.3"}, "Some mod 121 1.2": {}, "Spellwheel 1.6.5": {9636, "1.6.5"}} {
		name := "unrecognized.dll"
		if src == "Spellwheel 1.6.5" {
			name = "spellwheel.dll"
		}
		if got, _ := detectedLink(Mod{Name: name, Source: src}); got != want {
			t.Fatal(src, got)
		}
	}
}

type nexusTransport func(*http.Request) (*http.Response, error)

func (f nexusTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestNexusLibrary(t *testing.T) {
	a := sample(t)
	before, e := os.ReadFile(a.source)
	if e != nil {
		t.Fatal(e)
	}
	paths := []string{filepath.Join(t.TempDir(), "MelinaAssist.dll"), filepath.Join(t.TempDir(), "MelinaAssets"), filepath.Join(t.TempDir(), "unrecognized.dll")}
	for _, path := range paths {
		before = append(before, []byte("\n[[natives]]\npath = '"+path+"'\n")...)
	}
	if e = os.WriteFile(a.source, before, 0600); e != nil {
		t.Fatal(e)
	}
	if e = a.SetNexus(paths[2], "https://www.nexusmods.com/eldenring/mods/9636?tab=files", "1.2", false); e != nil {
		t.Fatal(e)
	}
	if e = a.SetNexus(paths[2], "javascript:1", "2", false); e == nil {
		t.Fatal("接受了非法链接")
	}
	calls := 0
	client := &http.Client{Transport: nexusTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		b, e := io.ReadAll(r.Body)
		if e != nil {
			t.Fatal(e)
		}
		s := string(b)
		if r.URL.String() != nexusEndpoint || strings.Contains(s, "dll") || strings.Count(s, "modId:11404") != 1 || !strings.Contains(s, "modId:9636") {
			t.Fatal(s)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":{"m11404":null,"m9636":{"modId":9636,"name":"Wheel","version":"1.3"}},"errors":[{"path":["m11404"],"message":"not found"}]}`))}, nil
	})}
	if e = a.checkUpdates(client); e != nil || calls != 1 {
		t.Fatal(e, calls)
	}
	reopened := &App{source: a.source, home: a.home}
	l, e := reopened.List()
	if e != nil || l.Mods[0].Nexus.State != "failed" || l.Mods[1].Nexus.State != "failed" || l.Mods[2].Nexus.State != "update" {
		t.Fatal(l, e)
	}
	client.Transport = nexusTransport(func(r *http.Request) (*http.Response, error) { a.CancelUpdateCheck(); return nil, r.Context().Err() })
	if e = a.checkUpdates(client); e == nil {
		t.Fatal("未取消")
	}
	l, e = a.List()
	if e != nil || l.Mods[2].Nexus.State != "update" {
		t.Fatal(l, e)
	}
	client.Transport = nexusTransport(func(r *http.Request) (*http.Response, error) { return nil, errors.New("offline") })
	if e = a.checkUpdates(client); e != nil {
		t.Fatal(e)
	}
	l, e = a.List()
	if e != nil || l.Mods[2].Nexus.State != "failed" {
		t.Fatal(l, e)
	}
	if e = a.SetNexus(paths[0], "", "", false); e != nil {
		t.Fatal(e)
	}
	l, e = a.List()
	if e != nil || l.Mods[0].Nexus.State != "unlinked" {
		t.Fatal(l, e)
	}
	if e = a.SetNexus(paths[0], "", "", true); e != nil {
		t.Fatal(e)
	}
	l, e = a.List()
	if e != nil || l.Mods[0].Nexus.ID != 11404 {
		t.Fatal(l, e)
	}
	after, e := os.ReadFile(a.source)
	if e != nil || string(after) != string(before) || l.Profile != a.source {
		t.Fatal("更新检查改动了游戏配置", e)
	}
}
func TestNexusLive(t *testing.T) {
	if os.Getenv("RING_TEST_NEXUS") != "1" {
		t.Skip("需显式启用 N 网联网验证")
	}
	a := App{home: filepath.Join(os.Getenv("LOCALAPPDATA"), "RingMods")}
	l, e := a.List()
	if e != nil {
		t.Fatal(e)
	}
	ids := map[int]bool{}
	var batch []int
	for _, m := range l.Mods {
		if m.Nexus.ID != 0 && !ids[m.Nexus.ID] {
			batch = append(batch, m.Nexus.ID)
			ids[m.Nexus.ID] = true
		}
	}
	if len(batch) == 0 {
		t.Fatal("无已关联组件")
	}
	pages, e := fetchPages(context.Background(), &http.Client{Timeout: 15 * time.Second}, batch)
	if e != nil {
		t.Fatal(e)
	}
	for _, m := range l.Mods {
		r := pages[m.Nexus.ID]
		t.Log(m.Name, m.Nexus.ID, m.Nexus.Local, r.Version, r.Failure)
		if m.Nexus.ID > 0 && r.Version == "" {
			t.Fail()
		}
	}
}
