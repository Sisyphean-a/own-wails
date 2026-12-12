package remotesend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"unsafe"
)

// 本机基线和撤销快照绑定当前 Windows 用户，不使用可移植密码。
func (s *Store) checkpoint(name string, a archive) error {
	b, e := json.Marshal(a)
	if e != nil {
		return e
	}
	in := windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
	var out windows.DataBlob
	if e = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); e != nil {
		return e
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return AtomicWrite(filepath.Join(s.Root, name), unsafe.Slice(out.Data, out.Size))
}
func (s *Store) loadCheckpoint(name string) (archive, error) {
	a := emptyArchive()
	b, e := os.ReadFile(filepath.Join(s.Root, name))
	if e != nil {
		return a, e
	}
	if len(b) == 0 {
		return a, problem("本地同步快照为空")
	}
	in := windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
	var out windows.DataBlob
	if e = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); e != nil {
		return a, e
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	e = json.Unmarshal(unsafe.Slice(out.Data, out.Size), &a)
	return a, e
}

const undo = "before-transfer.dpapi"

type RemoteFile interface {
	Read(context.Context) (string, error)
	Replace(context.Context, string, string) error
}
type item struct {
	Server
	secret, key string
}

func (a archive) index() map[string]item {
	m := map[string]item{}
	for _, v := range a.Settings.Servers {
		m[v.ID] = item{v, a.Secrets[v.ID], a.Refs[v.ID]}
	}
	return m
}
func sameLogin(a, b Server) bool {
	return strings.EqualFold(a.Host, b.Host) && a.Port == b.Port && a.Username == b.Username && a.AuthType == b.AuthType
}
func equal(a, b item) bool {
	if a.key != "" && a.key == b.key {
		a.PrivateKeyPath = b.PrivateKeyPath
	}
	return reflect.DeepEqual(a, b)
}
func mergeFields(l, r, b item) (item, bool) {
	if l.ID == "" || r.ID == "" || b.ID == "" || !sameLogin(l.Server, r.Server) || !sameLogin(l.Server, b.Server) {
		return item{}, false
	}
	out := l
	ok := true
	// 目录与默认目录是一个整体；认证信息与私钥也是一个整体。
	choose := func(x, y, z any) bool {
		if reflect.DeepEqual(x, y) || reflect.DeepEqual(y, z) {
			return false
		}
		if !reflect.DeepEqual(x, z) {
			ok = false
		}
		return true
	}
	if choose(l.Name, r.Name, b.Name) {
		out.Name = r.Name
	}
	dirs := func(v item) any { return []any{v.Directories, v.DefaultDirectoryID} }
	if choose(dirs(l), dirs(r), dirs(b)) {
		out.Directories = r.Directories
		out.DefaultDirectoryID = r.DefaultDirectoryID
	}
	auth := func(v item) any {
		path := v.PrivateKeyPath
		if v.key != "" {
			path = ""
		}
		return []string{v.secret, v.key, path}
	}
	if choose(auth(l), auth(r), auth(b)) {
		out.secret = r.secret
		out.key = r.key
		out.PrivateKeyPath = r.PrivateKeyPath
	}
	return out, ok
}

type Change struct {
	ID, Kind, Detail                   string
	Local, Incoming                    *Server
	Credential, Key, Missing, Retained bool
}
type decision struct {
	Change
	local, incoming, merged item
	replaceIDs              []string
}
type Transfer struct {
	local, remote, base          archive
	rows                         []decision
	file                         RemoteFile
	baseline, password, revision string
	restore, keys                bool
}

func (t *Transfer) Preview() []Change {
	rows := []Change{}
	for _, d := range t.rows {
		if d.Kind != "keep" {
			row := d.Change
			row.Retained = !d.Credential && d.incoming.secret != ""
			rows = append(rows, row)
		}
	}
	return rows
}
func (s *Store) PlanFile(data []byte, password string) (*Transfer, error) {
	a, e := openArchive(data, password, false)
	if e != nil {
		return nil, e
	}
	if len(a.Settings.Servers) == 0 {
		return nil, problem("配置中没有服务器")
	}
	t, err := s.plan(&Transfer{remote: a})
	if err != nil {
		return nil, err
	}
	t.matchFileEntries()
	return t, nil
}

