package remotesend

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
)

func (d decision) resolve(choice string, cloud bool) (item, error) {
	switch choice {
	case "local":
		return d.local, nil
	case "remote":
		return d.incoming, nil
	case "merge":
		if d.Kind == "merge" {
			return d.merged, nil
		}
	case "":
		switch d.Kind {
		case "same", "push":
			return d.local, nil
		case "merge":
			return d.merged, nil
		case "add", "update":
			return d.incoming, nil
		}
		if !cloud {
			return d.local, nil
		}
	}
	return item{}, problem("请逐项确认冲突、重复和删除")
}
func (t *Transfer) AutoAllowed() bool {
	if t.file == nil || t.revision == "" || t.keys {
		return false
	}
	for _, d := range t.rows {
		switch d.Kind {
		case "same", "push", "merge", "update", "add":
		default:
			return false
		}
		if d.Key && d.Kind != "same" || d.Missing {
			return false
		}
	}
	return true
}
func (t *Transfer) result(s *Store, st Settings, choices map[string]string) (SaveInput, archive, error) {
	out := emptyArchive()
	input := SaveInput{Settings: Settings{SchemaVersion: 1, Servers: []Server{}}, Secrets: map[string]SecretChange{}}
	ids := map[string]string{}
	for _, v := range st.Servers {
		ids[identity(v)] = v.ID
	}
	for id := range t.remote.Deleted {
		out.Deleted[id] = true
	}
	replaced := map[string]bool{}
	for _, d := range t.rows {
		if len(d.replaceIDs) == 0 || choices[d.ID] == "local" || choices[d.ID] == "" && d.Kind != "update" {
			continue
		}
		if ids[d.ID] == "" {
			ids[d.ID] = ids[d.replaceIDs[0]]
		}
		for _, id := range d.replaceIDs {
			replaced[id] = true
		}
	}
	for _, d := range t.rows {
		if d.Kind == "keep" && replaced[d.ID] {
			continue
		}
		v, e := d.resolve(choices[d.ID], t.file != nil)
		if e != nil {
			return input, out, e
		}
		if v.ID == "" {
			if t.file != nil {
				out.Deleted[d.ID] = true
			}
			continue
		}
		delete(out.Deleted, d.ID)
		server := v.Server
		server.ID = ids[d.ID]
		if server.ID == "" {
			server.ID = NewID()
		}
		if server.ID != d.ID {
			server.SyncID = d.ID
		}
		if v.secret != "" {
			server.RememberSecret = true
			input.Secrets[server.ID] = SecretChange{Operation: "set", Value: v.secret}
			out.Secrets[d.ID] = v.secret
		}
		if v.key != "" {
			b := t.remote.Keys[v.key]
			if b == nil {
				b = t.local.Keys[v.key]
			}
			if b == nil {
				return input, out, problem("缺少私钥内容")
			}
			out.Keys[v.key] = b
			out.Refs[d.ID] = v.key
			if d.local.key != v.key {
				server.PrivateKeyPath = s.keyPath(v.key)
			} else {
				server.PrivateKeyPath = d.local.PrivateKeyPath
			}
			if d.incoming.key == v.key {
				v.PrivateKeyPath = d.incoming.PrivateKeyPath
			}
		}
		// 未携带私钥时，已配置的本机路径仅在本机生效，不来回覆盖另一台电脑的路径。
		if t.file != nil && v.AuthType == "privateKey" && v.key == "" && d.Incoming != nil && sameLogin(v.Server, *d.Incoming) {
			v.PrivateKeyPath = d.Incoming.PrivateKeyPath
		}
		out.Settings.Servers = append(out.Settings.Servers, v.Server)
		input.Settings.Servers = append(input.Settings.Servers, server)
	}
	if e := Validate(input.Settings, false); e != nil {
		return input, out, e
	}
	if _, e := plainExport(input.Settings); e != nil {
		return input, out, e
	}
	b, e := json.Marshal(out)
	if e != nil || !fits(b) {
		return input, out, problem("合并后超过 4 MiB，无法完整备份，请减少选择")
	}
	return input, out, nil
}
func (s *Store) writeKeys(a archive, st Settings, created *[]string) error {
	for _, v := range st.Servers {
		h := a.Refs[identity(v)]
		if h == "" || v.PrivateKeyPath != s.keyPath(h) {
			continue
		}
		p := v.PrivateKeyPath
		if e := PrivateDir(filepath.Dir(p)); e != nil {
			return e
		}
		f, e := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if errors.Is(e, os.ErrExist) {
			b, err := readKey(p)
			if err != nil || keyName(b) != h {
				return problem("本机托管私钥内容异常，未覆盖")
			}
			continue
		}
		if e != nil {
			return e
		}
		*created = append(*created, p)
		_, e = f.Write(a.Keys[h])
		closeErr := f.Close()
		if e != nil {
			return e
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

// 锁内只提交预览时核对过的状态；云端与本机不具备跨系统原子性。
func (s *Store) Apply(ctx context.Context, t *Transfer, choices map[string]string) (result Settings, err error) {
	if t == nil {
		return result, problem("请重新预览")
	}
	unlock, e := LockWait("settings")
	if e != nil {
		return result, e
	}
	defer unlock()
	st, e := s.Read()
	if e != nil {
		return result, e
	}
	before, e := s.capture(st, nil, t.keys)
	if e != nil {
		return result, e
	}
	if !reflect.DeepEqual(before, t.local) {
		return result, problem("本机配置已变化，请重新预览")
	}
	input, out, e := t.result(s, st, choices)
	if e != nil {
		return result, e
	}
	next := t.revision
	if t.file != nil && (t.revision == "" || !reflect.DeepEqual(out, t.remote)) {
		b, e := seal(out, t.password)
		if e != nil {
			return result, e
		}
		next = string(b)
	}
	localChanged := !reflect.DeepEqual(portableSettings(input.Settings), before.Settings) || !reflect.DeepEqual(out.Secrets, before.Secrets)
	if localChanged || next != t.revision {
		if e = s.checkpoint(undo, before); e != nil {
			return result, problem("创建本机加密备份失败，已停止")
		}
	}
	created := []string{}
	defer func() {
		for _, p := range created {
			if e := os.Remove(p); e != nil {
				err = problem("操作失败且私钥清理失败，请检查应用 keys 目录")
			}
		}
	}()
	if e = s.writeKeys(out, input.Settings, &created); e != nil {
		return result, e
	}
	if t.file != nil && (next != t.revision || localChanged) {
		if e = t.file.Replace(ctx, t.revision, next); e != nil {
			return result, problem("云端更新或核验失败，本机未提交。请检查 Gist 权限、历史及 1 MB 文件上限，重新预览。")
		}
	}
	result = st
	if localChanged {
		result, e = s.saveLocked(input, true)
		if e != nil {
			if next != t.revision {
				return result, problem("云端已更新，本机保存失败，请核对凭据后重新同步：" + e.Error())
			}
			return result, e
		}
	}
	created = nil
	if t.file != nil && !reflect.DeepEqual(t.base, out) {
		if e = s.checkpoint(t.baseline, out); e != nil {
			return result, problem("配置已提交，但保存同步基线失败，请刷新后重新核对")
		}
	}
	return result, nil
}
