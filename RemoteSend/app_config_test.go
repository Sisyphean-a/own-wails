package main

import "testing"

func TestConfigurationMigrationRequiresCleanManagerAndExplicitImport(t *testing.T) {
	a, _ := sendingApp(t)
	blocked := func() {
		t.Helper()
		if a.ApplyTransfer(nil, false).OK || a.ExportSettings(nil, "", false, false).OK || a.PreviewTransfer("restore", "", "", "", false).OK || a.AutoTransfer().OK || a.CheckSettings().OK {
			t.Fatal("窗口允许未授权的配置迁移")
		}
	}
	for _, mode := range []string{"send", "receive"} {
		a.launch.Mode = mode
		blocked()
	}
	a.launch.Mode = "manage"
	a.SetDirty(true)
	blocked()
	a.SetDirty(false)
	a.closing = true
	blocked()
	a.closing = false
	if a.ApplyTransfer(nil, false).OK || !a.CheckSettings().OK {
		t.Fatal("管理窗口需要先预览再提交")
	}
}
