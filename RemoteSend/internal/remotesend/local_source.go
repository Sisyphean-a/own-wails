package remotesend

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

type LocalLink struct {
	Path             string `json:"path"`
	Target           string `json:"target"`
	Kind             string `json:"kind"`
	OutsideSelection bool   `json:"outsideSelection"`
}
type localIdentity struct {
	volume uint32
	index  uint64
}
type localSource struct {
	path     string
	identity localIdentity
	links    []LocalLink
}

func cleanLocal(p string) string {
	if strings.HasPrefix(p, `\\?\UNC\`) {
		return `\\` + strings.TrimPrefix(p, `\\?\UNC\`)
	}
	return strings.TrimPrefix(p, `\\?\`)
}
func sameLocal(a, b string) bool { return strings.EqualFold(filepath.Clean(a), filepath.Clean(b)) }
func withinLocal(p, root string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// Rule: 仅识别目录联接和目录符号链接；逐级解析，包括链接目标中的链接，不放开其他重解析点。
func resolveLocal(p string, follow bool, active map[string]bool) (string, []LocalLink, error) {
	p, err := filepath.Abs(cleanLocal(p))
	if err != nil {
		return "", nil, err
	}
	volume := filepath.VolumeName(p)
	current := volume + string(filepath.Separator)
	parts := strings.Split(strings.TrimPrefix(p, current), string(filepath.Separator))
	for i, part := range parts {
		if part == "" {
			continue
		}
		current = filepath.Join(current, part)
		name, err := windows.UTF16PtrFromString(current)
		if err != nil {
			return "", nil, err
		}
		attr, err := windows.GetFileAttributes(name)
		if err != nil {
			return "", nil, err
		}
		if attr&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
			continue
		}
		if !follow {
			return "", nil, Failure("LOCAL_LINK_DISABLED", "路径包含链接；如需上传实际内容，请开启跟随本地目录链接")
		}
		h, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
		if err != nil {
			return "", nil, err
		}
		var tag struct{ Attributes, Tag uint32 }
		defer windows.CloseHandle(h)
		err = windows.GetFileInformationByHandleEx(h, windows.FileAttributeTagInfo, (*byte)(unsafe.Pointer(&tag)), uint32(unsafe.Sizeof(tag)))
		if err != nil {
			return "", nil, err
		}
		if tag.Attributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || (tag.Tag != windows.IO_REPARSE_TAG_MOUNT_POINT && tag.Tag != windows.IO_REPARSE_TAG_SYMLINK) {
			return "", nil, Failure("LOCAL_LINK_UNSUPPORTED", "只支持目录联接或目录符号链接；不跟随文件链接或其他重解析点")
		}
		key := strings.ToLower(current)
		if active[key] {
			return "", nil, Failure("LOCAL_LINK_CYCLE", "目录链接存在循环引用，未继续扫描")
		}
		active[key] = true
		target, err := os.Readlink(current)
		if err != nil {
			delete(active, key)
			return "", nil, err
		}
		target = cleanLocal(target)
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(current), target)
		}
		resolved, links, err := resolveLocal(target, true, active)
		if err != nil {
			delete(active, key)
			return "", nil, err
		}
		kind := "目录联接"
		if tag.Tag == windows.IO_REPARSE_TAG_SYMLINK {
			kind = "目录符号链接"
		}
		links = append(links, LocalLink{Path: current, Target: resolved, Kind: kind})
		rest := filepath.Join(append([]string{resolved}, parts[i+1:]...)...)
		result, childLinks, err := resolveLocal(rest, true, active)
		delete(active, key)
		return result, append(links, childLinks...), err
	}
	return filepath.Clean(p), nil, nil
}

// Guarantee: 从实际句柄确认规范位置和文件标识；目录改向不能让已确认的任务读取新目标。
func openLocal(p string) (*os.File, localIdentity, error) {
	var id localIdentity
	name, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return nil, id, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, id, err
	}
	fail := func(err error) (*os.File, localIdentity, error) { windows.CloseHandle(h); return nil, id, err }
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &info); err != nil {
		return fail(err)
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fail(fmt.Errorf("本地路径在检查后变为链接"))
	}
	buffer := make([]uint16, 32768)
	n, err := windows.GetFinalPathNameByHandle(h, &buffer[0], uint32(len(buffer)), 0)
	if err != nil {
		return fail(err)
	}
	if n >= uint32(len(buffer)) || !sameLocal(cleanLocal(windows.UTF16ToString(buffer[:n])), p) {
		return fail(fmt.Errorf("本地实际位置发生变化，请重新发起发送"))
	}
	id = localIdentity{info.VolumeSerialNumber, uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)}
	return os.NewFile(uintptr(h), p), id, nil
}
func inspectLocal(p string, follow bool) (*localSource, *os.File, error) {
	resolved, links, err := resolveLocal(p, follow, map[string]bool{})
	if err != nil {
		return nil, nil, err
	}
	f, id, err := openLocal(resolved)
	if err != nil {
		return nil, nil, err
	}
	return &localSource{path: resolved, identity: id, links: links}, f, nil
}
func (s *localSource) open(logical string) (*os.File, error) {
	next, f, err := inspectLocal(logical, len(s.links) > 0)
	if err != nil {
		return nil, err
	}
	equal := sameLocal(s.path, next.path) && s.identity == next.identity && len(s.links) == len(next.links)
	if equal {
		for i, l := range s.links {
			n := next.links[i]
			if !sameLocal(l.Path, n.Path) || !sameLocal(l.Target, n.Target) || l.Kind != n.Kind {
				equal = false
				break
			}
		}
	}
	if !equal {
		f.Close()
		return nil, Failure("LOCAL_SOURCE_CHANGED", "本地文件或链接目标发生变化；请重新发起发送并确认")
	}
	return f, nil
}
func describeLocal(p string, follow bool) (File, *os.File) {
	f := File{ID: NewID(), LocalPath: p, Name: baseName(p), State: "pending", BytesSent: "0"}
	source, opened, err := inspectLocal(p, follow)
	if err == nil {
		info, statErr := opened.Stat()
		err = statErr
		if err == nil {
			if !info.IsDir() && !info.Mode().IsRegular() {
				err = fmt.Errorf("不是普通文件或目录")
			} else {
				f.source = source
				f.IsDirectory = info.IsDir()
				if !info.IsDir() {
					n := fmt.Sprint(info.Size())
					f.SizeBytes = &n
				}
				return f, opened
			}
		}
		opened.Close()
	}
	f.State = "failed"
	if fault, ok := err.(*Fault); ok {
		f.Error = fault
	} else {
		f.Error = Failure("LOCAL_FILE_FAILED", "本地文件、目录或链接目标不可读取，请检查路径和权限")
	}
	return f, nil
}
