package winproc

import (
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// PID 在进程不存在时返回 0，枚举失败或目标不唯一时返回错误。
func PID(name string) (uint32, error) {
	h, e := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if e != nil {
		return 0, e
	}
	defer windows.CloseHandle(h)
	var p windows.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	var pid uint32
	for e = windows.Process32First(h, &p); e == nil; e = windows.Process32Next(h, &p) {
		if strings.EqualFold(windows.UTF16ToString(p.ExeFile[:]), name) {
			if pid != 0 {
				return 0, fmt.Errorf("有多个 %s 进程", name)
			}
			pid = p.ProcessID
		}
	}
	if e != windows.ERROR_NO_MORE_FILES {
		return 0, e
	}
	return pid, nil
}
