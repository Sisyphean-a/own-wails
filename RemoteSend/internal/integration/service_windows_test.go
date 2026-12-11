package integration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func bundleFixture(t *testing.T) fstest.MapFS {
	t.Helper()
	files := fstest.MapFS{}
	bundle := Bundle{Version: "0.1.0.1", Architecture: "x64", CertificateThumbprint: strings.Repeat("A", 40), Hashes: map[string]string{}}
	for _, name := range []string{"RemoteSendShell.dll", "RemoteSend.Identity.msix", "publisher.cer"} {
		content := []byte("fixture:" + name)
		files["payload/"+name] = &fstest.MapFile{Data: content}
		sum := sha256.Sum256(content)
		bundle.Hashes[name] = hex.EncodeToString(sum[:])
	}
	content, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}
	files["payload/bundle.json"] = &fstest.MapFile{Data: content}
	return files
}
func TestEmbeddedBundleRejectsMissingAndChangedArtifacts(t *testing.T) {
	files := bundleFixture(t)
	bundle, err := readBundle(files)
	if err != nil || bundle.Version != "0.1.0.1" {
		t.Fatalf("valid bundle rejected: %v", err)
	}
	for _, name := range []string{"RemoteSendShell.dll", "RemoteSend.Identity.msix", "publisher.cer"} {
		t.Run(name, func(t *testing.T) {
			missing := bundleFixture(t)
			delete(missing, "payload/"+name)
			if _, err := readBundle(missing); err == nil {
				t.Fatal("missing integration artifact accepted")
			}
			changed := bundleFixture(t)
			changed["payload/"+name] = &fstest.MapFile{Data: []byte("tampered")}
			if _, err := readBundle(changed); err == nil {
				t.Fatal("changed integration artifact accepted")
			}
		})
	}
	if _, err := readBundle(fstest.MapFS{}); err == nil {
		t.Fatal("source build pretended to have portable assets")
	}
}
func TestClosedIntegrationServiceCannotStartSystemMutation(t *testing.T) {
	service := New(t.TempDir(), nil)
	service.Wait()
	for _, action := range []string{"Install", "Remove", "Cleanup"} {
		if err := service.Start(action); err == nil {
			t.Fatalf("shutdown accepted %s", action)
		}
	}
	if service.Busy() {
		t.Fatal("rejected install remained busy")
	}
}

func TestVersionDetectionCleanupAndDeploymentRollback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	program := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, program, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", "versions_test.ps1")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("version lifecycle: %v\n%s", err, output)
	}
}
