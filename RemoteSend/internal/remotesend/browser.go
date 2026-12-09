package remotesend

import (
	"context"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
)

type BrowserLocation struct {
	Path   string `json:"path"`
	Home   string `json:"home"`
	Parent string `json:"parent"`
}
type RemoteDirectory struct {
	Name        string `json:"name"`
	IsDirectory bool   `json:"isDirectory"`
	SizeBytes   string `json:"sizeBytes"`
	Selectable  bool   `json:"selectable"`
	Path        string `json:"path"`
	IsLink      bool   `json:"isLink"`
}
type DirectoryPage struct {
	Path    string            `json:"path"`
	Home    string            `json:"home"`
	Parent  string            `json:"parent"`
	Entries []RemoteDirectory `json:"entries"`
}
type directorySession struct {
	mu         sync.Mutex
	ctx        context.Context
	connection *connection
	files      map[string]os.FileInfo
	home       string
}
type BrowserReadInput struct {
	OperationID string `json:"operationId"`
	Path        string `json:"path"`
}
type BrowserSelectionInput struct {
	OperationID string   `json:"operationId"`
	Paths       []string `json:"paths"`
}

func remoteParent(p string) string {
	p = strings.TrimRight(p, "/")
	if p == "" || (len(p) == 2 && p[1] == ':') {
		return ""
	}
	parent := path.Dir(p)
	if parent == "." || parent == p {
		return ""
	}
	if (len(parent) == 2 && parent[1] == ':') || (len(parent) == 3 && parent[0] == '/' && parent[2] == ':') {
		parent += "/"
	}
	return parent
}
func (e *Engine) OpenBrowser(input TestInput) (Snapshot, error) {
	connectionFields := input.Server
	connectionFields.Directories = nil
	connectionFields.DefaultDirectoryID = nil
	if err := Validate(Settings{SchemaVersion: 1, Servers: []Server{connectionFields}}, false); err != nil {
		return Snapshot{}, err
	}
	return e.begin("browse", input.Server, "", []File{}, func(ctx context.Context) error {
		c, err := e.connect(ctx, input.Server, input.Secret)
		if err != nil {
			return err
		}
		defer c.Close()
		home, err := c.sftp.Getwd()
		if err != nil {
			return Failure("REMOTE_PATH_FAILED", "无法取得服务器登录目录，请检查 SFTP 配置")
		}
		home, err = c.sftp.RealPath(home)
		if err != nil || !RemoteAbsolute(home) {
			return Failure("REMOTE_PATH_FAILED", "服务器未返回可用的绝对目录")
		}
		session := &directorySession{ctx: ctx, connection: c, home: home}
		c.raw.pause(true)
		e.mu.Lock()
		e.browser = session
		e.mu.Unlock()
		defer func() {
			e.mu.Lock()
			if e.browser == session {
				e.browser = nil
			}
			e.mu.Unlock()
		}()
		e.change(func(s *Snapshot) {
			s.State = "browsing"
			s.Browser = &BrowserLocation{Path: home, Home: home, Parent: remoteParent(home)}
		})
		disconnected := make(chan error, 1)
		go func() { disconnected <- c.ssh.Wait() }()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-disconnected:
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return Failure("CONNECTION_LOST", "浏览连接已断开，已选目录仍保留；请关闭后重新连接")
		}
	})
}
func (e *Engine) browserFor(id string) (*directorySession, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.snapshot.OperationID != id || (e.snapshot.Kind != "browse" && e.snapshot.Kind != "receive") || !e.running || e.snapshot.State != "browsing" || e.browser == nil {
		return nil, Failure("BROWSER_CLOSED", "目录浏览会话尚未就绪或已关闭，请重新打开")
	}
	return e.browser, nil
}
func (e *Engine) ReadDirectory(input BrowserReadInput) (DirectoryPage, error) {
	session, err := e.browserFor(input.OperationID)
	if err != nil {
		return DirectoryPage{}, err
	}
	if !RemoteAbsolute(input.Path) {
		return DirectoryPage{}, invalid("remotePath", "请填写服务器上的绝对目录")
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.ctx.Err() != nil {
		return DirectoryPage{}, Failure("BROWSER_CLOSED", "目录选择器已关闭")
	}
	c := session.connection
	c.raw.pause(false)
	defer c.raw.pause(true)
	canonical, err := c.sftp.RealPath(input.Path)
	if err != nil || !RemoteAbsolute(canonical) {
		if connectionError(err) {
			c.raw.Close()
		}
		return DirectoryPage{}, Failure("REMOTE_PATH_FAILED", "无法解析此目录，请检查路径、权限和连接")
	}
	info, err := c.sftp.Stat(canonical)
	if err != nil || !info.IsDir() {
		if connectionError(err) {
			c.raw.Close()
		}
		return DirectoryPage{}, Failure("REMOTE_PATH_FAILED", "该路径不是可访问的目录，请检查路径和权限")
	}
	entries, err := c.sftp.ReadDir(canonical)
	if err != nil {
		if connectionError(err) {
			c.raw.Close()
		}
		return DirectoryPage{}, Failure("REMOTE_PATH_FAILED", "无法列出此目录，请检查读取权限；已选目录仍保留")
	}
	page := DirectoryPage{Path: canonical, Home: session.home, Parent: remoteParent(canonical), Entries: []RemoteDirectory{}}
	listedFiles := make(map[string]os.FileInfo)
	for _, entry := range entries {
		name := entry.Name()
		if name == "." || name == ".." {
			continue
		}
		if strings.ContainsAny(name, "/\x00") {
			return DirectoryPage{}, Failure("REMOTE_PATH_FAILED", "服务器返回了无效的目录名称")
		}
		link := entry.Mode()&os.ModeSymlink != 0
		if entry.Mode().IsRegular() {
			listedFiles[path.Join(canonical, name)] = entry
		}
		if entry.IsDir() || link || e.receiveBrowser() {
			page.Entries = append(page.Entries, RemoteDirectory{Name: name, Path: path.Join(canonical, name), IsLink: link, IsDirectory: entry.IsDir(), Selectable: entry.Mode().IsRegular(), SizeBytes: strconv.FormatInt(entry.Size(), 10)})
		}
	}
	session.files = listedFiles
	sort.Slice(page.Entries, func(i, j int) bool {
		a, b := strings.ToLower(page.Entries[i].Name), strings.ToLower(page.Entries[j].Name)
		if a == b {
			return page.Entries[i].Name < page.Entries[j].Name
		}
		return a < b
	})
	e.mu.Lock()
	if e.snapshot.OperationID != input.OperationID || !e.running || session.ctx.Err() != nil {
		e.mu.Unlock()
		return DirectoryPage{}, Failure("BROWSER_CLOSED", "目录选择器已关闭")
	}
	// Effect: 大目录内容仅经本次 RPC 返回，不重复放入状态事件。
	e.snapshot.Browser = &BrowserLocation{Path: page.Path, Home: page.Home, Parent: page.Parent}
	e.snapshot.Revision++
	e.mu.Unlock()
	return page, nil
}
func (e *Engine) ResolveDirectories(input BrowserSelectionInput) ([]Directory, error) {
	session, err := e.browserFor(input.OperationID)
	if err != nil {
		return nil, err
	}
	if len(input.Paths) == 0 {
		return nil, invalid("paths", "请至少选择一个目录")
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	c := session.connection
	c.raw.pause(false)
	defer c.raw.pause(true)
	result := []Directory{}
	seen := map[string]bool{}
	for _, p := range input.Paths {
		if session.ctx.Err() != nil {
			return nil, Failure("BROWSER_CLOSED", "目录选择器已关闭")
		}
		if !RemoteAbsolute(p) {
			return nil, invalid("paths", "所选路径不是远程绝对目录")
		}
		canonical, err := c.sftp.RealPath(p)
		if err != nil {
			if connectionError(err) {
				c.raw.Close()
			}
			return nil, &Fault{Code: "REMOTE_PATH_FAILED", Message: "所选目录无法解析，请移除此项或检查权限", RemotePath: p}
		}
		info, err := c.sftp.Stat(canonical)
		if err != nil || !info.IsDir() {
			if connectionError(err) {
				c.raw.Close()
			}
			return nil, &Fault{Code: "REMOTE_PATH_FAILED", Message: "所选路径已失效、没有权限或不是目录，请移除此项", RemotePath: p}
		}
		if !RemoteAbsolute(canonical) {
			return nil, Failure("REMOTE_PATH_FAILED", "服务器未返回可用的绝对目录")
		}
		if !seen[canonical] {
			seen[canonical] = true
			name := path.Base(strings.TrimRight(canonical, "/"))
			if name == "." || name == "/" || name == "" {
				name = canonical
			}
			result = append(result, Directory{ID: NewID(), Name: name, Path: canonical})
		}
	}
	if session.ctx.Err() != nil {
		return nil, Failure("BROWSER_CLOSED", "目录选择器已关闭")
	}
	return result, nil
}
func (e *Engine) CloseBrowser(id string) error {
	e.mu.Lock()
	if e.snapshot.Kind != "browse" || (id != "" && e.snapshot.OperationID != id) {
		e.mu.Unlock()
		return Failure("BROWSER_CLOSED", "此浏览会话已关闭")
	}
	done, running, cancel := e.done, e.running, e.cancel
	if running {
		cancel()
	}
	e.mu.Unlock()
	if done != nil {
		<-done
	}
	return nil
}