// 旧版追加导入会重建 ID。仅在文件明确指向一个登录目标时合并它的旧副本；跳过则全部保留。
func (t *Transfer) matchFileEntries() {
	type login struct {
		host, user, auth string
		port             int
	}
	key := func(v Server) login { return login{strings.ToLower(v.Host), v.Username, v.AuthType, v.Port} }
	counts := map[login]int{}
	locals := map[login][]item{}
	for _, d := range t.rows {
		if d.Kind == "keep" {
			k := key(d.local.Server)
			locals[k] = append(locals[k], d.local)
		} else {
			counts[key(d.incoming.Server)]++
		}
	}
	for i := range t.rows {
		d := &t.rows[i]
		if d.Kind == "keep" {
			continue
		}
		v := d.incoming.Server
		if d.Local != nil && !sameLogin(*d.Local, v) {
			continue
		}
		if d.Kind == "conflict" && d.Credential {
			d.Kind = "update"
		}
		k := key(v)
		if counts[k] != 1 {
			continue
		}
		candidates := locals[k]
		for _, old := range candidates {
			if (len(candidates) > 1 || d.Local != nil) && old.Name != v.Name {
				continue
			}
			if old.AuthType == "privateKey" && old.PrivateKeyPath != v.PrivateKeyPath && !d.Key {
				continue
			}
			d.replaceIDs = append(d.replaceIDs, old.ID)
			if d.Local == nil {
				copy := old.Server
				d.Local = &copy
			}
			if !d.Credential && d.incoming.secret == "" && !d.Key {
				d.incoming.secret = old.secret
			}
		}
		if len(d.replaceIDs) == 0 {
			continue
		}
		n := len(d.replaceIDs)
		if d.local.ID != "" {
			n++
		}
		d.Kind = "update"
		d.Detail = fmt.Sprintf("覆盖本机 %d 条匹配配置，保留 1 条。", n)
	}
}

