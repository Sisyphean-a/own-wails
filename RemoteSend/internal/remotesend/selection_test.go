package remotesend

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func selectionServer() Server {
	return Server{ID: NewID(), Name: "fixture", Host: "127.0.0.1", Port: 22, Username: "fixture", AuthType: "password", Directories: []Directory{}}
}
func TestSendSelectionPersistsPerServerAndMergesWindows(t *testing.T) {
	store := testStore(t)
	servers := []Server{}
	for i := 0; i < 8; i++ {
		servers = append(servers, selectionServer())
	}
	if _, err := store.Save(SaveInput{Settings: Settings{SchemaVersion: 1, Servers: servers}}); err != nil {
		t.Fatal(err)
	}
	initial, err := store.ReadSendSelection()
	if err != nil || initial.LastServerID != "" || len(initial.Directories) != 0 {
		t.Fatalf("首次打开不应伪造选择：%+v %v", initial, err)
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(servers))
	for _, server := range servers {
		wg.Add(1)
		go func(server Server) {
			defer wg.Done()
			other := NewStore(store.Root, store.Vault)
			failures <- other.RememberSendTarget(SendTarget{ServerID: server.ID, RemoteDirectory: "/data/" + server.ID})
		}(server)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		if err != nil {
			t.Fatal(err)
		}
	}
	reopened := NewStore(store.Root, store.Vault)
	if err = reopened.RememberSendTarget(SendTarget{ServerID: servers[0].ID, RemoteDirectory: "/资料/last"}); err != nil {
		t.Fatal(err)
	}
	selection, err := reopened.ReadSendSelection()
	if err != nil || selection.LastServerID != servers[0].ID || len(selection.Directories) != len(servers) {
		t.Fatalf("多窗口目录记录丢失：%+v %v", selection, err)
	}
	for i, server := range servers {
		expected := "/data/" + server.ID
		if i == 0 {
			expected = "/资料/last"
		}
		if selection.Directories[server.ID] != expected {
			t.Fatalf("服务器目录串用或丢失：%s %+v", server.ID, selection)
		}
	}
	settings, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	for _, server := range settings.Servers {
		if len(server.Directories) != 0 {
			t.Fatal("发送位置被写成常用目录")
		}
	}
}
func TestSendSelectionRejectsInvalidAndDoesNotOverwriteCorruption(t *testing.T) {
	store := testStore(t)
	server := selectionServer()
	if _, err := store.Save(SaveInput{Settings: Settings{SchemaVersion: 1, Servers: []Server{server}}}); err != nil {
		t.Fatal(err)
	}
	for _, target := range []SendTarget{{ServerID: NewID(), RemoteDirectory: "/tmp"}, {ServerID: server.ID, RemoteDirectory: "relative"}, {ServerID: server.ID, RemoteDirectory: "/data\x00other"}} {
		if err := store.RememberSendTarget(target); err == nil {
			t.Fatalf("无效发送位置被接受：%+v", target)
		}
	}
	path := filepath.Join(store.Root, "send-selection.json")
	corrupt := []byte(`{"schemaVersion":999}`)
	if err := os.WriteFile(path, corrupt, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReadSendSelection(); err == nil {
		t.Fatal("损坏记录被静默接受")
	}
	if err := store.RememberSendTarget(SendTarget{ServerID: server.ID, RemoteDirectory: "/tmp"}); err == nil {
		t.Fatal("损坏记录被覆盖")
	}
	actual, err := os.ReadFile(path)
	if err != nil || string(actual) != string(corrupt) {
		t.Fatal("原记录未保留")
	}
}
