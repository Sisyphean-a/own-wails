# RemoteSend 包边界

范围：`package:remotesend`，目录 `RemoteSend/`。这是独立的 Windows 11 Wails 应用，不是 LanSync 的远程同步模式；按次发送当前选择的文件及文件夹树，或从服务器获取一个普通文件到当前本地目录；不接管目录同步或持续监控。

## 运行与集成

- 一个 EXE 有发送、获取、管理三种启动模式。发送和获取进程按本次右键独立创建；只有管理模式使用当前用户的单实例锁，不能误加全应用单实例而合并上传任务。
- 不设置开机启动、托盘或常驻任务代理。任务跟随窗口生命周期；关闭运行中的窗口需要取消确认，退出前释放连接并呈现清理残留。
- 同时提供 Windows 11 新版和经典菜单入口。新版使用原生 `IExplorerCommand` DLL、稀疏 MSIX 和外部安装位置；经典入口以当前用户 shell verb 及独立 CLSID 的 InprocServer32 复用同一 DLL。经典菜单只能进程内激活，不能直接复用新版的打包 COM 代理 CLSID；两者共用选区、私有清单和发送逻辑，不引入另一套命令行逐文件启动。缺少可信签名或真实注册证据时不能声称新版入口可用。
- 双菜单由同一安装/更新/移除事务管理；检测经典入口、归属和 DLL 位置，缺失提示修复；回滚恢复旧注册，未知来源的同名菜单或 COM 类不得覆盖。只写 RemoteSend 的注册项，不修改系统的经典/新版菜单覆盖设置，不为刷新菜单强制重启 Explorer。代表入口：[`classic.ps1`](../../../RemoteSend/internal/integration/classic.ps1)。
- 菜单集成属于管理窗口：启动只检测，显式确认后才信任内嵌公钥并安装、更新或移除。Portable 构建将已签名 DLL/MSIX 和公钥内嵌进 EXE；目标机不需要工具链或签名私钥。私钥只留构建机，不得为实现单文件分发而打包私钥或在目标机重新签名。
- RemoteSend 的「打包」指生成可分发的签名单文件发行版，必须使用 [`scripts/build.ps1 -Portable`](../../../RemoteSend/scripts/build.ps1)，确认 EXE 已签名且内嵌公钥证书与签名身份一致后，才交付 `build/bin/RemoteSend.exe`。普通 `wails build` 和不带参数的 `build.ps1` 仅用于开发验证；签名或载荷核验失败时报告失败，不交付同名普通构建产物。
- 部署文件验证使用内嵌公钥的定点信任：由系统 SIP 校验文件内容签名，独立核对指纹、代码签名用途和有效期；构建和安装共用 [`signature.ps1`](../../../RemoteSend/internal/integration/signature.ps1)。自签名身份包注册要求 LocalMachine/TrustedPeople 公钥信任，CurrentUser/TrustedPeople 不满足 AppX 部署服务的信任要求；不能把应用内签名验证通过当作 Windows 部署通过，也不能导入系统根证书或忽略签名错误。
- 内置部署拥有 RemoteSendPortable 目录和独立记录，不接管旧脚本/NSIS 等外部安装。检测和构建不导入任何信任；安装界面必须说明整机 TrustedPeople 影响并经用户确认和 UAC 才能导入公钥。提权只导入该公钥，部署和注册保持原登录用户；取消或失败不能继续。移除菜单保留公钥信任，不擅自影响其他用户。检测成功不等于实际菜单验收，注册/恢复失败不能隐瞒。
- 单安装版本约束不限制发送/获取窗口数量：管理窗口启动和刷新只读检测历史版本；显式 Cleanup 或成功提交 Install 后，核对部署记录、身份包、经典菜单引用与运行程序路径，再验签并清理已知旧文件及失效记录。清理与部署共用互斥锁，固定普通目录读取句柄，不跟随链接、不递归删除未知内容；当前版本损坏、归属不明或文件占用时保留并向界面报告，不能声称已只剩一个版本。注册失败发生在清理前并恢复旧版本；清理失败不回滚成功安装，不改配置、凭据或信任。代表入口：[`runtime.ps1`](../../../RemoteSend/internal/integration/runtime.ps1)、[`versions.ps1`](../../../RemoteSend/internal/integration/versions.ps1)。
- 空白处获取入口在新版 manifest 使用 Directory\Background 与独立打包 CLSID，经典菜单使用独立 InprocServer32 CLSID；通过 IObjectWithSite 的文件夹视图取得当前文件系统目录，仍写入一次性私有清单，以 --receive --request 启动；不把任意目录拼成可直接执行的命令。获取入口随发送入口一起检测、回滚与移除。默认保留两个入口；已知的 HKCU 强制经典菜单设置会使当前 Explorer 把两种获取入口列在同一菜单中，此时仅在确认经典 verb 归属本应用、处理器及 DLL 路径与当前部署一致后，由 [`command.cpp`](../../../RemoteSend/shell/command.cpp) 隐藏打包获取命令。只读检测，不修改系统覆盖设置，经典注册缺失或异常时不隐藏。
- 原生层只枚举选中项或当前文件夹、写当前用户私有清单、启动 EXE。不得在菜单构建方法中连网，也不得把 SSH 密钥或上传业务放进 Shell 代码。
- 新包独立维护依赖与前端。Go 绑定由 Wails 生成；`frontend/wailsjs/` 不是手工接口真源。

