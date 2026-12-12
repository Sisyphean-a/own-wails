package remotesend

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
)

type Store struct {
	Root  string
	Vault Vault
}

func NewStore(root string, vault Vault) *Store { return &Store{Root: root, Vault: vault} }
func secretKey(s Server) string                { return "RemoteSend/server/" + s.ID + "/" + s.AuthType }
func (s *Store) Read() (Settings, error) {
	settings := Settings{SchemaVersion: 1, Servers: []Server{}}
	b, err := os.ReadFile(filepath.Join(s.Root, "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return settings, nil
	}
	if err != nil {
		return settings, Failure("CONFIG_READ_FAILED", "读取服务器配置失败，请检查应用数据目录")
	}
	if err = json.Unmarshal(b, &settings); err != nil {
		return settings, Failure("CONFIG_READ_FAILED", "配置文件损坏，请保留原文件并修复后重试")
	}
	if err = Validate(settings, false); err != nil {
		return settings, Failure("CONFIG_READ_FAILED", "配置内容或版本不受支持："+err.Error())
	}
	if settings.Servers == nil {
		settings.Servers = []Server{}
	}
	for i := range settings.Servers {
		item := &settings.Servers[i]
		_, found, err := s.Vault.Read(secretKey(*item))
		if err != nil {
			return settings, Failure("CREDENTIAL_FAILED", "读取 Windows 已保存凭据失败")
		}
		item.HasSavedSecret = found && item.RememberSecret
		if item.Directories == nil {
			item.Directories = []Directory{}
		}
	}
	return settings, nil
}
func Validate(settings Settings, checkKey bool) error {
	if settings.SchemaVersion != 1 {
		return invalid("schemaVersion", "不支持此配置版本，原文件未修改")
	}
	seen := map[string]bool{}
	identities := map[string]bool{}
	for _, s := range settings.Servers {
		id := identity(s)
		if !ValidID(id) || identities[id] {
			return invalid("syncId", "同步标识无效或重复")
		}
		identities[id] = true
		field := "servers." + s.ID
		if !ValidID(s.ID) || seen[s.ID] {
			return invalid(field, "服务器 ID 无效或重复")
		}
		seen[s.ID] = true
		if strings.TrimSpace(s.Name) == "" {
			return invalid(field+".name", "请填写服务器名称")
		}
		if strings.TrimSpace(s.Host) == "" || strings.ContainsAny(s.Host, "/\\\x00\r\n \t") || strings.Contains(s.Host, "://") {
			return invalid(field+".host", "请填写不带协议的主机名或 IP")
		}
		if strings.Contains(s.Host, ":") && net.ParseIP(strings.Trim(s.Host, "[]")) == nil {
			return invalid(field+".host", "主机和端口需要分别填写")
		}
		if s.Port < 1 || s.Port > 65535 {
			return invalid(field+".port", "端口必须为 1 至 65535")
		}
		if strings.TrimSpace(s.Username) == "" || strings.ContainsRune(s.Username, 0) {
			return invalid(field+".username", "请填写 SSH 用户名")
		}
		if s.AuthType != "password" && s.AuthType != "privateKey" {
			return invalid(field+".authType", "请选择密码或 SSH 私钥认证")
		}
		if s.AuthType == "privateKey" {
			if !filepath.IsAbs(s.PrivateKeyPath) {
				return invalid(field+".privateKeyPath", "请选择私钥文件的绝对路径")
			}
			if checkKey {
				f, e := os.Open(s.PrivateKeyPath)
				if e != nil {
					return invalid(field+".privateKeyPath", "无法读取此私钥文件")
				}
				info, e := f.Stat()
				f.Close()
				if e != nil || !info.Mode().IsRegular() {
					return invalid(field+".privateKeyPath", "私钥不是普通文件")
				}
			}
		}
		dirs := map[string]bool{}
		for _, d := range s.Directories {
			if !ValidID(d.ID) || dirs[d.ID] {
				return invalid(field+".directories", "常用目录 ID 无效或重复")
			}
			dirs[d.ID] = true
			if strings.TrimSpace(d.Name) == "" || !RemoteAbsolute(d.Path) {
				return invalid(field+".directories", "请填写目录名称和远程绝对路径")
			}
		}
		if s.DefaultDirectoryID != nil && !dirs[*s.DefaultDirectoryID] {
			return invalid(field+".defaultDirectoryId", "默认目录不属于此服务器")
		}
	}
	return nil
}
func RemoteAbsolute(p string) bool {
	if strings.ContainsRune(p, 0) || strings.ContainsAny(p, "\r\n") {
		return false
	}
	if strings.HasPrefix(p, "/") {
		return true
	}
	return len(p) >= 3 && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) && p[1] == ':' && (p[2] == '/' || p[2] == '\\')
}
func (s *Store) Save(input SaveInput) (Settings, error) {
	if err := Validate(input.Settings, false); err != nil {
		return Settings{}, err
	}
	unlock, err := LockWait("settings")
	if err != nil {
		return Settings{}, err
	}
	defer unlock()
	return s.saveLocked(input, false)
}

