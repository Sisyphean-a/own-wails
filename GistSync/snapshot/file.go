// Package snapshot 为同仓应用提供独立密文文件，不操作配置集清单。
package snapshot

import (
	"GistSync/internal/gistapi"
	"context"
	"errors"
	"net/http"
	"regexp"
	"time"
)

type File struct {
	client *gistapi.Client
	req    gistapi.FileRequest
}

func Open(token, id, name string) (*File, error) {
	if !regexp.MustCompile(`^[a-f0-9]{5,64}$`).MatchString(id) || !regexp.MustCompile(`^[a-z0-9-]+\.rsenc$`).MatchString(name) {
		return nil, errors.New("请填写 Secret Gist ID，不是网址")
	}
	c, e := gistapi.NewClient(gistapi.ClientOptions{Token: token, HTTPClient: &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}})
	if e != nil {
		return nil, e
	}
	return &File{c, gistapi.FileRequest{GistID: id, FileName: name}}, nil
}
func (f *File) Read(ctx context.Context) (string, error) {
	data, e := f.client.ReadSecretFile(ctx, f.req)
	if errors.Is(e, gistapi.ErrFileNotFound) {
		return "", nil
	}
	return data, e
}
func (f *File) Replace(ctx context.Context, old, data string) error {
	current, e := f.Read(ctx)
	if e != nil {
		return e
	}
	if current != old {
		return errors.New("云端已变化，请重新同步")
	}
	if current == data {
		return nil
	}
	if len(data) > 1000000 {
		return errors.New("密文超过 Gist 单文件内联读取限制，请使用本地加密迁移")
	}
	if e = f.client.UpsertFile(ctx, gistapi.UpsertFileRequest{GistID: f.req.GistID, FileName: f.req.FileName, Content: data}); e != nil {
		return e
	}
	got, e := f.Read(ctx)
	if e != nil {
		return e
	}
	if got != data {
		return errors.New("云端写入后核验不一致，请检查 Gist 历史")
	}
	return nil
}