代表入口：[`main.go`](../../../RemoteSend/main.go)、[`app.go`](../../../RemoteSend/app.go)、[`shell/command.cpp`](../../../RemoteSend/shell/command.cpp)、[`AppxManifest.xml`](../../../RemoteSend/build/windows/AppxManifest.xml)、[`internal/integration/`](../../../RemoteSend/internal/integration/)。

## 内部职责

- 前端 [`operations.ts`](../../../RemoteSend/frontend/src/operations.ts) 统一拥有上传/浏览快照路由、同一操作的版本比较、当前挑战、浏览打开/释放与关闭失败重试；[`useOperations.ts`](../../../RemoteSend/frontend/src/useOperations.ts) 负责 Wails 订阅、窗口关闭通知和页面生命周期释放。`App.tsx` 只组合表单与用户动作，`DirectoryPicker.tsx` 只维护目录展示和选择；不能把浏览连接的释放顺序重新交回页面组件。
- [`transfer.go`](../../../RemoteSend/internal/remotesend/transfer.go) 拥有任务生命周期与串行挑战；[`batch.go`](../../../RemoteSend/internal/remotesend/batch.go) 负责有界调度、连接复用及任务级重连预算；[`commit.go`](../../../RemoteSend/internal/remotesend/commit.go) 集中单文件安全提交、未知提交的只读核实、重试证据恢复及清理记录更新。提交证据是 `File` 的私有按值状态，不能泄漏到批量调度或 Wails 契约；本地来源身份与链接授权仍由 `local_source.go` 独立负责。
- [`events.go`](../../../RemoteSend/internal/remotesend/events.go) 与 [`progress.go`](../../../RemoteSend/internal/remotesend/progress.go) 拥有上传增量进度：只对变化文件更新任意精度字节统计，完整列表在初始、扫描替换、终态和主动快照时发送；普通文件状态及字节每 200ms 合并，任务首次多块写确认立即可见，挑战和任务状态立即送达。差量携带 baseRevision、fileUpdates，前端 `operations.ts` 按版本合并，缺失前序时查询完整快照，查询失败显式呈现；旧操作回包不能覆盖新任务。

- [`receive.go`](../../../RemoteSend/internal/remotesend/receive.go) 拥有单文件获取会话：浏览与下载共用一个已认证连接，只接受当前已列出的普通文件，结束即释放；[`download_windows.go`](../../../RemoteSend/internal/remotesend/download_windows.go) 固定接收目录句柄，以相对子项排他创建临时文件，拒绝本地目录/重解析点同名目标，使用句柄重命名提交，不先删除旧文件。

## 数据与外部副作用