func (s *Store) saveLocked(input SaveInput, migration bool) (Settings, error) {
	old, err := s.Read()
	if err != nil {
		return Settings{}, err
	}
	previousServers := make(map[string]Server, len(old.Servers))
	for _, server := range old.Servers {
		previousServers[server.ID] = server
	}
	for i, server := range input.Settings.Servers {
		previous, found := previousServers[server.ID]
		if migration {
			continue
		}
		input.Settings.Servers[i].SyncID = previous.SyncID
		// Rule: 导入的旧路径可能尚未迁移；只在新增或改变私钥路径时检查本机文件。
		if server.AuthType == "privateKey" && (!found || previous.AuthType != server.AuthType || previous.PrivateKeyPath != server.PrivateKeyPath) {
			if err := Validate(Settings{SchemaVersion: 1, Servers: []Server{server}}, true); err != nil {
				return Settings{}, err
			}
		}
	}
	type saved struct {
		value string
		found bool
	}
	previous := map[string]saved{}
	desired := map[string]*string{}
	for _, item := range old.Servers {
		desired[secretKey(item)] = nil
	}
	ids := map[string]bool{}
	for i := range input.Settings.Servers {
		item := &input.Settings.Servers[i]
		ids[item.ID] = true
		item.HasSavedSecret = false
		if item.AuthType == "password" {
			item.PrivateKeyPath = ""
		}
		key := secretKey(*item)
		change := input.Secrets[item.ID]
		switch change.Operation {
		case "", "keep", "set", "delete":
		default:
			return Settings{}, invalid("secret", "不支持此凭据变更")
		}
		if !item.RememberSecret || change.Operation == "delete" {
			desired[key] = nil
			item.RememberSecret = false
			continue
		}
		if change.Operation == "set" {
			if change.Value == "" {
				return Settings{}, invalid("secret", "保存凭据前请填写密码或私钥口令")
			}
			v := change.Value
			desired[key] = &v
		} else {
			v, found, e := s.Vault.Read(key)
			if e != nil {
				return Settings{}, Failure("CREDENTIAL_FAILED", "无法读取已保存凭据")
			}
			if !found {
				return Settings{}, invalid("secret", "尚无已保存凭据，请输入后保存或取消保存凭据")
			}
			desired[key] = &v
		}
	}
	for id := range input.Secrets {
		if !ids[id] {
			return Settings{}, invalid("secret", "凭据变更引用了不存在的服务器")
		}
	}
	for key := range desired {
		v, ok, e := s.Vault.Read(key)
		if e != nil {
			return Settings{}, Failure("CREDENTIAL_FAILED", "无法备份本应用旧凭据，未保存配置")
		}
		previous[key] = saved{v, ok}
	}
	changed := []string{}
	rollback := func(cause error) error {
		failures := []string{}
		for i := len(changed) - 1; i >= 0; i-- {
			key := changed[i]
			p := previous[key]
			var e error
			if p.found {
				e = s.Vault.Write(key, p.value)
			} else {
				e = s.Vault.Delete(key)
			}
			if e != nil {
				failures = append(failures, key)
			}
		}
		if len(failures) > 0 {
			return Failure("CREDENTIAL_FAILED", "保存失败，部分凭据恢复失败，请重新检查认证信息")
		}
		return cause
	}
	for key, value := range desired {
		p := previous[key]
		if (value == nil && !p.found) || (value != nil && p.found && *value == p.value) {
			continue
		}
		if value == nil {
			err = s.Vault.Delete(key)
		} else {
			err = s.Vault.Write(key, *value)
		}
		if err != nil {
			return Settings{}, rollback(Failure("CREDENTIAL_FAILED", "Windows 凭据更新失败，配置未保存"))
		}
		changed = append(changed, key)
	}
	b, err := json.MarshalIndent(input.Settings, "", "  ")
	if err != nil {
		return Settings{}, rollback(err)
	}
	if err = AtomicWrite(filepath.Join(s.Root, "config.json"), append(b, '\n')); err != nil {
		return Settings{}, rollback(Failure("CONFIG_WRITE_FAILED", "配置文件保存失败，请检查应用数据目录"))
	}
	if !migration {
		return s.Read()
	}
	// 迁移提交后不再读取凭据库，避免把已提交误判为失败并清理刚写入的私钥。
	for i := range input.Settings.Servers {
		input.Settings.Servers[i].HasSavedSecret = input.Settings.Servers[i].RememberSecret
	}
	return input.Settings, nil
}
func (s *Store) Find(id string) (Server, error) {
	settings, err := s.Read()
	if err != nil {
		return Server{}, err
	}
	for _, item := range settings.Servers {
		if item.ID == id {
			return item, nil
		}
	}
	return Server{}, Failure("INVALID_INPUT", "服务器配置已删除，请重新选择")
}
func (s *Store) Secret(server Server) (string, bool, error) {
	if !server.RememberSecret {
		return "", false, nil
	}
	secret, found, err := s.Vault.Read(secretKey(server))
	if err != nil {
		return "", false, Failure("CREDENTIAL_FAILED", "无法读取 Windows 凭据")
	}
	return secret, found, nil
}
