# 架构索引

## 范围地图

| 范围 | 当前入口 | 负责内容 |
| --- | --- | --- |
| `workspace` | `README.md`、本页 | 独立 Wails 应用的单仓库组织、构建入口和记忆边界 |
| `package:codex-history-clear` | [codex-history-clear.md](packages/codex-history-clear.md) | Codex 本地历史发现、重复分析、删除计划、备份、回滚和证据导出 |
| `package:repomirror` | [repomirror.md](packages/repomirror.md) | 两个 Git 仓库之间的差异计算、镜像、提交和推送 |
| `package:lansync` | [lansync.md](packages/lansync.md) | 局域网设备配对、多目录双向同步、备份恢复和 Markdown 合并 |
| `package:gist-sync` | [gist-sync.md](packages/gist-sync.md) | 配置集、加密快照、GitHub Gist 同步、冲突预检和恢复 |
| `package:logcat` | [logcat.md](packages/logcat.md) | Android Logcat 采集、过滤、状态流、详情和导出 |
| `package:smart-announce` | [smart-announce.md](packages/smart-announce.md) | Minimax TTS 播报生成、试听、循环播放和音频导出 |
| `package:remotesend` | [remotesend.md](packages/remotesend.md) | Windows 11 新版菜单、按需双窗口、SFTP 文件发送与只读目录多选 |
| `package:ringmods` | [ringmods.md](packages/ringmods.md) | 《艾尔登法环》ME3 模组导入与启停、Nexus Mods 版本检查、配置编辑与离线启动 |
| `shared:game-stutter` | [卡顿诊断](shared/game-stutter.md) | `RingMods/` 与 `GameStutterAnalyzer/` 的构建、会话和日志关联 |

## 运行拓扑

```text
own-wails/
  ├─ codex-history-clear/  -> 独立 Wails + Go + React 应用
  ├─ RepoMirror/           -> 独立 Wails + Go + React 应用
  ├─ GistSync/             -> 独立 Wails + Go + Vue 应用
  ├─ logcat/               -> 独立 Wails + Go + React 应用
  ├─ SmartAnnounce/        -> 独立 Wails + Go + Vue 应用
  ├─ LanSync/              -> 独立 Wails + Go + React 应用
  ├─ RingMods/            -> 独立 Wails + Go + JavaScript 模组管理应用
  ├─ GameStutterAnalyzer/ -> 独立 Windows Go 采集进程
  └─ RemoteSend/           -> 独立 Wails + Go + React 应用与 C++ Shell 扩展
```

根目录不提供共享 Wails 宿主。各 Wails 应用分别嵌入自己的 `frontend/dist`，分别解析自己的 `wails.json`，并使用自己的 Go 模块和前端锁文件。

## 公共边界

- 跨包协作以范围地图中明确的共享契约为限；相同的 `main.go`、`app.go`、`frontend/` 等路径只是各自项目内部的同名入口，不应因此抽取共享代码。
- 根级 `.codestable/` 只负责范围地图和长期规则；具体实现事实仍以对应子项目代码、测试和配置为准。
- 需要跨应用复用机制时，先确认语义和生命周期确实相同，再新增明确的共享包或共享契约。

## 按范围加载

- 修改仓库组织、根脚本或记忆入口：读取 `attention.md`、本页和 `requirements/CONTEXT.md`。
- 修改 `codex-history-clear/`：额外读取 [codex-history-clear.md](packages/codex-history-clear.md) 和 [history-governance.md](../requirements/contexts/history-governance.md)。
- 修改 `LanSync/`：额外读取 [lansync.md](packages/lansync.md) 和 [lan-sync.md](../requirements/contexts/lan-sync.md)。
- 修改 `RepoMirror/`：额外读取 [repomirror.md](packages/repomirror.md) 和 [repomirror.md](../requirements/contexts/repomirror.md)。
- 修改 `GistSync/`：额外读取 [gist-sync.md](packages/gist-sync.md) 和 [gist-sync.md](../requirements/contexts/gist-sync.md)。
- 修改 `logcat/`：额外读取 [logcat.md](packages/logcat.md) 和 [logcat.md](../requirements/contexts/logcat.md)。
- 修改 `SmartAnnounce/`：额外读取 [smart-announce.md](packages/smart-announce.md) 和 [smart-announce.md](../requirements/contexts/smart-announce.md)。
- 修改 `RingMods/`：额外读取 [ringmods.md](packages/ringmods.md) 和 [mod-management.md](../requirements/contexts/mod-management.md)；启动与采集联动见 [卡顿诊断](shared/game-stutter.md)。
- 修改 `RemoteSend/`：额外读取 [remotesend.md](packages/remotesend.md)；其边界只属于本包，不套用 LanSync 的持续同步语义。
