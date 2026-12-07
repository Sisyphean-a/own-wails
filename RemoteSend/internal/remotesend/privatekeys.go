package remotesend

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// DiscoverPrivateKeys 只定位 OpenSSH 常用文件，不读取密钥内容或解析 SSH 配置。
func DiscoverPrivateKeys(home string) ([]string, error) {
	paths := []string{}
	for _, name := range []string{"id_ed25519", "id_rsa", "id_ecdsa", "id_dsa"} {
		path := filepath.Join(home, ".ssh", name)
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("无法检查本机 SSH 私钥位置：%w", err)
		}
		if info.Mode().IsRegular() {
			paths = append(paths, path)
		}
	}
	return paths, nil
}
