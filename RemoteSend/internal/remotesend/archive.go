package remotesend

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/ssh"
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

const prefix = "RemoteSend:2:"
const personalPrefix = "RemoteSend:personal:1\n"
const maxKey = 256 << 10

// 凭据不作为 Wails 返回值；免密文件只允许显式本地导出，不能用作云端格式。
type archive struct {
	Settings Settings
	Secrets  map[string]string
	Keys     map[string][]byte
	Refs     map[string]string
	Deleted  map[string]bool
}

func emptyArchive() archive {
	return archive{Settings{1, []Server{}}, map[string]string{}, map[string][]byte{}, map[string]string{}, map[string]bool{}}
}
func problem(msg string) error   { return Failure("CONFIG_TRANSFER_FAILED", msg) }
func keyName(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }
func validKey(data []byte) bool {
	if len(data) == 0 || len(data) > maxKey {
		return false
	}
	_, err := ssh.ParseRawPrivateKey(data)
	var locked *ssh.PassphraseMissingError
	return err == nil || errors.As(err, &locked)
}
func readKey(path string) ([]byte, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, problem("私钥不可读，请检查路径")
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() {
		return nil, problem("私钥必须是普通文件")
	}
	b, e := io.ReadAll(io.LimitReader(f, maxKey+1))
	if e != nil || !validKey(b) {
		return nil, problem("私钥无效或超过 256 KiB")
	}
	return b, nil
}
func (s *Store) capture(settings Settings, selected []string, keys bool) (archive, error) {
	a := emptyArchive()
	wanted := map[string]bool{}
	for _, id := range selected {
		wanted[id] = true
	}
	total := 0
	for _, v := range settings.Servers {
		if selected != nil && !wanted[v.ID] {
			continue
		}
		delete(wanted, v.ID)
		id := identity(v)
		if v.RememberSecret {
			secret, found, e := s.Secret(v)
			if e != nil {
				return a, e
			}
			if !found || secret == "" {
				return a, problem("无法备份已记住的凭据，请重新保存：" + v.Name)
			}
			a.Secrets[id] = secret
		}
		if keys && v.AuthType == "privateKey" {
			b, e := readKey(v.PrivateKeyPath)
			if e != nil {
				return a, e
			}
			h := keyName(b)
			if a.Keys[h] == nil {
				total += len(b)
				if total > MaxSettingsTransferBytes {
					return a, problem("私钥总量超过迁移上限")
				}
				a.Keys[h] = b
			}
			a.Refs[id] = h
		}
		a.Settings.Servers = append(a.Settings.Servers, v)
	}
	if len(wanted) > 0 {
		return a, problem("服务器列表已变化，请重新选择")
	}
	a.Settings = portableSettings(a.Settings)
	return a, nil
}
func (s *Store) Export(selected []string, password string, plain, keys bool) ([]byte, error) {
	unlock, e := LockWait("settings")
	if e != nil {
		return nil, e
	}
	defer unlock()
	st, e := s.Read()
	if e != nil {
		return nil, e
	}
	if len(selected) == 0 {
		return nil, problem("请选择服务器")
	}
	if plain {
		out := Settings{SchemaVersion: 1}
		for _, v := range st.Servers {
			for _, id := range selected {
				if v.ID == id {
					out.Servers = append(out.Servers, v)
					break
				}
			}
		}
		if len(out.Servers) != len(selected) {
			return nil, problem("请重新选择服务器")
		}
		return plainExport(out)
	}
	a, e := s.capture(st, selected, keys)
	if e != nil {
		return nil, e
	}
	if password == "" {
		raw, err := json.Marshal(a)
		if err != nil {
			return nil, err
		}
		if !fits(raw) {
			return nil, problem("配置超过迁移上限，请分批导出")
		}
		return append([]byte(personalPrefix), raw...), nil
	}
	return seal(a, password)
}
func aead(password string, salt []byte) cipher.AEAD {
	key := argon2.IDKey([]byte(password), salt, 3, 64*1024, 2, 32)
	block, _ := aes.NewCipher(key)
	clear(key)
	g, _ := cipher.NewGCMWithRandomNonce(block)
	return g
}
func strong(password string) bool { return utf8.RuneCountInString(strings.TrimSpace(password)) >= 12 }
func fits(b []byte) bool {
	return len(prefix)+base64.StdEncoding.EncodedLen(16+28+len(b)) <= MaxSettingsTransferBytes
}
func seal(a archive, password string) ([]byte, error) {
	if !strong(password) {
		return nil, problem("加密密码至少需要 12 个字符")
	}
	b, e := json.Marshal(a)
	if e != nil {
		return nil, e
	}
	if !fits(b) {
		return nil, problem("加密包超过 4 MiB，请分批导出")
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	data := aead(password, salt).Seal(salt, nil, b, []byte(prefix))
	return []byte(prefix + base64.StdEncoding.EncodeToString(data)), nil
}
func openArchive(data []byte, password string, cloud bool) (archive, error) {
	a := emptyArchive()
	bad := problem("加密包无效、密码错误或内容被修改")
	if len(data) > MaxSettingsTransferBytes {
		return a, problem("配置超过 4 MiB")
	}
	if !cloud && bytes.HasPrefix(data, []byte(personalPrefix)) {
		return decodeArchive(data[len(personalPrefix):])
	}
	if !bytes.HasPrefix(data, []byte(prefix)) {
		if cloud {
			return a, bad
		}
		st, e := DecodeSettingsExport(data)
		a.Settings = st
		return a, e
	}
	if password == "" && !cloud {
		return a, Failure("ARCHIVE_LOCKED", "此文件导出时已加密，请输入当时的密码")
	}
	b, e := base64.StdEncoding.DecodeString(string(data[len(prefix):]))
	if e != nil || len(b) < 44 || !strong(password) {
		return a, bad
	}
	raw, e := aead(password, b[:16]).Open(nil, nil, b[16:], []byte(prefix))
	if e != nil {
		return a, bad
	}
	return decodeArchive(raw)
}
func decodeArchive(raw []byte) (archive, error) {
	a := emptyArchive()
	bad := problem("配置包内容无效或不完整")
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&a) != nil || d.Decode(new(any)) != io.EOF || Validate(a.Settings, false) != nil {
		return a, bad
	}
	ids := map[string]bool{}
	for _, v := range a.Settings.Servers {
		if v.SyncID != "" || a.Deleted[v.ID] || a.Refs[v.ID] != "" && v.AuthType != "privateKey" {
			return a, bad
		}
		ids[v.ID] = true
	}
	for id, v := range a.Secrets {
		if !ids[id] || v == "" {
			return a, bad
		}
	}
	for id, h := range a.Refs {
		if !ids[id] || a.Keys[h] == nil {
			return a, bad
		}
	}
	for h, key := range a.Keys {
		if h != keyName(key) || !validKey(key) {
			return a, bad
		}
	}
	for id, v := range a.Deleted {
		if !ValidID(id) || !v {
			return a, bad
		}
	}
	a.Settings = portableSettings(a.Settings)
	return a, nil
}
