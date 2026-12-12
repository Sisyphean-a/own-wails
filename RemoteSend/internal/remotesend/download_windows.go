package remotesend

import (
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

type downloadDirectory struct {
	handle windows.Handle
	path   string
}
type downloadTemporary struct {
	directory *downloadDirectory
	file      *os.File
	path      string
	committed bool
}

func openDownloadDirectory(p string) (*downloadDirectory, error) {
	ptr, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return nil, err
	}
	// Guarantee: 固定当前目录句柄，禁止目录在下载期间被删除或改向；相对子项不跟随重解析点。
	h, err := windows.CreateFile(ptr, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, Failure("LOCAL_PATH_FAILED", "接收目录不可读取或被其他程序占用")
	}
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &info); err != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		windows.CloseHandle(h)
		return nil, Failure("LOCAL_PATH_FAILED", "接收目录必须为普通目录，不能为链接")
	}
	return &downloadDirectory{h, p}, nil
}
func (d *downloadDirectory) Close() { windows.CloseHandle(d.handle) }
func (d *downloadDirectory) open(name string, access, disposition uint32) (windows.Handle, error) {
	n, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return 0, err
	}
	a := windows.OBJECT_ATTRIBUTES{RootDirectory: d.handle, ObjectName: n, Attributes: windows.OBJ_CASE_INSENSITIVE}
	a.Length = uint32(unsafe.Sizeof(a))
	var h windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&h, access|windows.SYNCHRONIZE, &a, &status, nil, windows.FILE_ATTRIBUTE_NORMAL, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, disposition, windows.FILE_SYNCHRONOUS_IO_NONALERT|windows.FILE_OPEN_REPARSE_POINT, 0, 0)
	return h, err
}
func (d *downloadDirectory) target(name string) (bool, error) {
	h, err := d.open(name, windows.FILE_READ_ATTRIBUTES, windows.FILE_OPEN)
	if errors.Is(err, windows.STATUS_OBJECT_NAME_NOT_FOUND) {
		return false, nil
	}
	if err != nil {
		return false, localCommitError(err)
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &info); err != nil {
		return false, err
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0 {
		return false, Failure("LOCAL_PATH_FAILED", "本地同名目标是目录或链接，不允许覆盖")
	}
	return true, nil
}
func (d *downloadDirectory) checkWritableTarget(name string) error {
	h, err := d.open(name, windows.FILE_READ_ATTRIBUTES, windows.FILE_OPEN)
	if errors.Is(err, windows.STATUS_OBJECT_NAME_NOT_FOUND) {
		return nil
	}
	if err != nil {
		return localCommitError(err)
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &info); err != nil {
		return err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_READONLY != 0 {
		return Failure("LOCAL_READ_ONLY", "本机同名文件只读。请取消只读后重试，或另存副本。")
	}
	return nil
}
func localCommitError(err error) error {
	if errors.Is(err, windows.STATUS_ACCESS_DENIED) || errors.Is(err, windows.STATUS_SHARING_VIOLATION) || errors.Is(err, windows.STATUS_CANNOT_DELETE) {
		return Failure("LOCAL_COMMIT_FAILED", "Windows 拒绝保存。请关闭占用文件的程序、检查目录写入权限后重试，或另存副本。")
	}
	return Failure("LOCAL_COMMIT_FAILED", "未能提交本地文件，未预先删除原文件："+err.Error())
}

func (d *downloadDirectory) create() (*downloadTemporary, error) {
	name := ".remotesend-" + NewID() + ".part"
	h, err := d.open(name, windows.GENERIC_WRITE|windows.DELETE, windows.FILE_CREATE)
	if err != nil {
		return nil, Failure("LOCAL_CREATE_FAILED", "无法在接收目录创建临时文件，请检查目录写入权限和磁盘空间："+err.Error())
	}
	p := filepath.Join(d.path, name)
	return &downloadTemporary{directory: d, file: os.NewFile(uintptr(h), p), path: p}, nil
}
func (t *downloadTemporary) commit(name string, replace bool) error {
	n, err := windows.UTF16FromString(name)
	if err != nil {
		return err
	}
	type renameInfo struct {
		Replace uint32
		Root    windows.Handle
		Length  uint32
		Name    [1]uint16
	}
	offset := unsafe.Offsetof(renameInfo{}.Name)
	buf := make([]byte, int(offset)+len(n)*2)
	info := (*renameInfo)(unsafe.Pointer(&buf[0]))
	if replace {
		info.Replace = 1
	}
	info.Root = t.directory.handle
	info.Length = uint32((len(n) - 1) * 2)
	copy(unsafe.Slice((*uint16)(unsafe.Pointer(&buf[offset])), len(n)), n)
	var status windows.IO_STATUS_BLOCK
	if err = windows.NtSetInformationFile(windows.Handle(t.file.Fd()), &status, &buf[0], uint32(len(buf)), windows.FileRenameInformation); err != nil {
		return localCommitError(err)
	}
	t.committed = true
	return t.file.Close()
}
func (t *downloadTemporary) cleanup() error {
	if t.committed {
		return nil
	}
	var status windows.IO_STATUS_BLOCK
	remove := byte(1)
	err := windows.NtSetInformationFile(windows.Handle(t.file.Fd()), &status, &remove, 1, windows.FileDispositionInformation)
	closeErr := t.file.Close()
	if err != nil {
		return err
	}
	return closeErr
}
