package snapshot

import (
	"GistSync/internal/gistapi"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestReplaceSecretSnapshot(t *testing.T) {
	for _, mode := range []string{"new", "stale", "public", "truncated", "mismatch"} {
		t.Run(mode, func(t *testing.T) {
			content := "old"
			if mode == "new" {
				content = ""
			}
			writes := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/gists/abcde" {
					t.Errorf("意外路径 %s", r.URL.Path)
				}
				if r.Method == http.MethodPatch {
					writes++
					var payload struct {
						Files map[string]struct{ Content string }
					}
					if json.NewDecoder(r.Body).Decode(&payload) != nil || len(payload.Files) != 1 || payload.Files["remotesend.rsenc"].Content != "new" {
						t.Error("写入文件异常")
					}
					if mode != "mismatch" {
						content = "new"
					}
					return
				}
				files := map[string]any{"sync_manifest.json": map[string]any{"content": "unrelated"}}
				if content != "" {
					files["remotesend.rsenc"] = map[string]any{"content": content, "truncated": mode == "truncated"}
				}
				b, _ := json.Marshal(files)
				fmt.Fprintf(w, `{"id":"abcde","public":%t,"files":%s}`, mode == "public", b)
			}))
			defer server.Close()
			c, e := gistapi.NewClient(gistapi.ClientOptions{Token: "test", BaseURL: server.URL})
			if e != nil {
				t.Fatal(e)
			}
			f := File{c, gistapi.FileRequest{GistID: "abcde", FileName: "remotesend.rsenc"}}
			old := content
			if mode == "stale" {
				old = "stale"
			}
			e = f.Replace(context.Background(), old, "new")
			if (e == nil) != (mode == "new") {
				t.Fatal("错误接受或拒绝快照", e)
			}
			if mode != "new" && mode != "mismatch" && writes != 0 {
				t.Fatal("写入未验证的远端")
			}
		})
	}
}
