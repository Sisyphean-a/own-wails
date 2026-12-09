package remotesend

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestReceiveLaunchUsesPrivateOneTimeDirectoryRequest(t *testing.T) {
	store := testStore(t)
	requests := filepath.Join(store.Root, "requests")
	if err := PrivateDir(requests); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(t.TempDir(), "中文 folder")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	id := NewID()
	p := filepath.Join(requests, id+".json")
	content, _ := json.Marshal(request{Version: 1, RequestID: id, Mode: "receive", LocalDirectory: directory})
	if err := os.WriteFile(p, content, 0600); err != nil {
		t.Fatal(err)
	}
	launch, err := ParseLaunch([]string{"--receive", "--request", p}, store.Root)
	if err != nil || launch.Mode != "receive" || launch.LocalDirectory != directory || len(launch.Files) != 0 {
		t.Fatalf("空白目录请求错误：%+v %v", launch, err)
	}
	if _, err = ParseLaunch([]string{"--receive", "--request", p}, store.Root); err == nil {
		t.Fatal("获取请求重复消费")
	}
	for _, args := range [][]string{{"--receive", "--directory", directory}, {"--receive", "--request", directory}} {
		if _, err = ParseLaunch(args, store.Root); err == nil {
			t.Fatal("接受非私有请求启动", args)
		}
	}
}
