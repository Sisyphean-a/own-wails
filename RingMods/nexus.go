package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 配置按组件路径保存，网络结果按页面共享；同一页面可有多个不同版本的组件。
type nexusLink struct {
	ID    int
	Local string
}
type release struct{ Name, Version, Checked, Failure string }
type nexusStore struct {
	Links map[string]nexusLink
	Pages map[int]release
}
type NexusInfo struct {
	ID                                                   int
	Local, Remote, Name, Checked, Failure, State, Origin string
}

func (a *App) nexusData() (nexusStore, error) {
	var s nexusStore
	b, e := os.ReadFile(filepath.Join(a.home, "nexus.json"))
	if e == nil {
		if e = json.Unmarshal(b, &s); e != nil {
			return s, fmt.Errorf("无法解析 nexus.json：%w", e)
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return s, e
	}
	if s.Links == nil {
		s.Links = map[string]nexusLink{}
	}
	if s.Pages == nil {
		s.Pages = map[int]release{}
	}
	return s, nil
}
func (a *App) saveNexus(s nexusStore) error {
	b, e := json.MarshalIndent(s, "", "  ")
	if e != nil {
		return e
	}
	return a.writeConfig("nexus.json", b, false)
}

var (
	pageLink       = regexp.MustCompile(`(?i)^(?:https://(?:www\.)?nexusmods\.com/eldenring/mods/)?([1-9][0-9]*)/?(?:[?#].*)?$`)
	archiveName    = regexp.MustCompile(`(?i)^.+ ([1-9][0-9]*) (v?[0-9][0-9a-z._-]*) \d{4}-\d{2}-\d{2}T\d{2}-\d{2}Z [a-z0-9_-]+$`)
	legacyName     = regexp.MustCompile(`(?i)^.+?-([1-9][0-9]*)-(v?[0-9]+(?:-[0-9]+)*)-[0-9]{10}$`)
	wheelName      = regexp.MustCompile(`(?i)^spellwheel (v?[0-9]+(?:\.[0-9]+)+)$`)
	numericVersion = regexp.MustCompile(`^[vV]?[0-9]+(?:\.[0-9]+)*$`)
)

func parsePage(s string) (int, error) {
	m := pageLink.FindStringSubmatch(strings.TrimSpace(s))
	if m != nil {
		if n, e := strconv.ParseInt(m[1], 10, 32); e == nil {
			return int(n), nil
		}
	}
	return 0, errors.New("请填写艾尔登法环 Nexus Mods 的 HTTPS 页面链接或数字 ID")
}

// 只读 Windows 版本资源，不加载插件。文件版本和产品版本不同时交由用户确认。
func dllVersion(path string) string {
	n, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil || n == 0 {
		return ""
	}
	data := make([]byte, n)
	if windows.GetFileVersionInfo(path, 0, n, unsafe.Pointer(&data[0])) != nil {
		return ""
	}
	var v *windows.VS_FIXEDFILEINFO
	var size uint32
	if windows.VerQueryValue(unsafe.Pointer(&data[0]), `\`, unsafe.Pointer(&v), &size) != nil || v == nil || uintptr(size) < unsafe.Sizeof(*v) || v.Signature != 0xfeef04bd {
		return ""
	}
	hi, lo := v.FileVersionMS, v.FileVersionLS
	if (hi == 0 && lo == 0) || hi != v.ProductVersionMS || lo != v.ProductVersionLS {
		return ""
	}
	version := fmt.Sprintf("%d.%d.%d", hi>>16, hi&65535, lo>>16)
	if lo&65535 != 0 {
		version += fmt.Sprintf(".%d", lo&65535)
	}
	return version
}

func detectedLink(m Mod) (nexusLink, string) {
	for _, pattern := range []*regexp.Regexp{archiveName, legacyName} {
		if match := pattern.FindStringSubmatch(m.Source); match != nil {
			id, e := parsePage(match[1])
			if e != nil {
				continue
			}
			v := match[2]
			if pattern == legacyName {
				v = strings.ReplaceAll(v, "-", ".")
			}
			return nexusLink{id, v}, "来源包名"
		}
	}
	name := strings.ToLower(m.Name)
	id := map[string]int{"mapforgoblins.dll": 10062, "questpath.dll": 10363, "erdgametools.dll": 9531, "melinaassist.dll": 11404, "melinaassets": 11404, "bettercamera.dll": 10664, "spellwheel.dll": 9636}[name]
	if id == 9636 {
		if match := wheelName.FindStringSubmatch(m.Source); match != nil {
			return nexusLink{id, match[1]}, "来源目录"
		}
	}
	if m.Kind == "natives" && m.Problem == "" {
		if v := dllVersion(m.Path); v != "" {
			return nexusLink{id, v}, "DLL 版本"
		}
	}
	if id == 0 {
		return nexusLink{}, ""
	}
	return nexusLink{ID: id}, "文件名匹配"
}

// 只比较点分数字。预发行、分支和作者自定义标签不能靠字符串顺序判断新旧。
func versionState(local, remote string) string {
	if local == "" {
		return "unknown"
	}
	if strings.EqualFold(local, remote) {
		return "same"
	}
	if !numericVersion.MatchString(local) || !numericVersion.MatchString(remote) {
		return "review"
	}
	parts := func(v string) []string { return strings.Split(strings.TrimLeft(v, "vV"), ".") }
	a, b := parts(local), parts(remote)
	for i := 0; i < max(len(a), len(b)); i++ {
		x, y := "", ""
		if i < len(a) {
			x = strings.TrimLeft(a[i], "0")
		}
		if i < len(b) {
			y = strings.TrimLeft(b[i], "0")
		}
		if x == y {
			continue
		}
		if len(x) < len(y) || len(x) == len(y) && x < y {
			return "update"
		}
		return "ahead"
	}
	return "same"
}
func (s nexusStore) info(m Mod) NexusInfo {
	link, manual := s.Links[m.Path]
	origin := "手动设置"
	if !manual {
		link, origin = detectedLink(m)
	}
	r := s.Pages[link.ID]
	n := NexusInfo{ID: link.ID, Local: link.Local, Origin: origin, Remote: r.Version, Name: r.Name, Checked: r.Checked, Failure: r.Failure}
	switch {
	case link.ID == 0:
		n.State = "unlinked"
	case r.Failure != "":
		n.State = "failed"
	case r.Version == "":
		n.State = "unchecked"
	default:
		n.State = versionState(link.Local, r.Version)
	}
	return n
}
func (a *App) SetNexus(path, page, version string, auto bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, l, e := a.load()
	if e != nil {
		return e
	}
	if !slices.ContainsFunc(l.Mods, func(m Mod) bool { return m.Path == path }) {
		return errors.New("模组已变更，请刷新")
	}
	s, e := a.nexusData()
	if e != nil {
		return e
	}
	if auto {
		delete(s.Links, path)
	} else {
		var id int
		if strings.TrimSpace(page) != "" {
			id, e = parsePage(page)
			if e != nil {
				return e
			}
		}
		s.Links[path] = nexusLink{id, strings.TrimSpace(version)}
	}
	return a.saveNexus(s)
}

const nexusEndpoint = "https://api.nexusmods.com/v2/graphql"

// 4333 是 Nexus 的 Elden Ring 游戏编号；仅发送数字 ID，不上传文件、路径和本地版本。
func fetchPages(ctx context.Context, client *http.Client, ids []int) (map[int]release, error) {
	var q strings.Builder
	q.WriteString("query {")
	for _, id := range ids {
		fmt.Fprintf(&q, " m%d:mod(gameId:4333,modId:%d){modId name version}", id, id)
	}
	q.WriteByte('}')
	body, e := json.Marshal(map[string]string{"query": q.String()})
	if e != nil {
		return nil, e
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, nexusEndpoint, strings.NewReader(string(body)))
	if e != nil {
		return nil, e
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "RingMods/1.0")
	res, e := client.Do(req)
	if e != nil {
		return nil, e
	}
	defer res.Body.Close()
	if res.StatusCode == 429 {
		return nil, errors.New("N 网请求过于频繁，请稍后重试")
	}
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("N 网返回 HTTP %d，请稍后重试", res.StatusCode)
	}
	var data struct {
		Data map[string]*struct {
			ModID         int
			Name, Version string
		}
		Errors []struct {
			Message string
			Path    []any
		}
	}
	if e = json.NewDecoder(res.Body).Decode(&data); e != nil {
		return nil, fmt.Errorf("无法读取 N 网响应：%w", e)
	}
	result := map[int]release{}
	for _, id := range ids {
		key := "m" + strconv.Itoa(id)
		m := data.Data[key]
		var r release
		if m == nil || m.ModID != id || strings.TrimSpace(m.Version) == "" {
			r.Failure = "页面不存在、不可访问或未发布版本，请核对链接"
		} else {
			r.Name = m.Name
			r.Version = strings.TrimSpace(m.Version)
		}
		for _, err := range data.Errors {
			if len(err.Path) == 0 || err.Path[0] == key {
				r.Failure = "N 网查询错误：" + err.Message
				break
			}
		}
		result[id] = r
	}
	return result, nil
}
func (a *App) CancelUpdateCheck() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancelCheck != nil {
		a.cancelCheck()
	}
}
func (a *App) CheckUpdates() error {
	return a.checkUpdates(&http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }})
}
func (a *App) checkUpdates(client *http.Client) error {
	a.mu.Lock()
	if a.cancelCheck != nil {
		a.mu.Unlock()
		return errors.New("正在检查更新")
	}
	l, e := a.library()
	if e != nil {
		a.mu.Unlock()
		return e
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancelCheck = cancel
	a.mu.Unlock()
	defer func() { cancel(); a.mu.Lock(); a.cancelCheck = nil; a.mu.Unlock() }()
	var ids []int
	for _, m := range l.Mods {
		if m.Nexus.ID > 0 {
			ids = append(ids, m.Nexus.ID)
		}
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) == 0 {
		return errors.New("请先给模组关联 N 网页面")
	}
	pages := map[int]release{}
	// 分批限制单次 GraphQL 查询复杂度。网络失败后停止继续发请求。
	var networkErr error
	for batch := range slices.Chunk(ids, 8) {
		if ctx.Err() != nil {
			return errors.New("已取消检查，保留上次结果")
		}
		var results map[int]release
		if networkErr == nil {
			results, networkErr = fetchPages(ctx, client, batch)
		}
		for _, id := range batch {
			r := results[id]
			if networkErr != nil {
				r.Failure = networkErr.Error()
			}
			r.Checked = time.Now().Format(time.RFC3339)
			pages[id] = r
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if ctx.Err() != nil {
		return errors.New("已取消检查，保留上次结果")
	}
	s, e := a.nexusData()
	if e != nil {
		return e
	}
	for id, p := range pages {
		s.Pages[id] = p
	}
	return a.saveNexus(s)
}
