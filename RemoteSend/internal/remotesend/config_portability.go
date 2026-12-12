package remotesend

import (
	"bytes"
	"encoding/json"
	"io"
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
		server.ID = identity(server)
		server.SyncID = ""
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

func plainExport(settings Settings) ([]byte, error) {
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

func identity(v Server) string {
	if v.SyncID != "" {
		return v.SyncID
	}
	return v.ID
}
