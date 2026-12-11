package integration

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"

	core "github.com/xiakn/remotesend/internal/remotesend"
)

//go:embed payload runtime.ps1 signature.ps1 trust.ps1 classic.ps1 versions.ps1
var resources embed.FS

type Bundle struct {
	Version               string            `json:"version"`
	Architecture          string            `json:"architecture"`
	CertificateThumbprint string            `json:"certificateThumbprint"`
	Hashes                map[string]string `json:"hashes"`
}
type CleanupIssue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

type Status struct {
	State                 string         `json:"state"`
	Message               string         `json:"message"`
	Version               string         `json:"version"`
	InstalledVersion      string         `json:"installedVersion"`
	Directory             string         `json:"directory"`
	CertificateThumbprint string         `json:"certificateThumbprint"`
	CanInstall            bool           `json:"canInstall"`
	CanRemove             bool           `json:"canRemove"`
	VersionCount          int            `json:"versionCount"`
	OldVersionCount       int            `json:"oldVersionCount"`
	CleanupBytes          string         `json:"cleanupBytes"`
	CanCleanup            bool           `json:"canCleanup"`
	CleanupIssues         []CleanupIssue `json:"cleanupIssues"`
}
type Service struct {
	root    string
	mu      sync.Mutex
	busy    bool
	closing bool
	callMu  sync.Mutex
	done    chan struct{}
	emit    func(Status)
}

func New(root string, emit func(Status)) *Service { return &Service{root: root, emit: emit} }
func (s *Service) Busy() bool                     { s.mu.Lock(); defer s.mu.Unlock(); return s.busy }
func (s *Service) Wait() {
	s.mu.Lock()
	s.closing = true
	done := s.done
	s.mu.Unlock()
	if done != nil {
		<-done
	}
	// Rule: 退出也等待只读检测，不留下 PowerShell 子进程。
	s.callMu.Lock()
	s.callMu.Unlock()
}
func readBundle(files fs.FS) (Bundle, error) {
	var bundle Bundle
	data, err := fs.ReadFile(files, "payload/bundle.json")
	if err != nil {
		return bundle, fmt.Errorf("此构建未包含菜单集成载荷，请使用单文件发行版")
	}
	if err = json.Unmarshal(data, &bundle); err != nil {
		return bundle, fmt.Errorf("菜单集成元数据损坏")
	}
	if bundle.Version == "" || bundle.CertificateThumbprint == "" || len(bundle.Hashes) != 3 {
		return bundle, fmt.Errorf("菜单集成元数据不完整")
	}
	for _, name := range []string{"RemoteSendShell.dll", "RemoteSend.Identity.msix", "publisher.cer"} {
		data, err = fs.ReadFile(files, "payload/"+name)
		if err != nil {
			return bundle, fmt.Errorf("集成载荷缺失：%s", name)
		}
		digest := sha256.Sum256(data)
		if hex.EncodeToString(digest[:]) != bundle.Hashes[name] {
			return bundle, fmt.Errorf("集成载荷校验失败：%s", name)
		}
	}
	return bundle, nil
}
func (s *Service) prepare() (string, Bundle, error) {
	bundle, err := readBundle(resources)
	if err != nil {
		return "", bundle, err
	}
	if (runtime.GOARCH == "amd64" && bundle.Architecture != "x64") || (runtime.GOARCH == "arm64" && bundle.Architecture != "arm64") {
		return "", bundle, fmt.Errorf("集成资源架构与程序不一致")
	}
	data, _ := resources.ReadFile("payload/bundle.json")
	scripts := []string{"runtime.ps1", "signature.ps1", "trust.ps1", "classic.ps1", "versions.ps1"}
	for _, name := range scripts {
		script, _ := resources.ReadFile(name)
		data = append(data, script...)
	}
	digest := sha256.Sum256(data)
	parent := filepath.Join(s.root, "integration")
	if err = core.PrivateDir(parent); err != nil {
		return "", bundle, err
	}
	directory := filepath.Join(parent, hex.EncodeToString(digest[:]))
	if err = core.PrivateDir(directory); err != nil {
		return "", bundle, err
	}
	for _, name := range append(scripts, "bundle.json", "RemoteSendShell.dll", "RemoteSend.Identity.msix", "publisher.cer") {
		source := "payload/" + name
		if filepath.Ext(name) == ".ps1" {
			source = name
		}
		bytes, err := resources.ReadFile(source)
		if err != nil {
			return "", bundle, err
		}
		// Rule: 每次调用重建私有脚本，不能信任缓存中可被其他进程修改的脚本。
		if err = core.AtomicWrite(filepath.Join(directory, name), bytes); err != nil {
			return "", bundle, err
		}
	}
	return directory, bundle, nil
}
func (s *Service) call(action string) (Status, error) {
	s.callMu.Lock()
	defer s.callMu.Unlock()
	s.mu.Lock()
	closing := s.closing
	s.mu.Unlock()
	if closing {
		return Status{}, fmt.Errorf("窗口正在退出，菜单检测已停止")
	}
	directory, bundle, err := s.prepare()
	if err != nil {
		return Status{State: "unavailable", Message: err.Error()}, err
	}
	executable, err := os.Executable()
	if err != nil {
		return Status{}, err
	}
	timeout := 30 * time.Second
	if action != "Status" {
		timeout = 3 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	program := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, program, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", filepath.Join(directory, "runtime.ps1"), "-Action", action, "-PayloadDirectory", directory, "-SourceExecutable", executable, "-OwnerProcessID", fmt.Sprint(os.Getpid()))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	output, err := cmd.CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			return Status{}, fmt.Errorf("菜单集成操作超时，请检查系统注册状态后刷新；不自动重试")
		}
		return Status{}, fmt.Errorf("菜单集成失败：%s", string(output))
	}
	var status Status
	if err = json.Unmarshal(output, &status); err != nil {
		return status, fmt.Errorf("菜单检测响应无效：%s", string(output))
	}
	status.Version = bundle.Version
	status.CertificateThumbprint = bundle.CertificateThumbprint
	return status, nil
}
func (s *Service) Status() (Status, error) {
	if s.Busy() {
		return Status{State: "working", Message: "正在处理右键菜单集成"}, nil
	}
	status, err := s.call("Status")
	if status.State == "unavailable" {
		return status, nil
	}
	return status, err
}
func (s *Service) Start(action string) error {
	if action != "Install" && action != "Remove" && action != "Cleanup" {
		return fmt.Errorf("不支持的集成操作")
	}
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return fmt.Errorf("窗口正在退出")
	}
	if s.busy {
		s.mu.Unlock()
		return fmt.Errorf("菜单集成操作正在进行")
	}
	s.busy = true
	s.done = make(chan struct{})
	done := s.done
	s.mu.Unlock()
	go func() {
		status, err := s.call(action)
		if err != nil {
			status = Status{State: "error", Message: err.Error()}
		}
		s.mu.Lock()
		s.busy = false
		s.mu.Unlock()
		if s.emit != nil {
			s.emit(status)
		}
		close(done)
	}()
	return nil
}
