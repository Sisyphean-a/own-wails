package main

import (
	"archive/zip"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/bodgit/sevenzip"
	"github.com/nwaples/rardecode/v2"
	"golang.org/x/text/encoding/simplifiedchinese"
)

// 限制实际写入量和条目数量，避免空文件或压缩炸弹耗尽系统盘。
const maxBytes int64 = 4 << 30
const maxEntries = 100000

func unpack(src, dest string) error {
	info, e := os.Lstat(src)
	if e != nil {
		return e
	}
	root, e := os.OpenRoot(dest)
	if e != nil {
		return e
	}
	defer root.Close()
	left := maxBytes
	count := 0
	copyOne := func(name string, mode fs.FileMode, open func() (io.ReadCloser, error)) error {
		count++
		if count > maxEntries {
			return errors.New("单包超过 10 万个条目，请拆分后导入")
		}
		name = filepath.FromSlash(name)
		if !filepath.IsLocal(name) || strings.Contains(name, ":") || !utf8.ValidString(name) {
			return fmt.Errorf("无效的压缩包路径：%s", name)
		}
		for part := range strings.SplitSeq(name, string(filepath.Separator)) {
			if part != "." && (strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ")) {
				return fmt.Errorf("不支持的 Windows 文件名：%s", name)
			}
		}
		if mode&os.ModeSymlink != 0 || (!mode.IsRegular() && !mode.IsDir()) {
			return fmt.Errorf("不支持链接或特殊文件：%s", name)
		}
		if mode.IsDir() {
			return nil
		}
		if e := root.MkdirAll(filepath.Dir(name), 0700); e != nil {
			return e
		}
		in, e := open()
		if e != nil {
			return e
		}
		out, e := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return errors.Join(e, in.Close())
		}
		n, e := io.Copy(out, io.LimitReader(in, left+1))
		left -= n
		if left < 0 {
			e = errors.New("单个模组解压后不能超过 4 GiB")
		}
		return errors.Join(e, out.Close(), in.Close())
	}
	if info.IsDir() {
		if rel, err := filepath.Rel(src, dest); err == nil && filepath.IsLocal(rel) {
			return errors.New("不能导入包含管理器数据的目录")
		}
		return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name, e := filepath.Rel(src, path)
			if e != nil {
				return e
			}
			if resourceDir(info.Name()) {
				name = filepath.Join(info.Name(), name)
			}
			return copyOne(name, d.Type(), func() (io.ReadCloser, error) { return os.Open(path) })
		})
	}
	if !info.Mode().IsRegular() {
		return errors.New("请选择普通文件或目录")
	}
	f, e := os.Open(src)
	if e != nil {
		return e
	}
	defer f.Close()
	switch strings.ToLower(filepath.Ext(src)) {
	case ".zip":
		z, e := zip.NewReader(f, info.Size())
		if e != nil {
			return e
		}
		for _, file := range z.File {
			name := file.Name
			if file.NonUTF8 && !utf8.ValidString(name) {
				name, e = simplifiedchinese.GB18030.NewDecoder().String(name)
				if e != nil || strings.ContainsRune(name, utf8.RuneError) {
					return errors.New("ZIP 文件名编码无法识别，请手动解压")
				}
			}
			if file.Flags&1 != 0 {
				return errors.New("加密 ZIP 请先解压")
			}
			if e = copyOne(name, file.Mode(), file.Open); e != nil {
				return e
			}
		}
	case ".7z":
		z, e := sevenzip.NewReader(f, info.Size())
		if e != nil {
			return e
		}
		for _, file := range z.File {
			sum := crc32.NewIEEE()
			e = copyOne(file.Name, file.Mode(), func() (io.ReadCloser, error) {
				r, e := file.Open()
				if e != nil {
					return nil, e
				}
				return struct {
					io.Reader
					io.Closer
				}{io.TeeReader(r, sum), r}, nil
			})
			if e != nil {
				return e
			}
			if file.CRC32 != 0 && file.CRC32 != sum.Sum32() {
				return fmt.Errorf("7z 校验失败：%s", file.Name)
			}
		}
	case ".rar":
		r, e := rardecode.NewReader(f, rardecode.MaxDictionarySize(256<<20))
		if e != nil {
			return e
		}
		for {
			h, e := r.Next()
			if e == io.EOF {
				break
			}
			if e != nil {
				return e
			}
			if h.Encrypted || h.HeaderEncrypted || h.LinkType != 0 {
				return errors.New("不支持加密或含链接的 RAR")
			}
			if e = copyOne(h.Name, h.Mode(), func() (io.ReadCloser, error) { return io.NopCloser(r), nil }); e != nil {
				return e
			}
		}
	default:
		return copyOne(info.Name(), info.Mode(), func() (io.ReadCloser, error) { return io.NopCloser(f), nil })
	}
	return nil
}