- 配置与凭据分开：普通配置不能包含密码或私钥口令，Windows 凭据读取结果不能回传到页面；凭据/配置跨存储更新失败要恢复旧值或明确暴露部分失败。
- 配置迁移仅限无未保存修改、无活动操作的管理窗口。本地完整迁移默认免密，保存前明确提示含明文凭据；普通 JSON 仅分享无凭据配置。可选加密导出与强制加密云同步使用独立密码、Argon2id 和 AES-GCM。私钥文件须显式选入。旧版追加会重建 ID，因此本地导入还按登录目标匹配、预选覆盖并合并同名旧副本；跳过不删除，文件缺密码时保留同一账号的本机密码。不得将凭据回传预览，主机信任及发送历史仍留在本机。稳定同步标识与本机凭据键分离，登录目标变化不继承旧凭据；锁内重查预览、校验合并容量，提交失败回滚凭据。入口：[archive.go](../../../RemoteSend/internal/remotesend/archive.go)、[sync_apply.go](../../../RemoteSend/internal/remotesend/sync_apply.go)。
- [sync_plan.go](../../../RemoteSend/internal/remotesend/sync_plan.go) 以本机 DPAPI 基线、当前配置和云端密文做三方合并，删除和冲突须人工确认。自动同步由用户在当前管理窗口开启，不引入常驻服务。复用 [GistSync 快照客户端](gist-sync.md)，不参与配置集清单。云端与本机不是原子事务，写前重查、写后核验；撤销仅恢复本机。
- 本机 SSH 私钥自动发现只定位当前用户 `.ssh` 下的常用文件，返回路径，不读取/回传密钥内容，不解析 SSH config 或使用 Agent；已有或手动路径优先，多个候选由用户选择，不能自动轮流认证或自动保存。代表入口：[`privatekeys.go`](../../../RemoteSend/internal/remotesend/privatekeys.go)、[`PrivateKeyField.tsx`](../../../RemoteSend/frontend/src/PrivateKeyField.tsx)。
- 主机信任属于本应用自己的记录；未知主机需要确认，已知指纹变化必须阻止连接并通过管理操作重新核对，不能添加忽略校验的降级。
- 文件夹在发送开始后异步扫描，保留顶层名称、相对路径和空目录，重叠逻辑选区去重；不同别名指向同一目录仍各自保留，不能按物理目标全局去重而丢失选区结构。只按需创建/复用目录，不删除远端额外内容；取消保留已成功文件和新建目录，不承诺整批事务。代表入口：[`scan.go`](../../../RemoteSend/internal/remotesend/scan.go)。
- 发送时自动扫描本地目录联接和目录符号链接，仅发现链接映射时通过 `local_links` 挑战统一展示实际位置与选区外标记。跟随选项每次默认勾选，不等于授权；取消勾选仅跳过依赖链接的待发送项，不重新扫描；用户确认后才为该任务建立或取用上传连接、写入。链接上传为普通内容并保留逻辑名称，不创建远端链接，不保存授权；文件符号链接和其他重解析点仍拒绝，普通文件硬链接不保留链接关系。远端子目录始终逐级 Lstat，不能沿链接写入。
- 本地来源解析涵盖父级和链接目标中的链接，按活动目录文件标识检测循环；扫描固定规范位置、卷/文件标识和链接映射，读取从实际句柄核对位置与标识，目录句柄枚举，上传前及链接文件提交前重检。失效/改向/替换明确失败；手动或网络重试不得重新授权新目标，显式再次发送或重新右键才重新扫描与确认。该保护避免误传其他位置，不承诺文件系统快照；普通文件仍检查上传前后大小和时间。代表入口：[`local_source.go`](../../../RemoteSend/internal/remotesend/local_source.go)、[`commit.go`](../../../RemoteSend/internal/remotesend/commit.go)。
- 上传仍以逐项结果为单位并复用一个连接。目录和不超过 256KiB 的普通文件共享 8 个动态并发位置，等待父目录及前一个同名目标处理完后即可调度，避免目录交错时小文件退化为串行；大文件独占窗口。单文件按顺序读取与计算 SHA-256，以最多 16 个 32KiB 在途请求按偏移写入，仅统计已确认字节，所有写入退出后才校验或提交。冲突挑战串行呈现，其他在途项可继续；网络断线先取消并等待同组全部写入和挑战退出，再消耗一次整任务重连预算，成功/跳过项不重发。每个任务的网络重连预算为 3 次（1/2/4 秒，可取消），只恢复未完成项，从文件头重传；已成功和跳过项不能重发。认证、身份、权限错误不重试，不切换协议；目录浏览不纳入自动恢复。认证材料仅在本次上传任务内存中复用，结束即释放。发送窗口允许保留原选区、修改目标并显式再次发送：每次建立新任务，重新扫描并确认本地链接，不继承上次成功/跳过结果；重试仍固定上次目标与扫描授权。为避免同服务器反复认证，成功结束的上传在窗口内仅保留一条已认证连接；连接身份/认证配置不变时复用，取用时重检本应用主机信任，每次任务重新解析目标根目录。切换连接参数后发送、取消及退出释放旧连接；失效连接走原重连预算，不缓存跨任务认证材料、不后台保活。代表入口：[`batch.go`](../../../RemoteSend/internal/remotesend/batch.go)、[`connection.go`](../../../RemoteSend/internal/remotesend/connection.go)。
- 提交回包丢失保留本次内容 SHA-256 与可能残留的随机临时位置；重连后只读核对目标类型、大小、摘要和临时文件消失，匹配才确认成功。不能仅凭大小认定成功，不能为核实结果创建目录或盲目重写未知提交。无法确认时保持 COMMIT_UNKNOWN；只协调可识别的本应用任务，不承诺与其他客户端全局隔离。
- 未确认清理的远程副作用由窗口级列表持有，不能随重试或单文件结果替换而丢失原端点；退出前仍需呈现；不单独为历史残留自动重连清理，不做后台历史任务。
- 覆盖不能先删除旧文件；先上传独占临时文件，提交前重检目标，确认后安全提交。服务器能力不足或提交结果不确定必须明确失败，不能通过危险回退模拟成功。
- 远程目录选择复用只读 SFTP 会话：管理窗口跨层级多选加入未保存常用目录，发送窗口单选直接用于发送。发送浏览只从 Store 按 ID 取得已保存服务器；两个模式均按层级读取、关闭即释放，不创建、删除或递归扫描远程目录。上传/测试与浏览使用独立 Engine 保留上传结果、清理残留和重试，operationId 路由挑战与取消；两种操作不得同时启动。
- 发送位置独立记忆上次服务器及每个服务器的目录，不修改常用目录表单或保存秘密。使用与配置相同的跨进程锁，锁内重读合并并原子替换，不能用单窗口旧快照覆盖其他目标的选择；损坏记录不静默覆盖。恢复先验证服务器仍存在，历史目录优先于默认目录，不自动连接或发送。代表入口：[`selection.go`](../../../RemoteSend/internal/remotesend/selection.go)。
- 获取窗口只从 Store 按 ID 取得保存的服务器，不信任页面连接字段；本地接收目录来自 Shell 私有请求而非页面。只读远端，文件目录用于导航、符号链接与特殊文件禁用；远端列出/打开/读后核对类型、规范位置、大小与时间，不能宣称远端文件系统快照或端到端摘要校验。Windows 保留名、路径分隔符、ADS、尾随点/空格等文件名拒绝，不自动执行下载内容。
- 获取先写同目录独占随机临时文件，完成长度与远端前后状态核对、Sync 后才安全重命名；存在本地普通文件需明确覆盖确认，没有授权不能覆盖。取消/断线不提交，清理失败的本地路径由窗口级 LocalCleanup 保存，重新连接不能抹去，退出前提醒；获取不自动重连或断点续传。手动重试绑定本窗口失败任务、原服务器与接收目录，重新认证、复核远端文件并再次询问覆盖；只读或占用冲突可另存不覆盖的副本。
- 当前用户会话内的目标锁只协调可识别为相同连接与路径的本应用任务，不代表跨账号、路径别名、其他客户端或远端物理文件的全局锁。

所有者：[`internal/remotesend/config.go`](../../../RemoteSend/internal/remotesend/config.go)、[`connection.go`](../../../RemoteSend/internal/remotesend/connection.go)、[`browser.go`](../../../RemoteSend/internal/remotesend/browser.go)、[`commit.go`](../../../RemoteSend/internal/remotesend/commit.go)、[`platform_windows.go`](../../../RemoteSend/internal/remotesend/platform_windows.go)。这些规则用于防止把便捷发送工具扩成驻留同步服务，或为兼容服务器而牺牲远程旧文件与认证安全；普通字段和状态定义直接以代码为准。

## 验证边界

Go 测试通过稳定任务接口并使用本机 SSH/SFTP 服务验证关键副作用；Shell CTest 验证真实 DLL 的 COM 边界。两者均不能替代签名身份包在 Windows 11 的注册与资源管理器验收，也不能替代真实 Windows 凭据验证或独立安全审查。构建与实际部署是两个不同结论。
