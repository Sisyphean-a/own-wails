package remotesend

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testPass = "test migration passphrase"

func saveForTransfer(t *testing.T, s *Store, v Server, password string) {
	t.Helper()
	in := SaveInput{Settings: Settings{1, []Server{v}}}
	if password != "" {
		in.Settings.Servers[0].RememberSecret = true
		in.Secrets = map[string]SecretChange{v.ID: {"set", password}}
	}
	if _, e := s.Save(in); e != nil {
		t.Fatal(e)
	}
}
func verifySecret(t *testing.T, s *Store, v Server, want string) {
	t.Helper()
	got, ok, e := s.Secret(v)
	if e != nil || !ok || got != want {
		t.Fatal("凭据不匹配", e)
	}
}
func TestEncryptedTransferAndUndo(t *testing.T) {
	a, b := testStore(t), testStore(t)
	v := testServer()
	saveForTransfer(t, a, v, "private-value")
	data, e := a.Export([]string{v.ID}, testPass, false, false)
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(data, []byte(v.Host)) || bytes.Contains(data, []byte("private-value")) {
		t.Fatal("明文泄漏")
	}
	if _, e = b.PlanFile(data, "wrong passphrase"); e == nil {
		t.Fatal("错误口令")
	}
	bad := bytes.Clone(data)
	bad[80] ^= 1
	if _, e = b.PlanFile(bad, testPass); e == nil {
		t.Fatal("接受篡改")
	}
	plan, e := b.PlanFile(data, testPass)
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(plan.Preview())
	if bytes.Contains(raw, []byte("private-value")) {
		t.Fatal("预览泄漏")
	}
	got, e := b.Apply(t.Context(), plan, nil)
	if e != nil {
		t.Fatal(e)
	}
	local := got.Servers[0]
	if local.ID == v.ID {
		t.Fatal("继承了凭据键")
	}
	verifySecret(t, b, local, "private-value")
	plan, e = b.PlanFile(data, testPass)
	if e != nil || plan.Preview()[0].Kind != "same" {
		t.Fatal("重复导入", e)
	}
	got, e = b.Apply(t.Context(), plan, nil)
	if e != nil || len(got.Servers) != 1 {
		t.Fatal(got, e)
	}
	v.Name = "修改后"
	plain, _ := plainExport(Settings{1, []Server{v}})
	plan, e = b.PlanFile(plain, "")
	if e != nil {
		t.Fatal(e)
	}
	got, e = b.Apply(t.Context(), plan, nil)
	if e != nil || got.Servers[0].Name != v.Name {
		t.Fatal(got, e)
	}
	verifySecret(t, b, got.Servers[0], "private-value")
	plan, e = b.PlanRestore()
	if e != nil {
		t.Fatal(e)
	}
	got, e = b.Apply(t.Context(), plan, nil)
	if e != nil || got.Servers[0].Name != local.Name {
		t.Fatal(got, e)
	}
	verifySecret(t, b, got.Servers[0], "private-value")
	v.Host = "another.test"
	plain, _ = plainExport(Settings{1, []Server{v}})
	plan, e = b.PlanFile(plain, "")
	if e != nil || plan.Preview()[0].Kind != "conflict" {
		t.Fatal(e)
	}
	got, e = b.Apply(t.Context(), plan, map[string]string{v.ID: "remote"})
	if e != nil || got.Servers[0].HasSavedSecret {
		t.Fatal("目标变更仍继承凭据", e)
	}
}
func TestTransferSelectedPrivateKeys(t *testing.T) {
	a, b := testStore(t), testStore(t)
	_, key, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	data := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	path := filepath.Join(t.TempDir(), "private")
	if e = os.WriteFile(path, data, 0600); e != nil {
		t.Fatal(e)
	}
	v := testServer()
	v.AuthType = "privateKey"
	v.PrivateKeyPath = path
	other := v
	other.ID = NewID()
	if _, e = a.Save(SaveInput{Settings: Settings{1, []Server{v, other, testServer()}}}); e != nil {
		t.Fatal(e)
	}
	raw, e := a.Export([]string{v.ID, other.ID}, testPass, false, true)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(path); e != nil {
		t.Fatal(e)
	}
	p, e := b.PlanFile(raw, testPass)
	if e != nil {
		t.Fatal(e)
	}
	got, e := b.Apply(t.Context(), p, nil)
	if e != nil || len(got.Servers) != 2 {
		t.Fatal(got, e)
	}
	restored := got.Servers[0].PrivateKeyPath
	if restored == path || restored != got.Servers[1].PrivateKeyPath {
		t.Fatal("私钥未去重恢复")
	}
	content, e := os.ReadFile(restored)
	if e != nil || !bytes.Equal(content, data) {
		t.Fatal("私钥内容变化", e)
	}
}

type memoryRemote struct{ data string }

func (r *memoryRemote) Read(context.Context) (string, error) { return r.data, nil }
func (r *memoryRemote) Replace(_ context.Context, old, next string) error {
	if r.data != old {
		return errors.New("远端变化")
	}
	r.data = next
	return nil
}
func TestSyncTwoDevices(t *testing.T) {
	a, b := testStore(t), testStore(t)
	file := &memoryRemote{}
	v := testServer()
	saveForTransfer(t, a, v, "first")
	plan := func(s *Store) *Transfer {
		t.Helper()
		p, e := s.PlanSync(t.Context(), file, "test", testPass, false)
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	apply := func(s *Store, p *Transfer, choice string) Settings {
		t.Helper()
		st, e := s.Apply(t.Context(), p, map[string]string{v.ID: choice})
		if e != nil {
			t.Fatal(e)
		}
		return st
	}
	apply(a, plan(a), "")
	if strings.Contains(file.data, v.Host) {
		t.Fatal("云端泄漏")
	}
	vb := apply(b, plan(b), "").Servers[0]
	verifySecret(t, b, vb, "first")
	first := file.data
	apply(a, plan(a), "")
	if file.data != first {
		t.Fatal("无变化时重写云端")
	}
	saveForTransfer(t, a, v, "second")
	vb.Directories = []Directory{{NewID(), "目录", "/dir"}}
	saveForTransfer(t, b, vb, "")
	stale := plan(b)
	apply(a, plan(a), "")
	if _, e := b.Apply(t.Context(), stale, nil); e == nil {
		t.Fatal("过期云端预览未被拒绝")
	}
	p := plan(b)
	if p.Preview()[0].Kind != "merge" {
		t.Fatal(p.Preview())
	}
	vb = apply(b, p, "").Servers[0]
	verifySecret(t, b, vb, "second")
	v = apply(a, plan(a), "").Servers[0]
	if len(v.Directories) != 1 {
		t.Fatal("目录合并丢失")
	}
	v.Name = "A"
	vb.Name = "B"
	saveForTransfer(t, a, v, "")
	saveForTransfer(t, b, vb, "")
	apply(a, plan(a), "")
	p = plan(b)
	if p.AutoAllowed() || p.Preview()[0].Kind != "conflict" {
		t.Fatal("冲突未阻止自动同步")
	}
	apply(b, p, "remote")
	if _, e := a.Save(SaveInput{Settings: Settings{1, []Server{}}}); e != nil {
		t.Fatal(e)
	}
	p = plan(a)
	if p.AutoAllowed() {
		t.Fatal("自动传播删除")
	}
	apply(a, p, "local")
	p = plan(b)
	if p.Preview()[0].Kind != "delete" {
		t.Fatal(p.Preview())
	}
	if len(apply(b, p, "remote").Servers) != 0 {
		t.Fatal("删除未同步")
	}
}
