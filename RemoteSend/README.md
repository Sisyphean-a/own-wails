# RemoteSend · 发送到远程服务器

Windows 11 桌面工具：在新版右键菜单选择文件后，打开小窗口，通过 SFTP 发送到配置好的 SSH 服务器。主动启动程序进入服务器管理；两个窗口均按需运行，不设置托盘、开机启动或后台服务。

当前已有可构建的应用、原生 Shell 扩展和身份包。**身份包尚未签名安装，新版右键菜单还没有完成实际部署验收。不要将未签名 MSIX 当作可安装版本。**

## 打开管理窗口

构建后运行 `build/bin/RemoteSend.exe`，添加服务器和该服务器的常用目录。支持密码、私钥和带口令的私钥，服务器必须启用 SFTP。首次连接需要核对主机指纹。

管理窗口的“浏览远程目录”使用 SFTP 只读列目录：支持返回上级、登录目录、路径跳转和跨层级多选。点击“添加选中目录”只更新服务器表单，最后仍需保存配置；同一路径去重，手动添加继续保留。选择器关闭后释放浏览连接，不创建或修改远程目录。

发送窗口由右键扩展传递本次选择后打开；内部 `--request` 参数不是接收任意外部清单的公共导入入口。上传中关闭窗口需要确认取消；成功文件保留，未清理的远程临时路径会明确提示。

## 构建 Windows 产物

本包独立维护 Go、Node 和 C++ 工程。需要：

- Windows 11；本轮验证的构建架构为 x64。
- Go 1.26、Node.js/npm、Wails CLI v2.11.0。
- Visual Studio C++ 工具、CMake/CTest、Windows SDK（MakeAppx 和 SignTool）。
- 运行应用需要 WebView2 Runtime。
- 构建正式安装器还需要 PATH 中的 NSIS `makensis.exe` 和可信签名证书。

在本包目录执行：

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts/build.ps1
```

脚本先由 Wails 生成绑定并构建前端与应用，再运行 Go 测试、编译并测试 Shell DLL，最后打包稀疏身份包。可以从没有 `frontend/dist` 的状态构建；不要把前端构建与依赖它的 Go 嵌入检查并行执行。

产物位于 `build/bin/`：

| 文件 | 用途 |
| --- | --- |
| `RemoteSend.exe` | Wails 应用，直接打开为管理模式 |
| `RemoteSendShell.dll` | Windows 11 菜单的原生 COM 扩展 |
| `RemoteSend.Identity.msix` | 带外部位置的应用身份包；默认构建未签名 |
| `Register-Package.ps1` | 安装器使用的检查、注册与卸载脚本 |

## 签名和安装器

先确定正式发布身份。证书 Subject 必须与 `build/windows/AppxManifest.xml` 和 `build/windows/wails.exe.manifest` 中的 Publisher 一致；当前开发身份为 `CN=RemoteSend`，不能假设任意现有证书都可直接使用。正式发布后不要随意改变应用身份或 CLSID。

在当前用户证书存储中准备有私钥且受信任的证书，然后执行：

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts/build.ps1 -CertificateThumbprint <证书指纹> -Installer
```

生成的 `RemoteSend-Setup.exe` 按当前用户安装到 `%LOCALAPPDATA%\\Programs\\RemoteSend`。安装器不提权、不自动导入证书、不把失败注册替换为旧版右键菜单。升级和卸载前必须关闭本应用窗口。

只有安装经签名的身份包后，才能验证新版菜单。菜单缓存未刷新时重新打开资源管理器窗口或重新登录；程序不会擅自重启资源管理器。卸载移除程序及其身份注册，保留用户配置和凭据，不删除远程文件。

本轮没有提供生产签名材料，环境中也没有 NSIS；因此没有生成或验证正式安装器。ARM64 产物不能凭可交叉编译就声明通过，必须在匹配工具链和目标系统上单独验收。

## 检查代码

```powershell
npm --prefix frontend ci
npm --prefix frontend run build
go test -race ./...
go vet ./...
cmake -S shell -B build/shell-x64 -A x64
cmake --build build/shell-x64 --config Release
ctest --test-dir build/shell-x64 -C Release --output-on-failure
```

Go 测试使用临时目录和本机回环 SSH/SFTP 服务，不连接真实服务器，也不写真实 Windows 凭据。原生测试直接加载 DLL 验证 COM 接口、manifest CLSID、多选状态和释放，不执行系统菜单注册。

Go 绑定修改后运行 `wails generate module` 并重新构建前端，不手改 `frontend/wailsjs/`。IDE/gopls 请将 `RemoteSend/` 单独打开或加入工作区文件夹；仓库根目录不是本应用的 Go 模块，不必为了编辑器提示创建改变其他应用依赖选择的根 `go.work`。

## 数据与安全边界

- 普通配置与主机信任记录：`%LOCALAPPDATA%\\RemoteSend\\`，目录限制为当前用户。
- 密码、选择保存的私钥口令：Windows Credential Manager；普通配置和事件不携带秘密。
- 私钥文件保留原位；不修改用户原有 `.ssh/known_hosts`。
- 上传先写独立临时文件，确认完成后提交。覆盖要求确认且依赖服务器的安全替换扩展，不预先删除旧文件。
- 失败清理位置跨重试保留到本窗口结束，可统一查看和复制；不会因新任务结果覆盖而消失。
- 不自动重试、重连、切换协议或断点续传；不承诺与远端其他客户端的事务隔离。
- 进程异常终止可能留下未完成的远程临时文件或仅含路径的本地启动清单，不能当成成功或自动恢复上传。

首版不包含文件夹上传、目录同步、跳板机、代理、SSH Agent、任务历史或详细进度条。

## 发布前仍需完成

可信签名与 NSIS 安装器构建、Windows 11 真正的菜单/升级/卸载验收、真实 Windows 凭据和服务器验证、完整键盘/缩放与异常交互验收，以及一次由独立上下文或人工完成的安全审查。

需求边界见[需求文档](../docs/需求/发送到远程服务器.md)，后续验收入口见[技术交接](../docs/需求/发送到远程服务器.技术.md)。
