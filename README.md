# own-wails

本仓库包含八个独立的 Wails 桌面应用。每个应用拥有自己的 Go 模块、Wails 配置和前端工程。另有独立的 Windows 采集程序 `GameStutterAnalyzer/`，随 RingMods 构建。

## 子项目

| 目录 | 技术栈 | 用途 |
| --- | --- | --- |
| `codex-history-clear/` | Go + Wails + React | 扫描、计划、备份、删除和回滚 Codex 本地历史 |
| `RepoMirror/` | Go + Wails + React | 在两个 Git 仓库之间执行单向镜像同步 |
| [`LanSync/`](LanSync/README.md) | Go + Wails + React | 局域网设备配对、多目录双向同步、备份恢复与 Markdown 合并 |
| `GistSync/` | Go + Wails + Vue | 加密同步本地配置文件到 GitHub Gist |
| `logcat/` | Go + Wails + React | Android Logcat 实时查看、过滤、详情和导出 |
| `SmartAnnounce/` | Go + Wails + Vue | 基于 Minimax TTS 的超市播报生成和音频导出 |
| [`RemoteSend/`](RemoteSend/README.md) | Go + Wails + React + C++ | Windows 11 新版右键 SFTP 文件发送、远程常用目录多选（需签名安装） |
| [`RingMods/`](RingMods/README.md) | Go + Wails + JavaScript | 管理《艾尔登法环》ME3 模组，检查 Nexus Mods 更新、编辑配置并离线启动游戏 |

各应用保持独立构建，不共享根级前端依赖，也不把 Wails 入口合并成一个程序。

## 开发命令

命令需要在对应子项目目录执行：

```powershell
cd codex-history-clear
npm --prefix frontend ci
npm --prefix frontend run build
go test ./...
wails build -clean
```

`RepoMirror`、`LanSync`、`GistSync`、`logcat` 和 `SmartAnnounce` 使用相同的 Go、前端和 Wails 检查流程。`GistSync` 的前端构建会额外执行 `vue-tsc`；`logcat` 运行桌面功能还需要本机 `adb`；`SmartAnnounce` 运行生成语音功能需要 `MINIMAX_API_KEY`。

`RemoteSend` 还包含原生 Shell 扩展和稀疏 MSIX 身份包，使用其 [Windows 构建说明](RemoteSend/README.md#构建-windows-产物)。应用构建成功不代表新版菜单已完成签名安装。

`RingMods` 的 Windows amd64 构建会生成两个程序，分发时请一起复制。详见 [RingMods 使用与构建说明](RingMods/README.md)。

## 仓库边界

- 每个 Wails 应用保留自己的 `go.mod`、`go.sum`、`wails.json` 和 `frontend/`。
- 根目录不提供第二套 Go 或 Node 依赖定义。
- `.codestable/` 是整个单仓库唯一的项目记忆入口，按子项目范围组织架构和领域规则。
- `build/bin`、`frontend/dist`、`node_modules`、`.codegraph` 等本地产物不纳入版本控制。
