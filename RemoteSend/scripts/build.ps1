param(
 [ValidateSet('x64','arm64')][string]$Architecture = 'x64',
 [string]$CertificateThumbprint = '',
 [ValidateRange(0,65535)][int]$PackageRevision = 0,
 [switch]$Portable,
 [switch]$Installer
)
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
$OutputEncoding = [Console]::OutputEncoding
Set-StrictMode -Version Latest
$root = Split-Path $PSScriptRoot -Parent
function Invoke-Checked([string]$Program,[string[]]$Arguments) {
 & $Program @Arguments
 if ($LASTEXITCODE -ne 0) { throw "$Program 失败，退出码 $LASTEXITCODE" }
}
Push-Location $root
try {
 $sdk = Get-ChildItem "${env:ProgramFiles(x86)}\Windows Kits\10\bin" -Directory | Where-Object { Test-Path (Join-Path $_.FullName 'x64\makeappx.exe') } | Sort-Object { [version]$_.Name } -Descending | Select-Object -First 1
 if (-not $sdk) { throw '缺少包含 MakeAppx 和 SignTool 的 Windows SDK。' }
 $makeappx = Join-Path $sdk.FullName 'x64\makeappx.exe'
 $signtool = Join-Path $sdk.FullName 'x64\signtool.exe'
 if ($Portable -and $Installer) { throw 'Portable 与 Installer 是不同产物，请分别构建。' }
 if (-not $Portable) {
  foreach ($name in @('bundle.json','publisher.cer','RemoteSendShell.dll','RemoteSend.Identity.msix')) {
   $generated=Join-Path $root ('internal/integration/payload/'+$name)
   if (Test-Path $generated) { Remove-Item -LiteralPath $generated -Force }
  }
 }
 if ($Installer -and -not $CertificateThumbprint) { throw '构建安装器前必须显式提供可信签名证书指纹。可先不加 -Installer 构建未签名产物。' }
 $goArch = if ($Architecture -eq 'x64') { 'amd64' } else { 'arm64' }
 $cmakeArch = if ($Architecture -eq 'x64') { 'x64' } else { 'ARM64' }
 # Rule: Wails 先生成绑定与前端资源，再编译依赖 go:embed 的根包测试。
 Invoke-Checked 'wails' @('build','-clean','-platform',"windows/$goArch")
 Invoke-Checked 'go' @('test','./...')
 Invoke-Checked 'cmake' @('-S','shell','-B',"build/shell-$Architecture",'-A',$cmakeArch)
 Invoke-Checked 'cmake' @('--build',"build/shell-$Architecture",'--config','Release')
 Invoke-Checked 'ctest' @('--test-dir',"build/shell-$Architecture",'-C','Release','--output-on-failure')
 Copy-Item "build/shell-$Architecture/Release/RemoteSendShell.dll" 'build/bin/RemoteSendShell.dll' -Force
 Copy-Item 'scripts/Register-Package.ps1' 'build/bin/Register-Package.ps1' -Force
 Copy-Item 'internal/integration/classic.ps1' 'build/bin/classic.ps1' -Force
 $payload = Join-Path $root 'build/package'
 if (Test-Path $payload) { Remove-Item $payload -Recurse -Force }
 New-Item $payload -ItemType Directory | Out-Null
 Copy-Item 'build/windows/Assets' $payload -Recurse
 [xml]$manifest = Get-Content 'build/windows/AppxManifest.xml' -Raw -Encoding UTF8
 $manifest.Package.Identity.ProcessorArchitecture = $Architecture
 $manifest.Package.Identity.Version = ((Get-Content 'wails.json' -Raw -Encoding UTF8 | ConvertFrom-Json).info.productVersion + ".$PackageRevision")
 $manifest.Save((Join-Path $payload 'AppxManifest.xml'))
 $identity = Join-Path $root 'build/bin/RemoteSend.Identity.msix'
 if ($CertificateThumbprint -and -not $Portable) {
  $cert = Get-Item "Cert:\CurrentUser\My\$CertificateThumbprint"
  if (-not $cert.HasPrivateKey -or $cert.Subject -ne $manifest.Package.Identity.Publisher) { throw '签名证书必须有私钥且 Subject 与两个 manifest 的 Publisher 一致。' }
  foreach ($file in @('build/bin/RemoteSend.exe','build/bin/RemoteSendShell.dll')) {
   Invoke-Checked $signtool @('sign','/sha1',$CertificateThumbprint,'/fd','SHA256','/tr','http://timestamp.digicert.com','/td','SHA256',$file)
  }
 }
 # Rule: 稀疏包的 EXE/DLL 位于外部位置，MakeAppx 不验证它们是否在载荷中。
 Invoke-Checked $makeappx @('pack','/d',$payload,'/p',$identity,'/o','/nv')
 if ($CertificateThumbprint -and -not $Portable) {
  Invoke-Checked $signtool @('sign','/sha1',$CertificateThumbprint,'/fd','SHA256','/tr','http://timestamp.digicert.com','/td','SHA256',$identity)
  Invoke-Checked $signtool @('verify','/pa',$identity)
 } else { Write-Warning '身份包尚未签名，不能声称已安装或能注册新版右键菜单。' }
 if ($Portable) {
  & (Join-Path $PSScriptRoot 'build-portable.ps1') -Architecture $Architecture -MakeAppx $makeappx -SignTool $signtool -PackageRevision $PackageRevision -CertificateThumbprint $CertificateThumbprint
 }
 if ($Installer) {
  $nsis = Get-Command makensis.exe -ErrorAction SilentlyContinue
  if (-not $nsis) { throw '缺少 NSIS：请安装并将 makensis.exe 加入 PATH。不会跳过后宣称安装器构建成功。' }
  $payloadDir = Join-Path $root 'build/bin'
  Invoke-Checked $nsis.Source @("/DAPP_ARCH=$Architecture","/DPAYLOAD=$payloadDir",'scripts/installer.nsi')
 }
} finally { Pop-Location }
