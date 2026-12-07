# RemoteSend · 发送到远程服务器

Windows 11 文件发送工具：选中文件，在新版或经典右键菜单选择“发送到远程服务器”，再选择 SSH/SFTP 服务器及目标目录。应用按需打开，不设置托盘、开机启动或后台上传服务。

## 只带一个 EXE 到另一台电脑

使用单文件发行版 `RemoteSend.exe`，无需携带 DLL、MSIX、证书文件或脚本，也不需要目标电脑安装 Go、Node、Visual Studio、Windows SDK 或 NSIS。

1. 打开 EXE，管理界面顶部自动检测“文件右键菜单”。检测不会自动导入证书或注册。
2. 未安装时点击“安装右键菜单”，核对证书指纹和整机信任说明后点击“同意并继续安装”。
3. 首次安装弹出 Windows 管理员确认，仅将内嵌公钥证书导入本机“受信任人”（LocalMachine/TrustedPeople）；这是自签名身份包的 Windows 安装前提，影响本机所有用户。取消确认即停止。
4. 公钥信任已有或确认完成后，以原登录用户释放菜单资源、复制程序并注册。不需要以管理员运行整个应用。
5. 重新右键文件即可使用“发送到远程服务器”。新版和经典菜单同时注册，保留你的系统菜单样式；多选文件只打开一个发送窗口。若旧窗口缓存未刷新，重新打开资源管理器窗口；程序不会擅自重启资源管理器。

安装后可从开始菜单“RemoteSend”打开管理界面。把原 EXE 移走不会破坏菜单：注册使用的是 `%LOCALAPPDATA%\Programs\RemoteSendPortable\versions\<编号>` 中的副本。

新版本仍只带一个 EXE：打开后检测到旧版本会提供“更新右键菜单”。文件或信任缺失时提供修复；“移除菜单”同时移除新版身份包、经典入口及其 COM 注册和快捷方式，保留服务器配置、密码、程序文件与公钥信任。旧版本文件保留供恢复，不递归删除未知内容。

如果检测到其他安装方式的同名身份包，先使用原安装方式移除注册，应用不会接管不属于自己的安装。域策略可能禁止证书信任或包安装，失败会在界面明确显示，不降级到旧菜单。

运行环境需要 Windows 11、匹配架构和 WebView2 Runtime；Windows 缺少 WebView2 时按启动提示安装。当前验证的发行架构为 x64，ARM64 必须单独构建和真机验收。

自签名包只加入当前用户 TrustedPeople 会导致 Windows 注册失败（0x800B0109）；新版已提供明确确认后的本机 TrustedPeople 公钥信任入口，不添加根证书。已在本机完成签名包注册和升级，并通过 Windows Shell 枚举验证经典菜单单选、多选入口和真实发送窗口启动。**新版菜单视觉展示、真实卸载及其他电脑仍待验收**。证书为自签名开发证书，不等同于公共 CA 认可的正式发行身份。

## 配置服务器和常用目录

管理界面点击“新增服务器”，填写名称、主机、SSH 端口、用户名和认证方式。支持密码、私钥及带口令私钥，服务器必须启用 SFTP。

选择“SSH 私钥”后，自动检查当前用户 `.ssh` 下的 `id_ed25519`、`id_rsa`、`id_ecdsa`、`id_dsa`。只有一把且路径为空时自动填入；多把时显示列表供选择，已有路径和手动输入保留。自定义名称或其他目录的私钥仍可用“选择文件”；请选择不带 `.pub` 的私钥。检测只定位文件，连接时才读取密钥内容，填入路径后仍需保存配置。

若希望保存密码或私钥口令，勾选“保存到 Windows 凭据管理器”后保存。保存后不回显旧密码，输入框显示“已保存，留空保持不变”。不勾选则连接时按需输入。首次连接需要核对服务器指纹。

“浏览远程目录”提供只读 SFTP 浏览：返回上级、登录目录、路径跳转及跨层级多选。“添加选中目录”将结果去重加入当前服务器表单，最后仍需“保存配置”；取消选择不改配置，关闭后释放连接。保留手动添加，不创建或删除远程目录。

