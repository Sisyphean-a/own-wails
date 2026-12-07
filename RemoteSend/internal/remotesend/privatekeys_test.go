package remotesend

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDiscoverPrivateKeys(t *testing.T) {
	home := t.TempDir()
	found, err := DiscoverPrivateKeys(home)
	if err != nil || found == nil || len(found) != 0 {
		t.Fatalf("无 .ssh 时应为空列表：%v %v", found, err)
	}
	dir := filepath.Join(home, ".ssh")
	if err = os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("本测试只定位文件，不解析密钥"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("id_ed25519.pub")
	write("known_hosts")
	write("config")
	if err = os.Mkdir(filepath.Join(dir, "id_rsa"), 0700); err != nil {
		t.Fatal(err)
	}
	found, err = DiscoverPrivateKeys(home)
	if err != nil || len(found) != 0 {
		t.Fatalf("公钥、SSH 配置和同名目录不能作为私钥候选：%v %v", found, err)
	}
	write("id_ed25519")
	found, err = DiscoverPrivateKeys(home)
	expected := []string{filepath.Join(dir, "id_ed25519")}
	if err != nil || !reflect.DeepEqual(found, expected) {
		t.Fatalf("单把私钥定位错误：%v %v", found, err)
	}
	write("id_ecdsa")
	found, err = DiscoverPrivateKeys(home)
	expected = append(expected, filepath.Join(dir, "id_ecdsa"))
	if err != nil || !reflect.DeepEqual(found, expected) {
		t.Fatalf("多把私钥应返回全部常用候选：%v %v", found, err)
	}
	for _, path := range found {
		content, readErr := os.ReadFile(path)
		if readErr != nil || string(content) != "本测试只定位文件，不解析密钥" {
			t.Fatalf("发现候选不应修改密钥：%s %v", path, readErr)
		}
	}
}
