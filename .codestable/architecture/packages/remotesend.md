# RemoteSend 包边界

范围：`package:remotesend`，目录 `RemoteSend/`。这是独立的 Windows 11 Wails 应用，不是 LanSync 的远程同步模式；只发送当前选择的文件，不接管目录同步或持续监控。

## 运行与集成

- 一个 EXE 有发送、管理两种启动模式。发送进程按本次选择独立创建；只有管理模式使用当前用户的单实例锁，不能误加全应用单实例而合并上传任务。
- 不设置开机启动、托盘或常驻任务代理。任务跟随窗口生命周期；关闭运行中的窗口需要取消确认，退出前释放连接并呈现清理残留。
- Windows 11 新菜单使用原生 `IExplorerCommand` DLL、稀疏 MSIX 身份包和外部安装位置；传统注册表菜单不能替代该契约。缺少可信签名或真实注册证据时不能声称菜单可用。
- 原生层只枚举选中项、写当前用户私有清单、启动 EXE。不得在菜单构建方法中连网，也不得把 SSH 密钥或上传业务放进 Shell 代码。
- 新包独立维护依赖与前端。Go 绑定由 Wails 生成；`frontend/wailsjs/` 不是手工接口真源。

代表入口：[`main.go`](../../../RemoteSend/main.go)、[`app.go`](../../../RemoteSend/app.go)、[`shell/command.cpp`](../../../RemoteSend/shell/command.cpp)、[`AppxManifest.xml`](../../../RemoteSend/build/windows/AppxManifest.xml)。

## 数据与外部副作用

- 配置与凭据分开：普通配置不能包含密码或私钥口令，Windows 凭据读取结果不能回传到页面；凭据/配置跨存储更新失败要恢复旧值或明确暴露部分失败。
- 主机信任属于本应用自己的记录；未知主机需要确认，已知指纹变化必须阻止连接并通过管理操作重新核对，不能添加忽略校验的降级。
- 上传以单文件结果为单位。局部错误继续，共享连接错误停止未开始的文件；不自动重试、重连或切换协议，重试不重新发送成功项。
- 未确认清理的远程副作用由窗口级列表持有，不能随重试或单文件结果替换而丢失原端点；退出前仍需呈现，不能把它误改成自动重连清理或后台历史任务。
- 覆盖不能先删除旧文件；先上传独占临时文件，提交前重检目标，确认后安全提交。服务器能力不足或提交结果不确定必须明确失败，不能通过危险回退模拟成功。
- 远程目录选择是管理窗口内的只读 SFTP 会话，不是新窗口或后台扫描器；按层级读取，选择只写入未保存表单，关闭选择器即释放浏览连接。不能为选择目录增加远程创建、删除或递归扫描副作用。
- 当前用户会话内的目标锁只协调可识别为相同连接与路径的本应用任务，不代表跨账号、路径别名、其他客户端或远端物理文件的全局锁。

所有者：[`internal/remotesend/config.go`](../../../RemoteSend/internal/remotesend/config.go)、[`connection.go`](../../../RemoteSend/internal/remotesend/connection.go)、[`browser.go`](../../../RemoteSend/internal/remotesend/browser.go)、[`transfer.go`](../../../RemoteSend/internal/remotesend/transfer.go)、[`platform_windows.go`](../../../RemoteSend/internal/remotesend/platform_windows.go)。这些规则用于防止把便捷发送工具扩成驻留同步服务，或为兼容服务器而牺牲远程旧文件与认证安全；普通字段和状态定义直接以代码为准。

## 验证边界

Go 测试通过稳定任务接口并使用本机 SSH/SFTP 服务验证关键副作用；Shell CTest 验证真实 DLL 的 COM 边界。两者均不能替代签名身份包在 Windows 11 的注册与资源管理器验收，也不能替代真实 Windows 凭据验证或独立安全审查。构建与实际部署是两个不同结论。
