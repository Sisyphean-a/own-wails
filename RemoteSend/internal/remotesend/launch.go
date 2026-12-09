package remotesend

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

type Launch struct {
	Mode           string
	LocalDirectory string
	Files          []File
}
type request struct {
	Version        int      `json:"version"`
	RequestID      string   `json:"requestId"`
	LocalDirectory string   `json:"localDirectory"`
	Mode           string   `json:"mode"`
	Files          []string `json:"files"`
}

func ParseLaunch(args []string, root string) (Launch, error) {
	if len(args) == 0 || (len(args) == 1 && args[0] == "--manage") {
		return Launch{Mode: "manage", Files: []File{}}, nil
	}
	if len(args) != 3 || (args[0] != "--send" && args[0] != "--receive") || args[1] != "--request" {
		return Launch{}, fmt.Errorf("启动参数无效，请从右键菜单发送文件")
	}
	p := args[2]
	dir := filepath.Join(root, "requests")
	if !filepath.IsAbs(p) || !strings.EqualFold(filepath.Clean(filepath.Dir(p)), filepath.Clean(dir)) {
		return Launch{}, fmt.Errorf("任务清单不在本应用请求目录")
	}
	id := strings.TrimSuffix(filepath.Base(p), ".json")
	if !ValidID(id) || filepath.Base(p) != id+".json" {
		return Launch{}, fmt.Errorf("任务清单名称无效")
	}
	claimed := filepath.Join(dir, id+".processing")
	if _, err := os.Lstat(claimed); !errors.Is(err, os.ErrNotExist) {
		return Launch{}, fmt.Errorf("此任务已被认领")
	}
	if err := os.Rename(p, claimed); err != nil {
		return Launch{}, fmt.Errorf("任务已被消费或无法认领：%w", err)
	}
	defer os.Remove(claimed)
	f, err := openPrivateRequest(claimed, dir)
	if err != nil {
		return Launch{}, err
	}
	defer f.Close()
	decoder := json.NewDecoder(f)
	var req request
	if err = decoder.Decode(&req); err != nil {
		return Launch{}, fmt.Errorf("任务清单损坏")
	}
	var extra any
	if err = decoder.Decode(&extra); err != io.EOF {
		return Launch{}, fmt.Errorf("任务清单包含多余数据")
	}
	if req.Version != 1 || req.RequestID != id {
		return Launch{}, fmt.Errorf("任务清单版本或编号无效")
	}
	if args[0] == "--receive" {
		if req.Mode != "receive" || len(req.Files) != 0 || !filepath.IsAbs(req.LocalDirectory) {
			return Launch{}, fmt.Errorf("获取任务缺少有效的本地目录")
		}
		info, err := os.Stat(req.LocalDirectory)
		if err != nil || !info.IsDir() {
			return Launch{}, fmt.Errorf("本地接收目录不可访问")
		}
		return Launch{Mode: "receive", LocalDirectory: filepath.Clean(req.LocalDirectory), Files: []File{}}, nil
	}
	if req.Mode != "" || len(req.Files) == 0 || req.LocalDirectory != "" {
		return Launch{}, fmt.Errorf("发送任务文件列表无效")
	}
	result := Launch{Mode: "send", Files: make([]File, 0, len(req.Files))}
	for _, p := range req.Files {
		if p == "" || strings.ContainsRune(p, 0) || !filepath.IsAbs(p) {
			return Launch{}, fmt.Errorf("任务包含无效的本地绝对路径")
		}
		result.Files = append(result.Files, MakeFile(p))
	}
	return result, nil
}
func openPrivateRequest(p, dir string) (*os.File, error) {
	ptr, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(ptr, windows.GENERIC_READ|windows.READ_CONTROL, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	fail := func(e error) (*os.File, error) { windows.CloseHandle(h); return nil, e }
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &info); err != nil {
		return fail(err)
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 || info.NumberOfLinks != 1 {
		return fail(fmt.Errorf("任务清单不能为链接或目录"))
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return fail(err)
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return fail(err)
	}
	sid, err := UserSID()
	if err != nil {
		return fail(err)
	}
	if owner.String() != sid {
		return fail(fmt.Errorf("任务清单不属于当前用户"))
	}
	buf := make([]uint16, 32768)
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
	if err != nil || n >= uint32(len(buf)) {
		return fail(fmt.Errorf("无法确认任务清单位置"))
	}
	final := strings.TrimPrefix(windows.UTF16ToString(buf[:n]), "\\\\?\\")
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return fail(err)
	}
	if !strings.EqualFold(filepath.Dir(final), resolved) {
		return fail(fmt.Errorf("任务清单位置发生变化"))
	}
	return os.NewFile(uintptr(h), p), nil
}
