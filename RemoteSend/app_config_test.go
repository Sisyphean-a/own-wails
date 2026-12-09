package main

import (
	"testing"

	core "github.com/xiakn/remotesend/internal/remotesend"
)

func TestConfigurationMigrationRequiresCleanManagerAndExplicitImport(t *testing.T) {
	a, _ := sendingApp(t)
	incoming := core.Settings{SchemaVersion: 1, Servers: []core.Server{{ID: core.NewID(), Name: "迁移服务器", Host: "example.test", Port: 22, Username: "user", AuthType: "password"}}}
	for _, mode := range []string{"send", "receive"} {
		a.launch.Mode = mode
		if a.ImportSettings(incoming).OK || a.ExportSettings().OK || a.ReadSettingsImport().OK {
			t.Fatal("非管理窗口可迁移配置")
		}
	}
	a.launch.Mode = "manage"
	a.SetDirty(true)
	if a.ImportSettings(incoming).OK || a.ExportSettings().OK || a.ReadSettingsImport().OK {
		t.Fatal("未保存的表单允许被迁移操作覆盖")
	}
	a.SetDirty(false)
	a.closing = true
	if a.ImportSettings(incoming).OK {
		t.Fatal("关闭窗口时允许导入")
	}
	a.closing = false
	if result := a.ImportSettings(incoming); !result.OK || len(result.Data.(core.Settings).Servers) != 2 {
		t.Fatalf("管理窗口无法确认导入：%+v", result)
	}
}
