package remotesend

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func junction(t *testing.T, link, target string) {
	t.Helper()
	if output, err := exec.Command("cmd.exe", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatal("创建目录联接失败：", err, string(output))
	}
	t.Cleanup(func() { _ = os.Remove(link) })
}
func TestDirectoryLinksUploadContentOnlyAfterConsent(t *testing.T) {
	for _, selection := range []string{"tree", "junction", "descendant", "overlap"} {
		t.Run(selection, func(t *testing.T) {
			fixture, store, server := batchFixture(t)
			local, target, remote := t.TempDir(), t.TempDir(), t.TempDir()
			skills := filepath.Join(local, "skills")
			if err := os.Mkdir(skills, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(target, "empty"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(target, "SKILL.md"), []byte("approved skill"), 0600); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(skills, "cs-docs")
			junction(t, link, target)
			junction(t, filepath.Join(skills, "docs-alias"), target)
			source := skills
			relative := filepath.Join("skills", "cs-docs", "SKILL.md")
			if selection == "junction" || selection == "overlap" {
				source = link
				relative = filepath.Join("cs-docs", "SKILL.md")
			}
			if selection == "descendant" {
				source = filepath.Join(link, "SKILL.md")
				relative = "SKILL.md"
			}
			events := make(chan Snapshot, 256)
			engine := NewEngine(store, func(s Snapshot) { events <- s })
			defer engine.CancelWait()
			roots := []File{MakeFile(source)}
			if selection == "overlap" {
				roots = append([]File{MakeFile(filepath.Join(link, "SKILL.md"))}, roots...)
			}
			if _, err := engine.Start(server, filepath.ToSlash(remote), roots, true); err != nil {
				t.Fatal(err)
			}
			consent := 0
			final := waitOperation(t, engine, events, func(s Snapshot) Answer {
				if s.Challenge.Kind != "local_links" {
					return acceptOnly(s)
				}
				consent++
				if fixture.total.Load() != 0 {
					t.Fatal("未确认链接时已连接服务器")
				}
				entries, err := os.ReadDir(remote)
				if err != nil || len(entries) != 0 {
					t.Fatal("确认前修改了远端", err)
				}
				if !s.FollowDirectoryLinks || len(s.LocalLinks) == 0 {
					t.Fatal("未展示链接实际位置")
				}
				for _, l := range s.LocalLinks {
					if !l.OutsideSelection || !sameLocal(l.Target, target) {
						t.Fatalf("链接映射错误：%+v", l)
					}
				}
				return Answer{Decision: "follow"}
			})
			if consent != 1 || final.State != "completed" {
				t.Fatalf("未统一确认：%+v", final)
			}
			for _, f := range final.Files {
				if f.State != "success" {
					t.Fatalf("实际内容未发送：%+v", f)
				}
			}
			b, err := os.ReadFile(filepath.Join(remote, relative))
			if err != nil || string(b) != "approved skill" {
				t.Fatal("目录链接内容或逻辑路径错误", err)
			}
			if selection == "tree" {
				b, err = os.ReadFile(filepath.Join(remote, "skills", "docs-alias", "SKILL.md"))
				if err != nil || string(b) != "approved skill" {
					t.Fatal("按物理目标去重丢失了另一个逻辑目录", err)
				}
			}
			if selection != "descendant" {
				info, err := os.Lstat(filepath.Join(filepath.Dir(filepath.Join(remote, relative)), "empty"))
				if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
					t.Fatal("空目录或普通目录语义丢失", err)
				}
			}
		})
	}
}
func TestSkipDirectoryLinksSendsOnlyOrdinaryFiles(t *testing.T) {
	_, store, server := batchFixture(t)
	local, target, remote := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(target, "secret"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(local, "ordinary"), []byte("public"), 0600); err != nil {
		t.Fatal(err)
	}
	junction(t, filepath.Join(local, "linked"), target)
	events := make(chan Snapshot, 128)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	defer engine.CancelWait()
	if _, err := engine.Start(server, filepath.ToSlash(remote), []File{MakeFile(local)}, true); err != nil {
		t.Fatal(err)
	}
	prompts := 0
	final := waitOperation(t, engine, events, func(s Snapshot) Answer {
		if s.Challenge.Kind == "local_links" {
			prompts++
			return Answer{Decision: "skip"}
		}
		return acceptOnly(s)
	})
	if prompts != 1 || final.State != "completed" || final.FollowDirectoryLinks {
		t.Fatalf("链接跳过决策未生效：%+v", final)
	}
	root := filepath.Join(remote, filepath.Base(local))
	if data, err := os.ReadFile(filepath.Join(root, "ordinary")); err != nil || string(data) != "public" {
		t.Fatal("普通文件未发送", err)
	}
	if _, err := os.Stat(filepath.Join(root, "linked")); !os.IsNotExist(err) {
		t.Fatal("跳过的链接或其子项被上传", err)
	}
}