func (s *Store) PlanRestore() (*Transfer, error) {
	a, e := s.loadCheckpoint(undo)
	if e != nil {
		return nil, problem("没有可用的本机迁移备份")
	}
	return s.plan(&Transfer{remote: a, restore: true})
}
func (s *Store) PlanSync(ctx context.Context, file RemoteFile, id, password string, keys bool) (*Transfer, error) {
	if !strong(password) {
		return nil, problem("同步密码至少需要 12 个字符")
	}
	rev, e := file.Read(ctx)
	if e != nil {
		return nil, problem("读取私密 Gist 失败，请检查网络、权限、ID 或文件是否被截断")
	}
	t := &Transfer{remote: emptyArchive(), password: password, revision: rev, file: file, baseline: "baseline-" + keyName([]byte(id)) + ".dpapi", keys: keys}
	t.base, e = s.loadCheckpoint(t.baseline)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, problem("本机同步基线损坏，已停止")
	}
	if rev == "" && e == nil {
		return nil, problem("云端快照消失，请检查 Gist 历史，不会自动重建")
	}
	if rev != "" {
		t.remote, e = openArchive([]byte(rev), password, true)
		if e != nil {
			return nil, e
		}
	}
	return s.plan(t)
}
func (s *Store) plan(t *Transfer) (*Transfer, error) {
	unlock, e := LockWait("settings")
	if e != nil {
		return nil, e
	}
	defer unlock()
	st, e := s.Read()
	if e != nil {
		return nil, e
	}
	t.local, e = s.capture(st, nil, t.keys)
	if e != nil {
		return nil, e
	}
	local, remote, base := t.local.index(), t.remote.index(), t.base.index()
	cloud := t.file != nil
	order := []string{}
	// 云端既有顺序优先，本机新增项追加，避免两台设备反复互换快照顺序。
	first, second, seen := t.local, t.remote, local
	if cloud || t.restore {
		first, second, seen = t.remote, t.local, remote
	}
	for _, v := range first.Settings.Servers {
		order = append(order, v.ID)
	}
	for _, v := range second.Settings.Servers {
		if _, ok := seen[v.ID]; !ok {
			order = append(order, v.ID)
		}
	}
	for _, id := range order {
		l, r, b := local[id], remote[id], base[id]
		if r.ID == "" && !cloud && !t.restore {
			t.rows = append(t.rows, decision{Change: Change{ID: id, Kind: "keep"}, local: l})
			continue
		}
		if l.ID != "" && r.ID != "" && sameLogin(l.Server, r.Server) {
			if r.secret == "" && !t.restore && (!cloud || b.secret == "") && (r.AuthType == "password" || r.key == "" || l.key != "" && l.key == r.key) {
				r.secret = l.secret
			}
			if r.AuthType == "privateKey" && r.key == "" && !t.restore {
				r.PrivateKeyPath = l.PrivateKeyPath
				if b.AuthType == "privateKey" && b.key == "" {
					b.PrivateKeyPath = l.PrivateKeyPath
				}
			}
			if r.key != "" && l.key == "" && b.key == r.key && l.PrivateKeyPath == b.PrivateKeyPath {
				l.key = r.key
			}
			if r.key != "" && l.key == "" && l.PrivateKeyPath == s.keyPath(r.key) {
				if data, err := readKey(l.PrivateKeyPath); err == nil && keyName(data) == r.key {
					l.key = r.key
				}
			}
		}
		d := decision{local: l, incoming: r}
		d.ID = id
		d.Credential = t.remote.Secrets[id] != ""
		d.Key = r.key != ""
		if l.ID != "" {
			v := l.Server
			d.Local = &v
		}
		if r.ID != "" {
			v := remote[id].Server
			d.Incoming = &v
		}
		if r.AuthType == "privateKey" && r.key == "" {
			d.Missing = true
			if filepath.VolumeName(r.PrivateKeyPath) != "" && !strings.HasPrefix(r.PrivateKeyPath, `\\`) {
				info, err := os.Stat(r.PrivateKeyPath)
				d.Missing = err != nil || !info.Mode().IsRegular()
			}
		}
		switch {
		case equal(l, r):
			d.Kind = "same"
		case t.restore:
			d.Kind = "update"
			if r.ID == "" {
				d.Kind = "delete"
			} else if l.ID == "" {
				d.Kind = "add"
			}
		case l.ID == "" && (!cloud || b.ID == "" && !t.base.Deleted[id]):
			d.Kind = "add"
			for _, other := range local {
				if sameLogin(other.Server, r.Server) {
					d.Kind = "duplicate"
					d.Detail = "与本机「" + other.Name + "」连接信息相同，标识不同"
					break
				}
			}
		case r.ID == "" && b.ID == "" && !t.remote.Deleted[id]:
			d.Kind = "push"
		case l.ID == "" || r.ID == "":
			d.Kind = "delete"
			if l.ID == "" {
				d.Detail = "本机已删除，确认后删除云端条目"
			} else {
				d.Detail = "云端已删除，确认后删除本机条目"
			}
			if b.ID == "" || l.ID != "" && !equal(l, b) || r.ID != "" && !equal(r, b) {
				d.Kind = "conflict"
			}
		case !cloud:
			d.Kind = "update"
			if !sameLogin(l.Server, r.Server) || r.secret != l.secret && l.secret != "" {
				d.Kind = "conflict"
			}
		case !sameLogin(l.Server, r.Server):
			d.Kind = "conflict"
		case equal(l, b):
			d.Kind = "update"
		case equal(r, b):
			d.Kind = "push"
		default:
			var ok bool
			d.merged, ok = mergeFields(l, r, b)
			if ok {
				d.Kind = "merge"
			} else {
				d.Kind = "conflict"
			}
		}
		if l.ID != "" && r.ID != "" {
			if !sameLogin(l.Server, r.Server) {
				d.Detail += " 登录目标变化，不继承原凭据。"
			}
			if l.secret != r.secret {
				d.Detail += " 凭据变化。"
			}
			if !reflect.DeepEqual(l.Directories, r.Directories) || !reflect.DeepEqual(l.DefaultDirectoryID, r.DefaultDirectoryID) {
				d.Detail += " 目录或默认目录变化。"
			}
		}
		t.rows = append(t.rows, d)
	}
	return t, nil
}
func (s *Store) keyPath(hash string) string { return filepath.Join(s.Root, "keys", hash+".key") }
func (s *Store) Check() (string, error) {
	st, e := s.Read()
	if e != nil {
		return "", e
	}
	issues := []string{}
	n := 0
	for _, v := range st.Servers {
		if v.HasSavedSecret {
			n++
		}
		if v.AuthType == "password" && !v.HasSavedSecret {
			issues = append(issues, v.Name+"：需输入密码")
		}
		if v.AuthType == "privateKey" {
			data, err := readKey(v.PrivateKeyPath)
			if err != nil {
				issues = append(issues, v.Name+"：检查私钥路径")
				continue
			}
			if _, err = ssh.ParseRawPrivateKey(data); err != nil && !v.HasSavedSecret {
				issues = append(issues, v.Name+"：需提供私钥口令")
			}
		}
	}
	return fmt.Sprintf("%d 台服务器，已保存 %d 项凭据。%s", len(st.Servers), n, strings.Join(issues, "；")), nil
}
