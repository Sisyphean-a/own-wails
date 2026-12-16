# RingMods · 艾尔登法环模组管理

在 Windows 上用 ME3 选择模组、修改参数、查看 Nexus Mods 更新并离线启动游戏。

## 首次启动

运行 `RingMods.exe`。应用使用以下本机路径，不会自动安装 ME3 或查找其他配置：

| 用途 | 路径 |
| --- | --- |
| ME3 程序 | `%LOCALAPPDATA%\Programs\garyttierney\me3\bin\me3.exe` |
| 初始加载配置 | `%LOCALAPPDATA%\garyttierney\me3\config\profiles\eldenring-4mods.me3` |
| 管理器副本 | `%LOCALAPPDATA%\RingMods\RingMods.me3` |

首次安装或切换启用状态后，管理器使用独立副本。原来的快捷方式仍用原配置。若读取失败，先核对顶部配置名和文件路径；已有副本时不再同步原配置。配置需要支持 `eldenring` 的 ME3 v1 格式和绝对路径。

## 安装和启动

1. 一次拖入一个 ZIP、7z、RAR、文件夹、DLL、可识别的 DCX 或 `regulation.bin`。有配套文件时请拖入整包。加密或分卷压缩包先手动解压。
2. 在预览中按作者说明选择插件入口和资源包。不要把依赖 DLL 或互斥版本全部勾上。安装不会覆盖已有同名目录。
3. 核对来源，打开要用的组件开关，点击「离线启动游戏」。DLL 会执行代码，只启用可信插件。离线不代表零风险，建议先备份存档。

无需提前打开 Steam。点击「离线启动游戏」后，管理器会复用或启动 Steam，最多等待 3 分钟。若 Steam 要求登录或更新，请在 Steam 窗口完成，管理器会自动继续。提示未找到 Steam 时，请先安装并登录，或手动打开已有客户端后重试。

「离线」指 ME3 以离线方式启动游戏，不代表可以跳过 Steam。按钮显示「游戏运行中」后，请勿重复启动。退出游戏不会自动关闭 Steam。

新导入的文件位于 `%LOCALAPPDATA%\RingMods\mods`。卡顿记录位于 `%LOCALAPPDATA%\RingMods\Stutter`。若提示游戏启动命令已执行但卡顿记录未启动，请检查该目录的 `.log` 文件，不要重复启动游戏。

启动游戏后，`RingMods.exe` 会以 `--stutter` 模式在后台独立采集，关闭管理器窗口不会中断记录。采集仍需本机 AMD PresentMon。要从已有报告重新生成时间线，在程序目录运行 `.\RingMods.exe --stutter -replay .\session.json -out .\replay.json`（将 `session.json` 换成实际报告路径，输出为 `replay.md`）。

## 编辑与更新

- **编辑配置**：建议先退出游戏。在详情里选择「编辑配置」，用中文设置或原文修改同一份草稿。`Ctrl+F` 搜索，`Ctrl+S` 保存。支持 UTF-8 的 INI、CFG、TOML、JSON；未映射的参数用原文编辑。若模组没有生成配置，管理器不会自行创建。
- **恢复上一版**：点击「载入上次备份」，核对后再保存。这里修改的是模组原文件，即使从旧快捷方式启动也可能生效。
- **检查更新**：点击「检查更新」，再按「有更新」筛选。未关联时填入艾尔登法环的 Nexus Mods 链接或数字 ID；「待填版本」需要在「编辑来源」填写已安装的文件版本。点击详情中的页面链接，核对分支和兼容性后手动下载。
- **拖入新版 DLL 包**：若 DLL 同名、N 网来源一致、版本明确升高且只匹配一个旧版，可确认更新而不是另装。多组件包请单选要替换的插件。未识别时请核对本地版本、来源和作者说明，不要直接启用两个同名插件。
- **新版已另装为停用项**：选择新旧任一条目，在详情中点击「更新插件」。核对版本和路径，退出游戏后确认。更新沿用旧条目的加载顺序和启停状态，只保留一个加载项，不删除旧文件。更新前的加载清单备份在 `%LOCALAPPDATA%\RingMods\before-update.me3.bak`。
- **迁移设置**：地图标记（MapForGoblins）可选择沿用原 INI 并补充缺少的隐藏标记文件；若新版 INI 不同，会在其旁边保留 `.before-update.bak`。其他插件的设置、字体等配套文件不自动迁移。资源包、多入口整合包请按作者说明处理。

## 从源码构建

在 Windows amd64 上准备 Go、Wails v2、Node.js 和 npm。在 `RingMods/` 下运行：

```powershell
wails build
go test ./...
node --test frontend/config-fields.test.js
```

先执行 Wails 构建以生成前端绑定及嵌入资源。只需分发 `build/bin/RingMods.exe`。部分集成测试需要本机 ME3，未安装时会跳过相应测试。
