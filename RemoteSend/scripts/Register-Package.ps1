param(
 [Parameter(Mandatory=$true)][ValidateSet('Check','Install','Uninstall')][string]$Action,
 [Parameter(Mandatory=$true)][string]$InstallDirectory,
 [ValidateSet('x64','arm64')][string]$Architecture = 'x64'
)
$ErrorActionPreference = 'Stop'
try {
 $directory = [IO.Path]::GetFullPath($InstallDirectory).TrimEnd('\')
 if ([Environment]::OSVersion.Version.Build -lt 22000) { throw '此应用需要 Windows 11。' }
 if ([Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant() -ne $Architecture) { throw '程序与原生扩展必须和系统架构一致。' }
 $running = @(Get-Process -Name RemoteSend -ErrorAction SilentlyContinue | Where-Object { $_.Path -and [IO.Path]::GetDirectoryName($_.Path) -eq $directory })
 if ($running.Count -gt 0) { throw '请先关闭发送窗口和管理窗口，再继续安装或卸载。' }
 if ($Action -eq 'Check') { exit 0 }
 . (Join-Path $PSScriptRoot 'classic.ps1')
 $script:classicMenuOwner='RemoteSend.NsisIntegration.v1'
 $previousClassic=Read-ClassicMenu
 if($previousClassic.state -eq 'external'){throw '经典菜单存在其他来源的同名注册，已停止。'}
 $packageName = 'RemoteSend.Desktop'
 $packagePath = Join-Path $directory 'RemoteSend.Identity.msix'
 Add-Type -AssemblyName System.IO.Compression.FileSystem
 $archive = [IO.Compression.ZipFile]::OpenRead($packagePath)
 try {
  $entry = $archive.GetEntry('AppxManifest.xml')
  if (-not $entry) { throw '身份包缺少 manifest。' }
  $reader = New-Object IO.StreamReader($entry.Open(), [Text.Encoding]::UTF8)
  try { [xml]$identity = $reader.ReadToEnd() } finally { $reader.Dispose() }
 } finally { $archive.Dispose() }
 if ($identity.Package.Identity.Name -ne $packageName) { throw '不是本应用的身份包，已停止操作。' }
 $publisher = [string]$identity.Package.Identity.Publisher
 if ([string]::IsNullOrWhiteSpace($publisher)) { throw '身份包缺少发布者。' }
 if ($Action -eq 'Install') {
  $signature = Get-AuthenticodeSignature -FilePath $packagePath
  if ($signature.Status -ne 'Valid') { throw "身份包签名不受信任：$($signature.Status)。不会自动导入证书或退回旧菜单。" }
  Add-AppxPackage -Path $packagePath -ExternalLocation $directory -ErrorAction Stop
  $installed = @(Get-AppxPackage -Name $packageName | Where-Object { $_.Publisher -eq $publisher })
  if ($installed.Count -eq 0) { throw '身份包注册后无法验证。' }
  try { Set-ClassicMenu $directory } catch { Restore-ClassicMenu $previousClassic;throw }
 } else {
  $installed = @(Get-AppxPackage -Name $packageName | Where-Object { $_.Publisher -eq $publisher })
  try {
   Remove-ClassicMenu
   foreach ($package in $installed) { Remove-AppxPackage -Package $package.PackageFullName -ErrorAction Stop }
  } catch { Restore-ClassicMenu $previousClassic;throw }
 }
 Notify-MenuChange
 Write-Output '新版与经典菜单操作已完成；若菜单缓存未刷新，请重新打开资源管理器窗口。'
 exit 0
} catch {
 Write-Error $_ -ErrorAction Continue
 exit 1
}