func TestDirectoryLinkConsentCancellationHasNoNetworkEffects(t *testing.T) {
	fixture, store, server := batchFixture(t)
	link := filepath.Join(t.TempDir(), "skills")
	junction(t, link, t.TempDir())
	events := make(chan Snapshot, 64)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	defer engine.CancelWait()
	for _, follow := range []bool{true, false, true} {
		if _, err := engine.Start(server, filepath.ToSlash(t.TempDir()), []File{MakeFile(link)}, follow); err != nil {
			t.Fatal(err)
		}
		prompts := 0
		final := waitOperation(t, engine, events, func(s Snapshot) Answer {
			if s.Challenge.Kind != "local_links" {
				t.Fatal("取消授权前不应询问认证")
			}
			prompts++
			return Answer{Decision: "cancel"}
		})
		if follow && (prompts != 1 || final.State != "cancelled") {
			t.Fatal("取消或重新确认行为错误")
		}
		if !follow && (prompts != 0 || final.Files[0].State != "failed") {
			t.Fatal("默认策略未拒绝链接")
		}
	}
	if fixture.total.Load() != 0 {
		t.Fatal("未授权任务建立了连接")
	}
}
func TestDirectoryLinkRetargetCannotUploadUnapprovedContent(t *testing.T) {
	_, store, server := batchFixture(t)
	target, other, remote := t.TempDir(), t.TempDir(), t.TempDir()
	for p, content := range map[string]string{target: "approved", other: "private"} {
		if err := os.WriteFile(filepath.Join(p, "doc.md"), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(t.TempDir(), "docs")
	junction(t, link, target)
	events := make(chan Snapshot, 128)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	defer engine.CancelWait()
	if _, err := engine.Start(server, filepath.ToSlash(remote), []File{MakeFile(link)}, true); err != nil {
		t.Fatal(err)
	}
	final := waitOperation(t, engine, events, func(s Snapshot) Answer {
		if s.Challenge.Kind != "local_links" {
			return acceptOnly(s)
		}
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
		junction(t, link, other)
		return Answer{Decision: "follow"}
	})
	for _, f := range final.Files {
		if f.State != "failed" || f.Error.Code != "LOCAL_SOURCE_CHANGED" {
			t.Fatalf("目标改向未被阻止：%+v", f)
		}
	}
	if _, err := os.Stat(filepath.Join(remote, "docs", "doc.md")); !os.IsNotExist(err) {
		t.Fatal("上传了未确认的新目标")
	}
	if _, err := engine.Retry(server); err != nil {
		t.Fatal(err)
	}
	retried := waitOperation(t, engine, events, func(s Snapshot) Answer { t.Fatal("重试不能授权新位置"); return Answer{} })
	for _, f := range retried.Files {
		if f.State != "failed" {
			t.Fatal("手动重试放行了新目标")
		}
	}
}
func TestDirectoryLinkCyclesAndBrokenTargetsAreVisible(t *testing.T) {
	_, store, server := batchFixture(t)
	local, target, remote := t.TempDir(), t.TempDir(), t.TempDir()
	skills := filepath.Join(local, "skills")
	if err := os.Mkdir(skills, 0700); err != nil {
		t.Fatal(err)
	}
	junction(t, filepath.Join(skills, "back"), skills)
	broken := filepath.Join(skills, "broken")
	junction(t, broken, target)
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	a, b := filepath.Join(skills, "chain-a"), filepath.Join(skills, "chain-b")
	junction(t, a, b)
	junction(t, b, a)
	events := make(chan Snapshot, 128)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	defer engine.CancelWait()
	if _, err := engine.Start(server, filepath.ToSlash(remote), []File{MakeFile(skills)}, true); err != nil {
		t.Fatal(err)
	}
	final := waitOperation(t, engine, events, func(s Snapshot) Answer {
		if s.Challenge.Kind == "local_links" {
			return Answer{Decision: "follow"}
		}
		return acceptOnly(s)
	})
	found := map[string]bool{}
	for _, f := range final.Files {
		if f.LocalPath == skills {
			continue
		}
		found[f.Name] = true
		if f.State != "failed" || f.Error == nil {
			t.Fatalf("失效或循环链接未报错：%+v", f)
		}
		if f.Name != "broken" && f.Error.Code != "LOCAL_LINK_CYCLE" {
			t.Fatalf("循环未被识别：%+v", f)
		}
		if strings.Count(f.RelativePath, "/") > 1 {
			t.Fatal("循环递归仍展开了后代")
		}
	}
	if len(found) != 4 {
		t.Fatalf("失败链接未完整显示：%v", found)
	}
}
func TestDirectoryLinkReconnectRetainsConsentAndSource(t *testing.T) {
	fixture, store, server := batchFixture(t)
	target, remote := t.TempDir(), t.TempDir()
	content := bytes.Repeat([]byte("skill content"), 160000)
	if err := os.WriteFile(filepath.Join(target, "doc.md"), content, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "docs")
	junction(t, link, target)
	var once sync.Once
	events := make(chan Snapshot, 256)
	observe := snapshotObserver()
	engine := NewEngine(store, func(s Snapshot) {
		s = observe(s)
		for _, f := range s.Files {
			if f.State == "uploading" && f.BytesSent != "0" {
				once.Do(fixture.disconnect)
			}
		}
		events <- s
	})
	defer engine.CancelWait()
	if _, err := engine.Start(server, filepath.ToSlash(remote), []File{MakeFile(link)}, true); err != nil {
		t.Fatal(err)
	}
	consent := 0
	final := waitOperation(t, engine, events, func(s Snapshot) Answer {
		if s.Challenge.Kind == "local_links" {
			consent++
			return Answer{Decision: "follow"}
		}
		return acceptOnly(s)
	})
	if consent != 1 || final.ReconnectAttempt != 1 || final.State != "completed" {
		t.Fatalf("链接恢复丢失原授权：%+v", final)
	}
	for _, f := range final.Files {
		if f.State != "success" {
			t.Fatalf("链接恢复失败：%+v", f)
		}
	}
	actual, err := os.ReadFile(filepath.Join(remote, "docs", "doc.md"))
	if err != nil || !bytes.Equal(actual, content) {
		t.Fatal("链接恢复后的内容错误", err)
	}
}
func TestDirectoryLinkPinnedFileIdentitySurvivesNeitherReplacementNorRetry(t *testing.T) {
	_, store, server := batchFixture(t)
	target, remote := t.TempDir(), t.TempDir()
	source := filepath.Join(target, "doc.md")
	if err := os.WriteFile(source, []byte("approved"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "docs")
	junction(t, link, target)
	events := make(chan Snapshot, 128)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	defer engine.CancelWait()
	if _, err := engine.Start(server, filepath.ToSlash(remote), []File{MakeFile(link)}, true); err != nil {
		t.Fatal(err)
	}
	final := waitOperation(t, engine, events, func(s Snapshot) Answer {
		if s.Challenge.Kind != "local_links" {
			return acceptOnly(s)
		}
		if err := os.Rename(source, filepath.Join(target, "original.md")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(source, []byte("unapproved replacement"), 0600); err != nil {
			t.Fatal(err)
		}
		return Answer{Decision: "follow"}
	})
	for _, f := range final.Files {
		if f.Name == "doc.md" && (f.State != "failed" || f.Error.Code != "LOCAL_SOURCE_CHANGED") {
			t.Fatalf("同路径替换未被阻止：%+v", f)
		}
	}
	if _, err := os.Stat(filepath.Join(remote, "docs", "doc.md")); !os.IsNotExist(err) {
		t.Fatal("上传了替换后的新文件")
	}
	if _, err := engine.Retry(server); err != nil {
		t.Fatal(err)
	}
	retried := waitOperation(t, engine, events, func(s Snapshot) Answer { t.Fatal("重试不能授权新文件"); return Answer{} })
	for _, f := range retried.Files {
		if f.Name == "doc.md" && f.State != "failed" {
			t.Fatal("重试重置了已确认来源标识")
		}
	}
}
func TestDirectorySymbolicLinkAndFileLinkPolicy(t *testing.T) {
	_, store, server := batchFixture(t)
	local, target, remote := t.TempDir(), t.TempDir(), t.TempDir()
	source := filepath.Join(target, "doc.md")
	if err := os.WriteFile(source, []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	dirLink, fileLink := filepath.Join(local, "directory"), filepath.Join(local, "file-link.md")
	if err := os.Symlink(target, dirLink); err != nil {
		t.Skip("当前账号无符号链接权限：", err)
	}
	if err := os.Symlink(source, fileLink); err != nil {
		t.Fatal(err)
	}
	events := make(chan Snapshot, 128)
	engine := NewEngine(store, func(s Snapshot) { events <- s })
	defer engine.CancelWait()
	if _, err := engine.Start(server, filepath.ToSlash(remote), []File{MakeFile(local)}, true); err != nil {
		t.Fatal(err)
	}
	final := waitOperation(t, engine, events, func(s Snapshot) Answer {
		if s.Challenge.Kind == "local_links" {
			return Answer{Decision: "follow"}
		}
		return acceptOnly(s)
	})
	for _, f := range final.Files {
		if f.LocalPath == fileLink {
			if f.Error == nil || f.Error.Code != "LOCAL_LINK_UNSUPPORTED" {
				t.Fatal("文件链接不应随目录开关放行")
			}
		} else if f.State != "success" {
			t.Fatalf("目录符号链接上传失败：%+v", f)
		}
	}
}
