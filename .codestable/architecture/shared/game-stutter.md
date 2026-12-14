# 卡顿诊断 · shared:game-stutter

- RingMods 是启动入口。Windows amd64 发布时需将 `GameStutterAnalyzer.exe` 和 `RingMods.exe` 一起交付，前者由 `RingMods/wails.json` 的构建钩子生成，不是游戏 Mod 或共享 Wails 宿主。
- `App.Launch` 在 ME3 启动后、等待返回前调用 `recordSession`，按本次启用的 DLL 位置传入日志来源。采集进程不依赖管理器窗口存活；启动采集失败不撤销游戏启动。
- `GameStutterAnalyzer/main_windows.go` 按游戏 PID 独占采集，用进程句柄判断退出，只结束自己的 PresentMon 会话。普通权限下不能假定 PresentMon 能检测目标退出。
- `threads_windows.go` 对齐显示时段和线程采样，按线程 ID 与创建时间对照窗口首尾。入口模块不等于执行栈，最早存活线程不一定是主线程，状态命中次数不是等待时长。模块查询失败和线程采样中断在报告中明确标注，旧报告不能补算线程证据。
- `timeline_windows.go` 将显示时间和现有日志对齐。角色卸载、加载就绪与地图开关是观察记录，不直接推断死亡、传送或某个 Mod 导致卡顿。缺失日志不代表没有动作。
