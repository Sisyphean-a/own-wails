package remotesend

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/windows"
)

type memoryVault struct {
	mu     sync.Mutex
	values map[string]string
}

func (v *memoryVault) Read(k string) (string, bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	s, ok := v.values[k]
	return s, ok, nil
}
func (v *memoryVault) Write(k, s string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.values[k] = s
	return nil
}
func (v *memoryVault) Delete(k string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.values, k)
	return nil
}
func testStore(t testing.TB) *Store {
	t.Helper()
	root := t.TempDir()
	if err := PrivateDir(root); err != nil {
		t.Fatal(err)
	}
	return NewStore(root, &memoryVault{values: map[string]string{}})
}
func testServer() Server {
	return Server{ID: NewID(), Name: "测试服务器", Host: "127.0.0.1", Port: 22, Username: "upload", AuthType: "password", Directories: []Directory{}}
}
func TestConfigKeepsSecretsOutOfJSONAndRollsBack(t *testing.T) {
	store := testStore(t)
	server := testServer()
	server.RememberSecret = true
	input := SaveInput{Settings: Settings{SchemaVersion: 1, Servers: []Server{server}}, Secrets: map[string]SecretChange{server.ID: {Operation: "set", Value: "old-secret"}}}
	saved, err := store.Save(input)
	if err != nil {
		t.Fatal(err)
	}
	if !saved.Servers[0].HasSavedSecret {
		t.Fatal("saved credential not reflected")
	}
	p := filepath.Join(store.Root, "config.json")
	before, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(before), "old-secret") || strings.Contains(string(before), "hasSavedSecret") {
		t.Fatal("secret or derived credential state persisted")
	}
	// Rule: 保持读取可用但禁止替换，验证凭据更新之后的真实文件写入失败。
	h, err := windows.CreateFile(windows.StringToUTF16Ptr(p), windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	input.Secrets[server.ID] = SecretChange{Operation: "set", Value: "new-secret"}
	_, err = store.Save(input)
	windows.CloseHandle(h)
	if err == nil {
		t.Fatal("expected atomic replacement failure")
	}
	value, _, _ := store.Vault.Read(secretKey(server))
	if value != "old-secret" {
		t.Fatal("credential not rolled back")
	}
	after, _ := os.ReadFile(p)
	if string(before) != string(after) {
		t.Fatal("old config changed after failure")
	}
}
func TestCorruptConfigAndForeignDefaultCannotBeSaved(t *testing.T) {
	store := testStore(t)
	p := filepath.Join(store.Root, "config.json")
	_ = os.WriteFile(p, []byte("broken"), 0600)
	_, err := store.Save(SaveInput{Settings: Settings{SchemaVersion: 1, Servers: []Server{}}})
	if err == nil {
		t.Fatal("corrupt config overwritten")
	}
	b, _ := os.ReadFile(p)
	if string(b) != "broken" {
		t.Fatal("corrupt input was lost")
	}
	server := testServer()
	id := NewID()
	server.DefaultDirectoryID = &id
	if Validate(Settings{SchemaVersion: 1, Servers: []Server{server}}, false) == nil {
		t.Fatal("foreign default accepted")
	}
}
func TestLaunchUnicodeSingleConsumptionAndHardlinkRejection(t *testing.T) {
	store := testStore(t)
	dir := filepath.Join(store.Root, "requests")
	if err := PrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "报告 with spaces.txt")
	_ = os.WriteFile(source, []byte("payload"), 0600)
	id := NewID()
	p := filepath.Join(dir, id+".json")
	b, _ := json.Marshal(request{Version: 1, RequestID: id, Files: []string{source, filepath.Join(t.TempDir(), "missing")}})
	_ = os.WriteFile(p, b, 0600)
	result, err := ParseLaunch([]string{"--send", "--request", p}, store.Root)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 2 || result.Files[0].LocalPath != source || result.Files[1].State != "failed" {
		t.Fatal("selection dropped or changed")
	}
	if _, err = ParseLaunch([]string{"--send", "--request", p}, store.Root); err == nil {
		t.Fatal("request consumed twice")
	}
	if _, err = ParseLaunch([]string{"--send", "--request", source}, store.Root); err == nil {
		t.Fatal("external request path accepted")
	}
	linked := filepath.Join(dir, NewID()+".json")
	if err = os.Link(source, linked); err != nil {
		t.Fatal(err)
	}
	if _, err = ParseLaunch([]string{"--send", "--request", linked}, store.Root); err == nil {
		t.Fatal("hard-linked request accepted")
	}
	after, _ := os.ReadFile(source)
	if string(after) != "payload" {
		t.Fatal("hard-link source changed")
	}
}
func TestTargetLockIsExclusiveAcrossThreads(t *testing.T) {
	key := "test:" + NewID()
	unlock, err := TryLock(key)
	if err != nil {
		t.Fatal(err)
	}
	ch := make(chan error, 1)
	go func() {
		release, e := TryLock(key)
		if e == nil {
			release()
		}
		ch <- e
	}()
	if err = <-ch; err == nil {
		unlock()
		t.Fatal("second writer acquired target")
	}
	unlock()
	release, err := TryLock(key)
	if err != nil {
		t.Fatal(err)
	}
	release()
}
func TestCancelChallengeRejectsStaleAnswerAndUnblocksExit(t *testing.T) {
	e := NewEngine(testStore(t), nil)
	server := testServer()
	_, err := e.begin("upload", server, "/upload", []File{{ID: NewID(), State: "pending"}}, func(ctx context.Context) error {
		_, err := e.ask(ctx, "file_conflict", "确认", "", nil, nil)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	var s Snapshot
	for time.Now().Before(deadline) {
		s, _ = e.Snapshot("")
		if s.Challenge != nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if s.Challenge == nil {
		t.Fatal("challenge not reached")
	}
	if e.Resolve(Answer{OperationID: s.OperationID, ChallengeID: NewID(), Decision: "overwrite"}) == nil {
		t.Fatal("stale answer accepted")
	}
	e.CancelWait()
	s, _ = e.Snapshot("")
	if s.State != "cancelled" || s.Files[0].State != "cancelled" {
		t.Fatalf("incorrect cancellation: %+v", s)
	}
}

type sshFixture struct {
	address       string
	signer        atomic.Value
	clientPrivate ed25519.PrivateKey
	password      string
	active        atomic.Int64
	total         atomic.Int64
	streamWrap    atomic.Value
	stopListening func()
	disconnect    func()
}

func newSSHFixture(t testing.TB) *sshFixture {
	t.Helper()
	_, host, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(host)
	if err != nil {
		t.Fatal(err)
	}
	_, client, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientSigner, err := ssh.NewSignerFromKey(client)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fixture := &sshFixture{address: ln.Addr().String(), clientPrivate: client, password: "integration-secret"}
	fixture.signer.Store(signer)
	fixture.stopListening = func() { ln.Close() }
	var mu sync.Mutex
	connections := map[net.Conn]bool{}
	fixture.disconnect = func() {
		mu.Lock()
		defer mu.Unlock()
		for conn := range connections {
			conn.Close()
		}
	}
	var workers sync.WaitGroup
	accepted := make(chan struct{})
	go func() {
		defer close(accepted)
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			connections[raw] = true
			fixture.active.Add(1)
			fixture.total.Add(1)
			mu.Unlock()
			workers.Add(1)
			go func() {
				defer workers.Done()
				defer raw.Close()
				defer func() { mu.Lock(); delete(connections, raw); fixture.active.Add(-1); mu.Unlock() }()
				cfg := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
					if string(password) != fixture.password {
						return nil, errors.New("invalid credential")
					}
					return nil, nil
				}, PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
					if string(key.Marshal()) != string(clientSigner.PublicKey().Marshal()) {
						return nil, errors.New("invalid key")
					}
					return nil, nil
				}}
				cfg.AddHostKey(fixture.signer.Load().(ssh.Signer))
				server, channels, requests, err := ssh.NewServerConn(raw, cfg)
				if err != nil {
					return
				}
				defer server.Close()
				go ssh.DiscardRequests(requests)
				for channel := range channels {
					if channel.ChannelType() != "session" {
						_ = channel.Reject(ssh.UnknownChannelType, "session required")
						continue
					}
					stream, reqs, err := channel.Accept()
					if err != nil {
						return
					}
					workers.Add(1)
					go func() {
						defer workers.Done()
						defer stream.Close()
						for req := range reqs {
							var subsystem struct{ Name string }
							_ = ssh.Unmarshal(req.Payload, &subsystem)
							if req.Type != "subsystem" || subsystem.Name != "sftp" {
								_ = req.Reply(false, nil)
								continue
							}
							_ = req.Reply(true, nil)
							endpoint := io.ReadWriteCloser(stream)
							if wrap := fixture.streamWrap.Load(); wrap != nil {
								endpoint = wrap.(func(io.ReadWriteCloser) io.ReadWriteCloser)(endpoint)
							}
							sf, err := sftp.NewServer(endpoint)
							if err != nil {
								return
							}
							defer sf.Close()
							_ = sf.Serve()
							return
						}
					}()
				}
			}()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		<-accepted
		mu.Lock()
		for c := range connections {
			c.Close()
		}
		mu.Unlock()
		workers.Wait()
	})
	return fixture
}
func (f *sshFixture) server() Server {
	s := testServer()
	host, port, _ := net.SplitHostPort(f.address)
	s.Host = host
	s.Port, _ = strconv.Atoi(port)
	s.RememberSecret = true
	return s
}
func waitOperation(t testing.TB, e *Engine, events <-chan Snapshot, decision func(Snapshot) Answer) Snapshot {
	t.Helper()
	timeout := time.NewTimer(20 * time.Second)
	defer timeout.Stop()
	var answered string
	for {
		select {
		case s := <-events:
			if s.Challenge != nil && s.Challenge.ID != answered {
				answered = s.Challenge.ID
				answer := decision(s)
				answer.OperationID = s.OperationID
				answer.ChallengeID = s.Challenge.ID
				if err := e.Resolve(answer); err != nil {
					t.Fatal(err)
				}
			}
			if Terminal(s.State) {
				return s
			}
		case <-timeout.C:
			e.CancelWait()
			t.Fatal("operation did not finish")
			return Snapshot{}
		}
	}
}
func TestRealSFTPPartialFailureConflictAndHostTrust(t *testing.T) {
	fixture := newSSHFixture(t)
	store := testStore(t)
	server := fixture.server()
	_ = store.Vault.Write(secretKey(server), fixture.password)
	remote := t.TempDir()
	local := t.TempDir()
	source := filepath.Join(local, "报告.txt")
	last := filepath.Join(local, "last.txt")
	_ = os.WriteFile(source, []byte("new content"), 0600)
	_ = os.WriteFile(last, []byte("last content"), 0600)
	_ = os.WriteFile(filepath.Join(remote, "报告.txt"), []byte("old content"), 0600)
	events := make(chan Snapshot, 128)
	e := NewEngine(store, func(s Snapshot) { events <- s })
	defer e.CancelWait()
	_, err := e.Start(server, filepath.ToSlash(remote), []File{MakeFile(source), MakeFile(filepath.Join(local, "missing")), MakeFile(last)}, false)
	if err != nil {
		t.Fatal(err)
	}
	result := waitOperation(t, e, events, func(s Snapshot) Answer {
		if s.Challenge.Kind == "host_trust" {
			return Answer{Decision: "accept"}
		}
		if s.Challenge.Kind == "file_conflict" {
			return Answer{Decision: "skip"}
		}
		t.Fatalf("unexpected challenge %+v", s.Challenge)
		return Answer{}
	})
	if result.State != "completed" || result.Files[0].State != "skipped" || result.Files[1].State != "failed" || result.Files[2].State != "success" {
		t.Fatalf("wrong partial result %+v", result)
	}
	b, _ := os.ReadFile(filepath.Join(remote, "报告.txt"))
	if string(b) != "old content" {
		t.Fatal("skip overwrote destination")
	}
	b, _ = os.ReadFile(filepath.Join(remote, "last.txt"))
	if string(b) != "last content" {
		t.Fatal("remaining file did not upload")
	}
	if err := os.WriteFile(filepath.Join(local, "missing"), []byte("retried content"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remote, "last.txt"), []byte("external change"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Retry(server); err != nil {
		t.Fatal(err)
	}
	result = waitOperation(t, e, events, func(s Snapshot) Answer { t.Fatal("retry should only send the formerly missing file"); return Answer{} })
	if result.Files[0].State != "skipped" || result.Files[1].State != "success" || result.Files[2].State != "success" {
		t.Fatalf("retry lost original results: %+v", result)
	}
	b, _ = os.ReadFile(filepath.Join(remote, "last.txt"))
	if string(b) != "external change" {
		t.Fatal("retry resent an already successful file")
	}
	_, err = e.Start(server, filepath.ToSlash(remote), []File{MakeFile(source)}, false)
	if err != nil {
		t.Fatal(err)
	}
	result = waitOperation(t, e, events, func(s Snapshot) Answer {
		if s.Challenge.Kind != "file_conflict" {
			t.Fatalf("trusted host unexpectedly asked again: %+v", s.Challenge)
		}
		return Answer{Decision: "overwrite"}
	})
	if result.Files[0].State != "success" {
		t.Fatalf("overwrite failed %+v", result)
	}
	b, _ = os.ReadFile(filepath.Join(remote, "报告.txt"))
	if string(b) != "new content" {
		t.Fatal("safe replacement did not commit")
	}
	entries, _ := os.ReadDir(remote)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".remotesend-") {
			t.Fatal("temporary upload left after completion")
		}
	}
	before, _ := os.ReadFile(e.trustPath())
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	replacement, _ := ssh.NewSignerFromKey(key)
	fixture.signer.Store(replacement)
	_, err = e.Test(TestInput{Server: server})
	if err != nil {
		t.Fatal(err)
	}
	result = waitOperation(t, e, events, func(s Snapshot) Answer { t.Fatal("changed host must not ask to trust automatically"); return Answer{} })
	if result.State != "failed" || result.Error == nil || result.Error.Code != "HOST_KEY_CHANGED" {
		t.Fatalf("changed host accepted %+v", result)
	}
	after, _ := os.ReadFile(e.trustPath())
	if string(before) != string(after) {
		t.Fatal("host trust silently changed")
	}
	fingerprints := result.Error.Details
	if _, err := e.Update(server, TrustUpdate{ServerID: server.ID, OldFingerprint: "SHA256:wrong", NewFingerprint: fingerprints["newFingerprint"]}); err != nil {
		t.Fatal(err)
	}
	result = waitOperation(t, e, events, func(s Snapshot) Answer {
		t.Fatal("trust update must not silently ask another approval")
		return Answer{}
	})
	if result.State != "failed" {
		t.Fatal("stale trust update accepted")
	}
	after, _ = os.ReadFile(e.trustPath())
	if string(before) != string(after) {
		t.Fatal("stale trust update changed records")
	}
	if _, err := e.Update(server, TrustUpdate{ServerID: server.ID, OldFingerprint: fingerprints["oldFingerprint"], NewFingerprint: fingerprints["newFingerprint"]}); err != nil {
		t.Fatal(err)
	}
	result = waitOperation(t, e, events, func(s Snapshot) Answer { t.Fatal("unexpected challenge during confirmed update"); return Answer{} })
	if result.State != "completed" {
		t.Fatalf("confirmed trust update failed: %+v", result)
	}
	if _, err := e.Test(TestInput{Server: server}); err != nil {
		t.Fatal(err)
	}
	result = waitOperation(t, e, events, func(s Snapshot) Answer { t.Fatal("confirmed host not remembered"); return Answer{} })
	if result.State != "completed" {
		t.Fatalf("updated host cannot connect: %+v", result)
	}
}
func TestEncryptedPrivateKeyOverRealSSH(t *testing.T) {
	fixture := newSSHFixture(t)
	store := testStore(t)
	server := fixture.server()
	server.AuthType = "privateKey"
	server.RememberSecret = false
	block, err := ssh.MarshalPrivateKeyWithPassphrase(fixture.clientPrivate, "test", []byte("unlock-secret"))
	if err != nil {
		t.Fatal(err)
	}
	server.PrivateKeyPath = filepath.Join(t.TempDir(), "id_ed25519")
	_ = os.WriteFile(server.PrivateKeyPath, pem.EncodeToMemory(block), 0600)
	events := make(chan Snapshot, 64)
	e := NewEngine(store, func(s Snapshot) { events <- s })
	defer e.CancelWait()
	if _, err = e.Test(TestInput{Server: server}); err != nil {
		t.Fatal(err)
	}
	result := waitOperation(t, e, events, func(s Snapshot) Answer {
		if s.Challenge.Kind == "secret_input" {
			return Answer{Decision: "provide", Secret: "unlock-secret"}
		}
		return Answer{Decision: "accept"}
	})
	if result.State != "completed" {
		t.Fatalf("private key auth failed %+v", result)
	}
	serialized, _ := json.Marshal(result)
	if strings.Contains(string(serialized), "unlock-secret") {
		t.Fatal("secret leaked in task result")
	}
}
func TestUnreadableSelectionDoesNotConnectOrRequestCredentials(t *testing.T) {
	events := make(chan Snapshot, 16)
	e := NewEngine(testStore(t), func(s Snapshot) { events <- s })
	defer e.CancelWait()
	if _, err := e.Start(testServer(), "/upload", []File{MakeFile(filepath.Join(t.TempDir(), "missing"))}, false); err != nil {
		t.Fatal(err)
	}
	result := waitOperation(t, e, events, func(s Snapshot) Answer { t.Fatal("invalid selection requested credentials"); return Answer{} })
	if result.State != "completed" || result.Files[0].State != "failed" {
		t.Fatalf("invalid file result lost: %+v", result)
	}
}
func TestCancelStalledHandshakeHasBoundedExit(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := ln.Accept()
		if err == nil {
			accepted <- c
		}
	}()
	store := testStore(t)
	server := testServer()
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	server.Host = host
	server.Port, _ = strconv.Atoi(port)
	secret := "not-persisted"
	e := NewEngine(store, nil)
	if _, err = e.Test(TestInput{Server: server, Secret: &secret}); err != nil {
		t.Fatal(err)
	}
	select {
	case c := <-accepted:
		defer c.Close()
	case <-time.After(time.Second):
		e.CancelWait()
		t.Fatal("not connected")
	}
	start := time.Now()
	e.CancelWait()
	if time.Since(start) > 7*time.Second {
		t.Fatal("cancel exceeded cleanup deadline")
	}
	s, _ := e.Snapshot("")
	if s.State != "cancelled" {
		t.Fatalf("wrong state %s", s.State)
	}
}
