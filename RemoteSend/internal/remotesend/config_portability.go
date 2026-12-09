package remotesend

import (
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"
)

// Rule: 外部 JSON 在解析前限量，导出也遵循同一上限，保证生成的文件可重新导入。
const MaxSettingsTransferBytes = 4 * 1024 * 1024

type settingsExport struct {
	Format   string   `json:"format"`
	Version  int      `json:"version"`
	Settings Settings `json:"settings"`
}

// Rule: 配置迁移不携带凭据或主机信任，不能继承另一台电脑的凭据状态。
func portableSettings(settings Settings) Settings {
	out := Settings{SchemaVersion: settings.SchemaVersion, Servers: make([]Server, len(settings.Servers))}
	for i, server := range settings.Servers {
		server.RememberSecret = false
		server.HasSavedSecret = false
		if server.Directories == nil {
			server.Directories = []Directory{}
		}
		if server.AuthType == "password" {
			server.PrivateKeyPath = ""
		}
		out.Servers[i] = server
	}
	return out
}

func (s *Store) ExportSettings() ([]byte, error) {
	settings, err := s.Read()
	if err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(settingsExport{Format: "RemoteSend", Version: 1, Settings: portableSettings(settings)}, "", "  ")
	if err != nil {
		return nil, err
	}
	if len(b)+1 > MaxSettingsTransferBytes {
		return nil, Failure("CONFIG_EXPORT_FAILED", "配置超过 4 MiB，无法导出")
	}
	return append(b, '\n'), nil
}

func DecodeSettingsExport(b []byte) (Settings, error) {
	if len(b) > MaxSettingsTransferBytes {
		return Settings{}, Failure("CONFIG_IMPORT_INVALID", "配置文件超过 4 MiB，无法导入")
	}
	var document settingsExport
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return Settings{}, Failure("CONFIG_IMPORT_INVALID", "不是有效的 RemoteSend 配置文件，或含有不支持的字段")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return Settings{}, Failure("CONFIG_IMPORT_INVALID", "配置文件包含多余内容")
	}
	if document.Format != "RemoteSend" || document.Version != 1 {
		return Settings{}, Failure("CONFIG_IMPORT_INVALID", "不支持此配置文件格式或版本")
	}
	if err := Validate(document.Settings, false); err != nil {
		return Settings{}, err
	}
	return portableSettings(document.Settings), nil
}

func (s *Store) ImportSettings(incoming Settings) (Settings, error) {
	if err := Validate(incoming, false); err != nil {
		return Settings{}, err
	}
	if len(incoming.Servers) == 0 {
		return Settings{}, Failure("CONFIG_IMPORT_INVALID", "配置文件中没有可导入的服务器")
	}
	incoming = portableSettings(incoming)
	// Rule: 重新分配服务器 ID，防止外部配置碰撞本机凭据；常用目录及默认关系保持不变。
	for i := range incoming.Servers {
		incoming.Servers[i].ID = NewID()
	}
	unlock, err := LockWait("settings")
	if err != nil {
		return Settings{}, err
	}
	defer unlock()
	current, err := s.Read()
	if err != nil {
		return Settings{}, err
	}
	current.Servers = append(current.Servers, incoming.Servers...)
	persisted := Settings{SchemaVersion: current.SchemaVersion, Servers: append([]Server(nil), current.Servers...)}
	for i := range persisted.Servers {
		persisted.Servers[i].HasSavedSecret = false
	}
	b, err := json.MarshalIndent(persisted, "", "  ")
	if err != nil {
		return Settings{}, err
	}
	if err = AtomicWrite(filepath.Join(s.Root, "config.json"), append(b, '\n')); err != nil {
		return Settings{}, Failure("CONFIG_WRITE_FAILED", "导入保存失败，原配置未修改，请检查应用数据目录")
	}
	return current, nil
}
