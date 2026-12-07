package remotesend

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

type SendSelection struct {
	SchemaVersion int               `json:"schemaVersion"`
	LastServerID  string            `json:"lastServerId"`
	Directories   map[string]string `json:"directories"`
}
type SendTarget struct {
	ServerID        string `json:"serverId"`
	RemoteDirectory string `json:"remoteDirectory"`
}

func (s *Store) ReadSendSelection() (SendSelection, error) {
	selection := SendSelection{SchemaVersion: 1, Directories: map[string]string{}}
	data, err := os.ReadFile(filepath.Join(s.Root, "send-selection.json"))
	if errors.Is(err, os.ErrNotExist) {
		return selection, nil
	}
	if err != nil {
		return selection, Failure("SELECTION_READ_FAILED", "无法读取上次发送位置，请检查应用数据目录")
	}
	if json.Unmarshal(data, &selection) != nil || selection.SchemaVersion != 1 || (selection.LastServerID != "" && !ValidID(selection.LastServerID)) {
		return SendSelection{SchemaVersion: 1, Directories: map[string]string{}}, Failure("SELECTION_READ_FAILED", "上次发送位置记录损坏或版本不受支持，请保留原文件并修复")
	}
	for id, dir := range selection.Directories {
		if !ValidID(id) || (dir != "" && !RemoteAbsolute(dir)) {
			return SendSelection{SchemaVersion: 1, Directories: map[string]string{}}, Failure("SELECTION_READ_FAILED", "上次发送位置记录包含无效服务器或路径，请保留原文件并修复")
		}
	}
	if selection.Directories == nil {
		selection.Directories = map[string]string{}
	}
	return selection, nil
}
func (s *Store) RememberSendTarget(target SendTarget) error {
	if !ValidID(target.ServerID) {
		return invalid("serverId", "请选择有效的服务器")
	}
	if target.RemoteDirectory != "" && !RemoteAbsolute(target.RemoteDirectory) {
		return invalid("remoteDirectory", "请填写服务器上的绝对目录")
	}
	// Rule: 和配置保存使用同一跨进程锁，在锁内重读，独立发送窗口不能覆盖其他服务器的历史目录。
	unlock, err := LockWait("settings")
	if err != nil {
		return err
	}
	defer unlock()
	if _, err = s.Find(target.ServerID); err != nil {
		return err
	}
	selection, err := s.ReadSendSelection()
	if err != nil {
		return err
	}
	selection.LastServerID = target.ServerID
	selection.Directories[target.ServerID] = target.RemoteDirectory
	data, err := json.MarshalIndent(selection, "", "  ")
	if err != nil {
		return err
	}
	if err = AtomicWrite(filepath.Join(s.Root, "send-selection.json"), append(data, '\n')); err != nil {
		return Failure("SELECTION_WRITE_FAILED", "无法保存上次发送位置，请检查应用数据目录")
	}
	return nil
}
