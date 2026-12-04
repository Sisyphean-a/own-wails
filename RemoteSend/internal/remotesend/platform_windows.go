package remotesend

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func baseName(p string) string { return filepath.Base(p) }
func UserSID() (string, error) {
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	if err != nil {
		return "", err
	}
	return user.User.Sid.String(), nil
}
func DataRoot() (string, error) {
	root, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	root = filepath.Join(root, "RemoteSend")
	if err = PrivateDir(root); err != nil {
		return "", err
	}
	return root, nil
}
func PrivateDir(p string) error {
	if err := os.MkdirAll(p, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("数据目录不是普通目录")
	}
	attr, err := windows.GetFileAttributes(windows.StringToUTF16Ptr(p))
	if err != nil {
		return err
	}
	if attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fmt.Errorf("数据目录不能为重解析点")
	}
	sid, err := UserSID()
	if err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + sid + ")")
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}
func AtomicWrite(p string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(p), ".write-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err = f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return windows.MoveFileEx(windows.StringToUTF16Ptr(tmp), windows.StringToUTF16Ptr(p), windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

// Rule: Windows 互斥量归线程所有，释放前必须固定当前 goroutine 的线程。
func TryLock(key string) (func(), error) {
	goruntime.LockOSThread()
	sid, err := UserSID()
	if err != nil {
		goruntime.UnlockOSThread()
		return nil, err
	}
	hash := sha256.Sum256([]byte(key))
	h, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr("Local\\RemoteSend."+sid+"."+hex.EncodeToString(hash[:])))
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		goruntime.UnlockOSThread()
		return nil, err
	}
	status, err := windows.WaitForSingleObject(h, 0)
	if err != nil || (status != windows.WAIT_OBJECT_0 && status != windows.WAIT_ABANDONED) {
		windows.CloseHandle(h)
		goruntime.UnlockOSThread()
		return nil, Failure("TARGET_BUSY", "另一个窗口正在处理此目标，请完成后重试")
	}
	return func() { windows.ReleaseMutex(h); windows.CloseHandle(h); goruntime.UnlockOSThread() }, nil
}
func LockWait(key string) (func(), error) {
	goruntime.LockOSThread()
	sid, err := UserSID()
	if err != nil {
		goruntime.UnlockOSThread()
		return nil, err
	}
	hash := sha256.Sum256([]byte(key))
	h, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr("Local\\RemoteSend."+sid+"."+hex.EncodeToString(hash[:])))
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		goruntime.UnlockOSThread()
		return nil, err
	}
	status, err := windows.WaitForSingleObject(h, 5000)
	if err != nil || (status != windows.WAIT_OBJECT_0 && status != windows.WAIT_ABANDONED) {
		windows.CloseHandle(h)
		goruntime.UnlockOSThread()
		return nil, Failure("STORAGE_BUSY", "本地存储正在使用，请稍后重试")
	}
	return func() { windows.ReleaseMutex(h); windows.CloseHandle(h); goruntime.UnlockOSThread() }, nil
}

type credential struct {
	Flags          uint32
	Type           uint32
	TargetName     *uint16
	Comment        *uint16
	LastWritten    windows.Filetime
	BlobSize       uint32
	Blob           *byte
	Persist        uint32
	AttributeCount uint32
	Attributes     uintptr
	TargetAlias    *uint16
	Username       *uint16
}

var advapi = windows.NewLazySystemDLL("advapi32.dll")
var credRead = advapi.NewProc("CredReadW")
var credWrite = advapi.NewProc("CredWriteW")
var credDelete = advapi.NewProc("CredDeleteW")
var credFree = advapi.NewProc("CredFree")

type Vault interface {
	Read(string) (string, bool, error)
	Write(string, string) error
	Delete(string) error
}
type WindowsVault struct{}

func (WindowsVault) Read(target string) (string, bool, error) {
	p, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return "", false, err
	}
	var c *credential
	r, _, e := credRead.Call(uintptr(unsafe.Pointer(p)), 1, 0, uintptr(unsafe.Pointer(&c)))
	if r == 0 {
		if errors.Is(e, windows.ERROR_NOT_FOUND) {
			return "", false, nil
		}
		return "", false, e
	}
	defer credFree.Call(uintptr(unsafe.Pointer(c)))
	return string(unsafe.Slice(c.Blob, c.BlobSize)), true, nil
}
func (WindowsVault) Write(target, value string) error {
	p, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	b := []byte(value)
	c := credential{Type: 1, TargetName: p, BlobSize: uint32(len(b)), Persist: 2}
	if len(b) > 0 {
		c.Blob = &b[0]
	}
	r, _, e := credWrite.Call(uintptr(unsafe.Pointer(&c)), 0)
	goruntime.KeepAlive(b)
	goruntime.KeepAlive(p)
	if r == 0 {
		return e
	}
	return nil
}
func (WindowsVault) Delete(target string) error {
	p, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	r, _, e := credDelete.Call(uintptr(unsafe.Pointer(p)), 1, 0)
	if r == 0 && !errors.Is(e, windows.ERROR_NOT_FOUND) {
		return e
	}
	return nil
}
func NativeError(message string) {
	title, _ := syscall.UTF16PtrFromString("发送到远程服务器")
	text, _ := syscall.UTF16PtrFromString(message)
	windows.NewLazySystemDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), 0x10)
}
