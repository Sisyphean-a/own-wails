package remotesend

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"golang.org/x/sys/windows"
)

func TestSettingsMigrationRoundTripPreservesLocalCredentialsAndDirectories(t *testing.T) {
	source := testStore(t)
	server := testServer()
	server.RememberSecret = true
	directoryID := NewID()
	server.Directories = []Directory{{ID: directoryID, Name: "发布目录", Path: "/srv/releases"}}
	server.DefaultDirectoryID = &directoryID
	settings := Settings{SchemaVersion: 1, Servers: []Server{server}}
	if _, err := source.Save(SaveInput{Settings: settings, Secrets: map[string]SecretChange{server.ID: {Operation: "set", Value: "source-password"}}}); err != nil {
		t.Fatal(err)
	}
	blob, err := source.Export([]string{server.ID}, "", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(blob, []byte("source-password")) || bytes.Contains(blob, []byte("hasSavedSecret")) || bytes.Contains(blob, []byte(`"rememberSecret": true`)) {
		t.Fatal("导出包含秘密或可误导另一台电脑的凭据状态")
	}
	incoming, err := DecodeSettingsExport(blob)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(incoming.Servers[0].Directories, server.Directories) || *incoming.Servers[0].DefaultDirectoryID != directoryID {
		t.Fatal("目录及默认关系未保留")
	}
	target := testStore(t)
	local := server
	local.ID = NewID()
	local.Host = "local.example"
	if _, err := target.Save(SaveInput{Settings: Settings{SchemaVersion: 1, Servers: []Server{local}}, Secrets: map[string]SecretChange{local.ID: {Operation: "set", Value: "local-password"}}}); err != nil {
		t.Fatal(err)
	}
	untouched := map[string][]byte{"known_hosts": []byte("local-trust"), "send-selection.json": []byte("local-selection")}
	for name, content := range untouched {
		if err := os.WriteFile(filepath.Join(target.Root, name), content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Rule: 即使页面伪造凭据状态或复用本机 ID，新增服务器也不能获取本机已有秘密。
	incoming.Servers[0].RememberSecret = true
	incoming.Servers[0].HasSavedSecret = true
	merged, err := importPlain(target, incoming)
	if err != nil {
		t.Fatal(err)
	}
	if len(merged.Servers) != 2 || merged.Servers[0].Host != local.Host || !merged.Servers[0].HasSavedSecret {
		t.Fatal("导入覆盖了本机配置或凭据状态")
	}
	added := merged.Servers[1]
	if added.ID == local.ID || added.Host != server.Host || added.RememberSecret || added.HasSavedSecret || !reflect.DeepEqual(added.Directories, server.Directories) || *added.DefaultDirectoryID != directoryID {
		t.Fatal("新增服务器未隔离凭据或丢失原配置")
	}
	if secret, found, err := target.Vault.Read(secretKey(local)); err != nil || !found || secret != "local-password" {
		t.Fatal("本机凭据被修改")
	}
	if _, found, err := target.Vault.Read(secretKey(added)); err != nil || found {
		t.Fatal("为导入的服务器继承了本机凭据")
	}
	for name, content := range untouched {
		got, err := os.ReadFile(filepath.Join(target.Root, name))
		if err != nil || !bytes.Equal(got, content) {
			t.Fatal("导入改变了主机信任或发送历史")
		}
	}
	reread, err := target.Read()
	if err != nil || !reflect.DeepEqual(reread, merged) {
		t.Fatal("导入结果没有持久化")
	}
}

func TestSettingsImportWithoutDirectoriesCanBeDisplayedAndSaved(t *testing.T) {
	server := testServer()
	server.Directories = nil
	blob, err := json.Marshal(settingsExport{Format: "RemoteSend", Version: 1, Settings: Settings{SchemaVersion: 1, Servers: []Server{server}}})
	if err != nil {
		t.Fatal(err)
	}
	preview, err := DecodeSettingsExport(blob)
	if err != nil || preview.Servers[0].Directories == nil {
		t.Fatal("无目录的导入预览没有提供可展示的空列表：", err)
	}
	store := testStore(t)
	merged, err := importPlain(store, Settings{SchemaVersion: 1, Servers: []Server{server}})
	if err != nil || merged.Servers[0].Directories == nil {
		t.Fatal("导入结果没有提供可展示的空列表：", err)
	}
	if _, err := store.Save(SaveInput{Settings: merged}); err != nil {
		t.Fatal("无目录的导入配置不能继续保存：", err)
	}
}

func TestSettingsImportRejectsInvalidDocuments(t *testing.T) {
	server := testServer()
	valid := settingsExport{Format: "RemoteSend", Version: 1, Settings: Settings{SchemaVersion: 1, Servers: []Server{server}}}
	blob, _ := json.Marshal(valid)
	cases := map[string][]byte{
		"损坏 JSON": []byte("broken"),
		"错误产品":    bytes.Replace(blob, []byte(`"RemoteSend"`), []byte(`"OtherApp"`), 1),
		"未知格式版本":  bytes.Replace(blob, []byte(`"version":1`), []byte(`"version":9`), 1),
		"未知配置版本":  bytes.Replace(blob, []byte(`"schemaVersion":1`), []byte(`"schemaVersion":9`), 1),
		"夹带密码":    bytes.Replace(blob, []byte(`"host":`), []byte(`"password":"leak","host":`), 1),
		"夹带主机信任":  bytes.Replace(blob, []byte(`"format":`), []byte(`"knownHosts":[],"format":`), 1),
		"尾随数据":    append(append([]byte(nil), blob...), []byte(` {}`)...),
		"空文档":     []byte("null"),
	}
	duplicate := valid
	duplicate.Settings.Servers = []Server{server, server}
	cases["重复服务器 ID"], _ = json.Marshal(duplicate)
	invalidDefault := server
	foreign := NewID()
	invalidDefault.DefaultDirectoryID = &foreign
	invalid := valid
	invalid.Settings.Servers = []Server{invalidDefault}
	cases["默认目录失效"], _ = json.Marshal(invalid)
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeSettingsExport(data); err == nil {
				t.Fatal("无效外部配置被接受")
			}
		})
	}
}

