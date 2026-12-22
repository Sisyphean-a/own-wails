# RingMods · package:ringmods

`RingMods/` 是 Windows 上独立的 Go/Wails 应用，以 ME3 管理《艾尔登法环》模组。业务语义见[模组管理](../../requirements/contexts/mod-management.md)。

## 边界与入口

- `main.go` 装配 ME3、源配置和应用数据目录，将 `App` 绑定给 Vite + 原生 JavaScript 前端。`frontend/main.js` 负责组件列表、来源、安装预览与启停，`frontend/wailsjs/` 由 Wails 生成。
- `app.go` 的 `load` 优先读管理器的 `RingMods.me3`，仅在文件不存在时读 `eldenring-4mods.me3`。配置要求 ME3 v1、支持 eldenring 且组件使用绝对路径；损坏的副本不能静默切回源配置。保存加载配置时先让 ME3 校验临时文件，再替换副本。
- `launch_windows.go` 的 `App.Launch` 串行保护启动请求，等待 Steam 时释放配置锁，调用 ME3 前复核当前模组及游戏进程。ME3 仍指定 `--online=false`，不等同于跳过 Steam。
- `steam_windows.go` 只在首次检查未运行时拉起 Steam；更新重启期间不重复启动。当前用户 `ActiveProcess` 的 PID 与运行进程匹配且 `ActiveUser` 非零只表示本地登录；若 `logs/steamui_login.txt` 最新的 `SetLoginState` 为 `WaitingForLibraryReady`，继续等待。该日志只用于识别加载中，不要求出现成功记录，不检测网络连接或游戏授权。登录与更新由 Steam 处理，管理器不关闭客户端。
- ME3 返回成功不代表游戏已运行。`me3LaunchError` 识别启动器输出的 `Steam is required to run this game`，即使外层命令退出码为零也立即报错。`launch:progress` 在取得游戏进程句柄后才通知前端运行中，进程退出后解除启动保护。卡顿采集不是游戏加载项。

- `order.go` 的 `SwapAdjacent` 只交换同组内仍相邻的完整条目，复用 `save` 的 ME3 校验；`blockingIssues` 在启动前和手动检查时共用。DLL 依赖 ID 取文件名，资源包取显式 ID 或路径。`CheckConflicts` 才枚举资源目录，不在列表刷新和启动时递归扫描。

## 存档管理

`saves.go` 将所有账号的存档目录作为同一份 ZIP 快照，手动和启动前备份都要求非空存档；自动备份默认关闭，开启后失败会阻止启动。恢复不是单角色合并：`saves_restore.go` 与启动、退出互斥，要求游戏退出，先校验并暂存内容、保留当前画面配置，再安全备份并切换目录。切换失败尝试回滚，回滚失败保留原目录供恢复。

## 离线物品请求

- `catalog.go` 嵌入 `items/catalog.tsv`，以类别和 ID 共同标识物品。表中含游戏参数不一定支持的条目，不能以搜到物品代替当前游戏参数检查。
- `wails.json` 在构建前编译物品 DLL 并由 Go 内嵌，避免单独分发导致版本错配。`prepareItems` 仅在开启时替换 `builtin` 下的组件并通过 ME3 `--native` 随本次离线启动加载，不写入模组清单；内置开关仅控制内置组件。单独启用外置 `ringmods_items.dll` 时沿用配置加载并建立 V2 会话，只有两者同时启用才因重复加载阻止启动。
- `items_windows.go` 将领取请求限定到当前管理器离线启动的游戏。管理器与 `ringmods_items.dll` 使用独立的 V2 会话和共享映射，不兼容固定物品版，避免误发物品。整批输入先校验，再逐项请求，首次失败即停止；回执只计已调用条目，不等于验证到账，超时不自动重发。
- `items/src/lib.rs` 在游戏任务内检查在线模式、多人会话、传送或新周目请求、本地角色、物品管理器及物品和强化参数。不要把 `GameMan.simple_loading_screen` 用作加载中的信号：它只控制加载画面样式，在角色正常活动时也可能为真。

## 卡顿诊断

- Windows amd64 卡顿采集不需要独立程序。`diagnostics_windows.go` 启动同一程序的 `--stutter` 子进程，`main.go` 在初始化 Wails 前分派给 `internal/stutter`，使采集与窗口生命周期互相独立。
- `App.Launch` 在 ME3 启动后、等待返回前调用 `recordSession`，按本次启用的 DLL 位置传入日志来源。采集进程不依赖管理器窗口存活；启动采集失败不撤销游戏启动。
- `internal/stutter/analyzer_windows.go` 按游戏 PID 独占采集，用进程句柄判断退出，只结束自己的 PresentMon 会话。普通权限下不能假定 PresentMon 能检测目标退出。
- `threads_windows.go` 对齐显示时段和线程采样，按线程 ID 与创建时间对照窗口首尾。入口模块不等于执行栈，最早存活线程不一定是主线程，状态命中次数不是等待时长。模块查询失败和线程采样中断在报告中明确标注，旧报告不能补算线程证据。
- `timeline_windows.go` 将显示时间和现有日志对齐。角色卸载、加载就绪与地图开关是观察记录，不直接推断死亡、传送或某个 Mod 导致卡顿。缺失日志不代表没有动作。

## 数据和写入路径

管理器数据根为 `%LOCALAPPDATA%\RingMods`。加载配置、展示元数据和插件自身设置走不同写入路径：

- `unpack.go` 将输入写入受限目录；`import.go` 的 `Inspect`、`Install`、`Discard` 共享同一份暂存内容。新安装按预览令牌和组件索引注册。安装将目录移至 `mods/`，保存加载配置失败则清理本次移入的目录。
- `update.go` 的 `UpdateDLL` 接收预览中的单个组件或管理器已注册的停用新版，在锁内重新计算匹配并校验确认内容。更新前将当前清单备份到 `before-update.me3.bak`，替换旧条目的路径并移除已注册的新版重复项，沿用 ME3 其他字段。保存失败时还原本次迁移的别名和已注册新版的地图设置。
- `app.go` 的 `library` 按组件路径合并 `names.json` 与 `nexus.json`。`nexus.go` 的 `detectedLink`、`versionState` 和 `fetchPages` 分别负责识别来源、比较版本和查询 Nexus GraphQL；网络查询按页面 ID 去重，不占用整个配置写锁等待网络。
- `frontend/editor.js` 管理草稿；`visual.js` 与 `config-labels.js` 提供控件和参数说明，`config-fields.js` 按字符区间替换值，避免整文件重新序列化。`config.go` 从当前加载配置重新枚举可编辑文件，`SaveConfig` 复核内容摘要并在目标目录替换文件；`config-backups/` 按文件路径摘要存上一版。备份不是 ME3 配置快照。
