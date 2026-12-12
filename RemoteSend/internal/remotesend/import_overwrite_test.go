package remotesend

import (
	"bytes"
	"testing"
)

func TestPersonalImportReplacesDuplicatesAndKeepsOtherServers(t *testing.T) {
	src, dst := testStore(t), testStore(t)
	incoming := testServer()
	saveForTransfer(t, src, incoming, "new-secret")
	original := testServer()
	other := testServer()
	other.Host = "elsewhere.test"
	duplicate := incoming
	old := Settings{1, []Server{original, other, duplicate}}
	if _, e := dst.Save(SaveInput{Settings: old}); e != nil {
		t.Fatal(e)
	}
	raw, e := src.Export([]string{incoming.ID}, "", false, false)
	if e != nil {
		t.Fatal(e)
	}
	locked, e := src.Export([]string{incoming.ID}, testPass, false, false)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = dst.PlanFile(locked, ""); e == nil || AsFault(e).Code != "ARCHIVE_LOCKED" {
		t.Fatal("旧加密包没有请求原密码", e)
	}
	if _, e = openArchive(raw, "", true); e == nil {
		t.Fatal("云端接受了免密包")
	}
	plan, e := dst.PlanFile(raw, "")
	if e != nil {
		t.Fatal(e)
	}
	rows := plan.Preview()
	if len(rows) != 1 || rows[0].Kind != "update" || !rows[0].Credential {
		t.Fatalf("未默认覆盖重复项：%+v", rows)
	}
	skipped, e := dst.Apply(t.Context(), plan, map[string]string{incoming.ID: "local"})
	if e != nil || len(skipped.Servers) != 3 {
		t.Fatal("跳过时误删本机条目", e)
	}
	got, e := dst.Apply(t.Context(), plan, nil)
	if e != nil || len(got.Servers) != 2 {
		t.Fatal(got, e)
	}
	for _, s := range got.Servers {
		if s.ID != other.ID {
			verifySecret(t, dst, s, "new-secret")
		}
	}
	plan, e = dst.PlanFile(raw, "")
	if e != nil || plan.Preview()[0].Kind != "same" {
		t.Fatal("重复导入产生重复项", e)
	}
	undoPlan, e := dst.PlanRestore()
	if e != nil {
		t.Fatal(e)
	}
	restored, e := dst.Apply(t.Context(), undoPlan, nil)
	if e != nil || len(restored.Servers) != 3 {
		t.Fatal("无法还原合并前的副本", e)
	}
}
func TestLegacyImportMatchesDifferentIDWithoutErasingSavedPassword(t *testing.T) {
	dst := testStore(t)
	local := testServer()
	saveForTransfer(t, dst, local, "keep-secret")
	incoming := testServer()
	incoming.Name = "新名字"
	raw, e := plainExport(Settings{1, []Server{incoming}})
	if e != nil || bytes.Contains(raw, []byte("keep-secret")) {
		t.Fatal(e)
	}
	plan, e := dst.PlanFile(raw, "")
	if e != nil {
		t.Fatal(e)
	}
	if !plan.Preview()[0].Retained || plan.Preview()[0].Credential {
		t.Fatal("预览未区分本机密码和文件凭据")
	}
	st, e := dst.Apply(t.Context(), plan, nil)
	if e != nil || len(st.Servers) != 1 || st.Servers[0].Name != incoming.Name || st.Servers[0].ID != local.ID {
		t.Fatal(st, e)
	}
	verifySecret(t, dst, st.Servers[0], "keep-secret")
}