发送窗口由右键选中文件打开，默认恢复上次服务器及对应目录，每台服务器分别记住路径。没有历史时用服务器的默认目录。目标目录旁的“浏览远程目录”可直接只读浏览，进入目标位置后点“使用当前目录”，不需要提前配置常用目录；取消保留原路径。选中的路径作为下次发送位置保存，不会自动加入常用目录。未保存的密码或私钥口令会按需询问。

上传中关闭需确认取消；已成功文件保留，未清理的远程临时位置跨重试保留，可统一查看、复制并在退出前提醒。

## 构建单文件发行版

只在构建机需要 Go 1.26、Node/npm、Wails CLI v2.11.0、Visual Studio C++ 工具、CMake/CTest 与 Windows SDK。进入本包执行：

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts/build.ps1 -Portable
```

最终交付文件只有 `build/bin/RemoteSend.exe`。脚本先构建和测试 UI、Go 及 Shell DLL，再签名 DLL/MSIX、内嵌载荷并第二次构建和签名 EXE，避免把 EXE 自身循环打包。

- 构建机专用签名私钥存 CurrentUser/My，不可导出；目标电脑和 EXE 只接收公钥。
- 专用证书在 `build/portable-state.json` 中按指纹记录并复用，包修订号递增。该记录是本机构建产物，不提交 Git。
- 内嵌生成物位于 `internal/integration/payload/`，被忽略；必须通过 Portable 流程重新生成，不能依赖其他电脑上的缓存。
- 构建机不自动导入 TrustedPeople 或注册菜单。目标电脑只有用户在应用里确认安装并通过 UAC 后才导入本机公钥信任；不导入根证书、私钥，不自动撤销可能仍被其他用户使用的公钥信任。
- 发行文件、DLL 和身份包共用一个签名身份，载荷记录 SHA-256；运行前校验载荷，注册时检查签名与指纹。

可以通过 `-CertificateThumbprint <指纹>` 指定已有的 `CN=RemoteSend` 代码签名证书。正式发布证书的 Subject 需与两个 manifest 的 Publisher 一致；发行后稳定维护包身份及 CLSID。

## 源码调试及可选正式安装器

普通源码构建不内嵌发行载荷，不创建证书，不注册菜单；界面明确提示没有单文件集成资源：

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts/build.ps1
```

需要源码调试时，在本包运行 `wails dev`。Go 桥接修改后由 Wails 重新生成 `frontend/wailsjs/`，不手改生成物。IDE 请单独打开本包或加入工作区文件夹；不需要为 gopls 提示增加根级 go.work。

原 NSIS 正式安装器仍是可选发行路线，要求构建机安装 NSIS 及准备可信正式证书：

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts/build.ps1 -CertificateThumbprint <证书指纹> -Installer
```

原先的 install-local/unregister-local 入口已由应用内集成替代，不再维护目标电脑自行构建和签名的另一套流程。

## 检查与数据边界

```powershell
npm --prefix frontend ci
npm --prefix frontend run build
go test -race ./...
go vet ./...
cmake -S shell -B build/shell-x64 -A x64
cmake --build build/shell-x64 --config Release
ctest --test-dir build/shell-x64 -C Release --output-on-failure
```

前端 dist 重建不能与 Go 根包的嵌入编译并行。Go 上传测试使用回环 SSH/SFTP 和临时目录，不连接生产服务器；原生测试直接加载 DLL，不注册菜单。

普通配置、主机信任记录、集成载荷缓存在 `%LOCALAPPDATA%\RemoteSend\`；秘密使用当前用户 Windows Credential Manager，SSH 私钥保持原位置，不修改用户已有 `.ssh/known_hosts`。菜单部署不删除这些用户数据。

安装/更新使用新版本目录，记录原子替换并保留上一记录；经典菜单使用独立 COM 类，复用同一个 DLL 的文件选择与发送逻辑，只写入本应用的当前用户注册项。失败尝试恢复前次身份包和经典菜单，恢复失败仍明确显示，不能报告成功。异常退出可能保留诊断文件、部署版本或上传临时文件，不自动后台恢复任务。

首版不包含文件夹上传、目录同步、跳板机、代理、SSH Agent、断点续传、任务历史或详细进度条。完整键盘/缩放与真实服务器验证、Windows 新版菜单验收及独立安全审查仍需完成。

需求见[需求文档](../docs/需求/发送到远程服务器.md)，接口和验收入口见[技术交接](../docs/需求/发送到远程服务器.技术.md)。