func TestImportedMissingPrivateKeysDoNotBlockOtherConfigurationEdits(t *testing.T) {
	store := testStore(t)
	key := testServer()
	key.AuthType = "privateKey"
	key.PrivateKeyPath = filepath.Join(t.TempDir(), "not-on-this-computer")
	other := testServer()
	imported, err := importPlain(store, Settings{SchemaVersion: 1, Servers: []Server{key, other}})
	if err != nil {
		t.Fatal(err)
	}
	imported.Servers[1].Name = "修改其他服务器"
	if _, err = store.Save(SaveInput{Settings: imported}); err != nil {
		t.Fatal("无法逐项修复迁移后的配置：", err)
	}
	imported.Servers[0].PrivateKeyPath = filepath.Join(t.TempDir(), "another-missing-key")
	if _, err = store.Save(SaveInput{Settings: imported}); err == nil {
		t.Fatal("主动修改私钥路径时未检查本机文件")
	}
}

func TestSettingsImportWriteFailureLeavesOriginalConfigurationAndSecrets(t *testing.T) {
	store := testStore(t)
	server := testServer()
	server.RememberSecret = true
	if _, err := store.Save(SaveInput{Settings: Settings{SchemaVersion: 1, Servers: []Server{server}}, Secrets: map[string]SecretChange{server.ID: {Operation: "set", Value: "keep-me"}}}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(store.Root, "config.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(windows.StringToUTF16Ptr(path), windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = importPlain(store, Settings{SchemaVersion: 1, Servers: []Server{testServer()}})
	windows.CloseHandle(h)
	if err == nil {
		t.Fatal("真实替换失败没有返回错误")
	}
	after, readErr := os.ReadFile(path)
	secret, found, vaultErr := store.Vault.Read(secretKey(server))
	if readErr != nil || !bytes.Equal(before, after) || vaultErr != nil || !found || secret != "keep-me" {
		t.Fatal("失败导入改变了旧配置或凭据")
	}
	if err = os.WriteFile(path, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = importPlain(store, Settings{SchemaVersion: 1, Servers: []Server{testServer()}}); err == nil {
		t.Fatal("损坏本机配置被导入覆盖")
	}
	after, _ = os.ReadFile(path)
	if string(after) != "corrupt" {
		t.Fatal("损坏文件未保留")
	}
}

func TestSettingsTransferSizeLimitDoesNotProduceUnimportableExport(t *testing.T) {
	store := testStore(t)
	server := testServer()
	server.Name = string(bytes.Repeat([]byte("x"), MaxSettingsTransferBytes))
	if _, err := store.Save(SaveInput{Settings: Settings{SchemaVersion: 1, Servers: []Server{server}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Export([]string{server.ID}, "", true, false); err == nil {
		t.Fatal("导出生成了超过导入上限的文件")
	}
	if _, err := DecodeSettingsExport(bytes.Repeat([]byte(" "), MaxSettingsTransferBytes+1)); err == nil {
		t.Fatal("解析了超大外部文件")
	}
}

func importPlain(store *Store, st Settings) (Settings, error) {
	b, e := json.Marshal(settingsExport{"RemoteSend", 1, st})
	if e != nil {
		return Settings{}, e
	}
	plan, e := store.PlanFile(b, "")
	if e != nil {
		return Settings{}, e
	}
	choices := map[string]string{}
	for _, row := range plan.Preview() {
		choices[row.ID] = "remote"
	}
	return store.Apply(context.Background(), plan, choices)
}

func TestConcurrentSettingsImportRejectsStalePreview(t *testing.T) {
	store := testStore(t)
	data, _ := plainExport(Settings{1, []Server{testServer()}})
	plan, e := store.PlanFile(data, "")
	if e != nil {
		t.Fatal(e)
	}
	other := testServer()
	if _, e = importPlain(store, Settings{1, []Server{other}}); e != nil {
		t.Fatal(e)
	}
	if _, e = store.Apply(t.Context(), plan, nil); e == nil {
		t.Fatal("过期预览覆盖了并发修改")
	}
	got, e := store.Read()
	if e != nil || len(got.Servers) != 1 || identity(got.Servers[0]) != other.ID {
		t.Fatal(got, e)
	}
}
