param(
 [Parameter(Mandatory=$true)][ValidateSet('Status','Install','Remove','Cleanup')][string]$Action,
 [Parameter(Mandatory=$true)][string]$PayloadDirectory,
 [Parameter(Mandatory=$true)][string]$SourceExecutable,
 [Parameter(Mandatory=$true)][int]$OwnerProcessID
)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
Import-Module (Join-Path $PSHOME 'Modules/Microsoft.PowerShell.Security/Microsoft.PowerShell.Security.psd1') -ErrorAction Stop
[Console]::OutputEncoding = New-Object Text.UTF8Encoding($false)
$OutputEncoding = [Console]::OutputEncoding
$deployRoot = Join-Path $env:LOCALAPPDATA 'Programs\RemoteSendPortable'
$statePath = Join-Path $deployRoot 'deployment.json'
$mutex = $null
$locked = $false
. (Join-Path $PSScriptRoot 'trust.ps1')
. (Join-Path $PSScriptRoot 'classic.ps1')
. (Join-Path $PSScriptRoot 'signature.ps1')
. (Join-Path $PSScriptRoot 'versions.ps1')
$shortcutPath = Get-IntegrationShortcutPath
function Get-SHA256([string]$Path){$stream=[IO.File]::OpenRead($Path);$hash=[Security.Cryptography.SHA256]::Create();try{return ([BitConverter]::ToString($hash.ComputeHash($stream))).Replace('-','').ToLowerInvariant()}finally{$hash.Dispose();$stream.Dispose()}}
function Assert-PlainPath([string]$Path) {
 $entry = [IO.Path]::GetFullPath($Path)
 while ($entry) {
  if (Test-Path -LiteralPath $entry) {
   $info = Get-Item -LiteralPath $entry -Force
   if ($info.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw "部署位置不能为链接：$entry" }
  }
  $parent = Split-Path $entry -Parent
  if ($parent -eq $entry) { break }
  $entry = $parent
 }
}
function Read-State {
 if (-not (Test-Path -LiteralPath $statePath)) { return $null }
 $state = Get-Content -LiteralPath $statePath -Raw -Encoding UTF8 | ConvertFrom-Json
 if ($state.schemaVersion -ne 1 -or $state.packageName -ne 'RemoteSend.Desktop') { throw '菜单集成记录损坏，请保留文件并修复后重试。' }
 $path = [IO.Path]::GetFullPath([string]$state.directory)
 if ([IO.Path]::GetDirectoryName($path) -ne (Join-Path $deployRoot 'versions')) { throw '菜单集成记录指向应用目录之外。' }
 $id = [guid]::Empty
 if (-not [guid]::TryParse([IO.Path]::GetFileName($path),[ref]$id)) { throw '菜单集成目录编号无效。' }
 Assert-PlainPath $path
 return $state
}
function Write-State($State) {
 $temp = Join-Path $deployRoot ('.state-' + [guid]::NewGuid().ToString('N'))
 try {
  [IO.File]::WriteAllText($temp,($State | ConvertTo-Json -Depth 4),(New-Object Text.UTF8Encoding($false)))
  if (Test-Path -LiteralPath $statePath) { [IO.File]::Replace($temp,$statePath,($temp + '.previous')) }
  else { [IO.File]::Move($temp,$statePath) }
 } finally { if (Test-Path -LiteralPath $temp) { Remove-Item -LiteralPath $temp -Force } }
}
function Own-Packages { return @(Get-AppxPackage -Name 'RemoteSend.Desktop' | Where-Object { $_.Publisher -eq 'CN=RemoteSend' }) }
function Get-Status {
 $packages = @(Own-Packages)
 $saved = Read-State
 $trusted = Test-MachinePublisherTrust $bundle.certificateThumbprint
 $classic = Read-ClassicMenu
 $result = [ordered]@{state='not_installed';message='尚未安装新版与经典右键菜单';installedVersion='';directory='';canInstall=$true;canRemove=$false}
 if ($classic.state -eq 'external') {
  $result.state='external';$result.message='经典菜单存在其他来源的同名入口，请先使用原方式移除';$result.canInstall=$false
  return $result
 }
 if ($classic.state -eq 'owned') { $result.state='repair';$result.message='菜单身份尚未注册，经典入口需要修复或移除';$result.canRemove=$true }
 if ($packages.Count -gt 0) {
  if ($packages.Count -ne 1 -or -not $saved -or $packages[0].PackageFamilyName -ne $saved.packageFamilyName) {
   $result.state='external';$result.message='检测到其他方式安装的 RemoteSend，请先使用原安装方式移除菜单注册';$result.canInstall=$false;$result.canRemove=$false
   return $result
  }
  $result.installedVersion=[string]$packages[0].Version
  $result.directory=[string]$saved.directory
  $result.canRemove=$true
  if ([version]$packages[0].Version -gt [version]$bundle.version) { $result.state='newer';$result.message='本机已安装更新版本，请使用更新的 RemoteSend';$result.canInstall=$false;return $result }
  $filesOK = (Test-Path (Join-Path $saved.directory 'RemoteSend.exe')) -and (Test-Path (Join-Path $saved.directory 'RemoteSendShell.dll')) -and (Test-Path (Join-Path $saved.directory 'RemoteSend.Identity.msix'))
  if (-not $filesOK -or -not $trusted) { $result.state='repair';$result.message='菜单集成文件或证书信任缺失，需要修复';return $result }
  if ([version]$packages[0].Version -lt [version]$bundle.version) { $result.state='update';$result.message='可更新右键菜单集成';return $result }
  if (-not (Test-ClassicMenu $saved.directory)) { $result.state='repair';$result.message='经典右键菜单入口缺失或配置不同，需要修复';return $result }
  $sourceHash = Get-SHA256 $SourceExecutable
  $installedHash = Get-SHA256 (Join-Path $saved.directory 'RemoteSend.exe')
  if ($sourceHash -ne $installedHash) { $result.state='repair';$result.message='当前程序与已安装版本不同，可更新本机集成';return $result }
  foreach ($name in @('RemoteSendShell.dll','RemoteSend.Identity.msix')) {
   if ((Get-SHA256 (Join-Path $saved.directory $name)) -ne $bundle.hashes.$name) { $result.state='repair';$result.message='已安装的菜单集成文件校验失败，可修复';return $result }
  }
  $result.state='installed';$result.message='新版与经典右键菜单均已注册';$result.canInstall=$false
 }
 return $result
}
function Get-VersionProtection($Saved) {
 $protected=New-Object Collections.Generic.List[string]
 $protected.Add([IO.Path]::GetDirectoryName([IO.Path]::GetFullPath($SourceExecutable)))
 $reason=''
 if(-not $Saved){$reason='没有有效的当前版本记录，请先安装或修复菜单'}
 else {
  $packages=@(Own-Packages)
  $classic=Read-ClassicMenu
  if($packages.Count -eq 0 -and $classic.state -eq 'missing'){}
  elseif($packages.Count -ne 1 -or $packages[0].PackageFamilyName -ne $Saved.packageFamilyName -or [string]$packages[0].Version -ne [string]$Saved.version -or -not (Test-ClassicMenu $Saved.directory)){$reason='菜单注册与当前版本记录不一致，请先修复菜单再清理'}
 }
 foreach($process in @(Get-Process -Name RemoteSend,RemoteSend-dev -ErrorAction SilentlyContinue)){
  try {
   if(-not $process.Path){throw '无法取得程序路径'}
   $protected.Add([IO.Path]::GetDirectoryName([IO.Path]::GetFullPath($process.Path)))
  } catch {$reason='无法核对运行中程序的位置，请关闭其他 RemoteSend 窗口后重试'}
 }
 return [pscustomobject]@{safe=($reason -eq '');reason=$reason;directories=$protected.ToArray()}
}
function Get-FullStatus {
 param([object[]]$CleanupErrors=@())
 $result=Get-Status
 $saved=Read-State
 $protection=Get-VersionProtection $saved
 $current=if($saved){[string]$saved.directory}else{''}
 try {$inventory=Get-DeploymentVersionInventory -Root $deployRoot -CurrentDirectory $current -ProtectedDirectories $protection.directories -CertificatePath (Join-Path $PayloadDirectory 'publisher.cer') -Thumbprint $bundle.certificateThumbprint}
 catch {$inventory=[pscustomobject]@{total=0;obsolete=0;bytes=0;candidates=@();issues=@([pscustomobject]@{path=$deployRoot;message=$_.Exception.Message})}}
 $issues=@($inventory.issues)+@($CleanupErrors)
 if($inventory.obsolete -gt 0 -and -not $protection.safe){$issues+=@([pscustomobject]@{path=$deployRoot;message=$protection.reason})}
 $result.versionCount=$inventory.total
 $result.oldVersionCount=$inventory.obsolete
 $result.cleanupBytes=[string]$inventory.bytes
 $result.canCleanup=$protection.safe -and $inventory.candidates.Count -gt 0
 $result.cleanupIssues=@($issues|Sort-Object -Property path,message -Unique)
 return $result
}
function Invoke-VersionCleanup {
 $saved=Read-State
 $protection=Get-VersionProtection $saved
 if(-not $protection.safe){throw $protection.reason}
 return Remove-DeploymentOldVersions -Root $deployRoot -CurrentDirectory $saved.directory -ProtectedDirectories $protection.directories -CertificatePath (Join-Path $PayloadDirectory 'publisher.cer') -Thumbprint $bundle.certificateThumbprint
}
try {
 if ([Environment]::OSVersion.Version.Build -lt 22000) { throw '右键菜单集成需要 Windows 11。' }
 $bundle = Get-Content -LiteralPath (Join-Path $PayloadDirectory 'bundle.json') -Raw -Encoding UTF8 | ConvertFrom-Json
 $architecture = [Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant()
 if ($architecture -ne $bundle.architecture) { throw "请使用与系统架构 $architecture 匹配的 RemoteSend。" }
 Assert-PlainPath $deployRoot
 if ($Action -eq 'Status') { Get-FullStatus | ConvertTo-Json -Depth 6 -Compress; exit 0 }
 $sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
 $mutex = New-Object Threading.Mutex($false,('Local\RemoteSend.PortableIntegration.' + $sid))
 try { $locked = $mutex.WaitOne(0) } catch [Threading.AbandonedMutexException] { $locked = $true }
 if (-not $locked) { throw '另一个窗口正在处理菜单集成，请稍后刷新。' }
 $before = Get-Status
 $previous = Read-State
 $previousClassic = Read-ClassicMenu
 if ($Action -eq 'Cleanup') {
  $cleanupErrors=@(Invoke-VersionCleanup)
  Get-FullStatus -CleanupErrors $cleanupErrors | ConvertTo-Json -Depth 6 -Compress
  exit 0
 }
 if ($Action -eq 'Remove') {
  if (-not $before.canRemove) { throw '没有属于本程序的菜单注册可移除。' }
  try {
   Remove-ClassicMenu
   foreach ($package in @(Own-Packages)) { Remove-AppxPackage -Package $package.PackageFullName -ErrorAction Stop }
  } catch {
   $failure=$_.Exception.Message
   try { Restore-ClassicMenu $previousClassic } catch { $failure += "；恢复经典菜单失败：$($_.Exception.Message)" }
   throw $failure
  }
  if ($previous -and (Test-Path -LiteralPath $shortcutPath)) {
   $shell = New-Object -ComObject WScript.Shell
   $link = $shell.CreateShortcut($shortcutPath)
   if ($link.TargetPath -eq (Join-Path $previous.directory 'RemoteSend.exe')) { Remove-Item -LiteralPath $shortcutPath -Force }
  }
  Notify-MenuChange
  Get-FullStatus | ConvertTo-Json -Depth 6 -Compress
  exit 0
 }
 if (-not $before.canInstall) { if ($before.state -eq 'installed') { Get-FullStatus | ConvertTo-Json -Depth 6 -Compress; exit 0 };throw $before.message }
 # Rule: 不终止用户任务；本次管理进程允许继续运行，部署到全新版本目录。
 $other = @(Get-Process -Name RemoteSend,RemoteSend-dev -ErrorAction SilentlyContinue | Where-Object { $_.Id -ne $OwnerProcessID })
 if ($other.Count) { throw '请先关闭其他发送窗口，再安装或更新菜单。' }
 $public = New-Object Security.Cryptography.X509Certificates.X509Certificate2((Join-Path $PayloadDirectory 'publisher.cer'))
 try {
  if ($public.HasPrivateKey -or $public.Subject -ne 'CN=RemoteSend' -or $public.Thumbprint -ne $bundle.certificateThumbprint -or $public.NotBefore -gt (Get-Date) -or $public.NotAfter -le (Get-Date)) { throw '内嵌发布证书无效、已过期或包含私钥。' }
 } finally { $public.Dispose() }
 foreach ($file in @((Join-Path $PayloadDirectory 'RemoteSend.Identity.msix'),(Join-Path $PayloadDirectory 'RemoteSendShell.dll'),$SourceExecutable)) {
  Assert-DeploymentSignature -Path $file -CertificatePath (Join-Path $PayloadDirectory 'publisher.cer') -ExpectedThumbprint $bundle.certificateThumbprint
 }
 # Effect: AppX 部署要求本机公钥信任；仅此步骤经 UAC 提权，注册继续使用原登录用户。
 Request-MachinePublisherTrust -CertificatePath (Join-Path $PayloadDirectory 'publisher.cer') -ExpectedThumbprint $bundle.certificateThumbprint
 New-Item -ItemType Directory -Force (Join-Path $deployRoot 'versions') | Out-Null
 $stage = Join-Path $deployRoot ('versions\' + [guid]::NewGuid().ToString('D'))
 New-Item -ItemType Directory $stage | Out-Null
 Copy-Item -LiteralPath $SourceExecutable -Destination (Join-Path $stage 'RemoteSend.exe')
 foreach ($name in @('RemoteSendShell.dll','RemoteSend.Identity.msix')) { Copy-Item -LiteralPath (Join-Path $PayloadDirectory $name) -Destination $stage }
 try {
  # 同版本修复先移除旧注册，避免 Windows 对相同版本外部位置的缓存。
  if ($previous) { foreach ($package in @(Own-Packages)) { Remove-AppxPackage -Package $package.PackageFullName -ErrorAction Stop } }
  Add-AppxPackage -Path (Join-Path $stage 'RemoteSend.Identity.msix') -ExternalLocation $stage -ErrorAction Stop
  $installed = @(Own-Packages)
  if ($installed.Count -ne 1 -or [version]$installed[0].Version -ne [version]$bundle.version) { throw '注册后身份包版本检查失败。' }
  Set-ClassicMenu $stage
  $shell = New-Object -ComObject WScript.Shell
  $link = $shell.CreateShortcut($shortcutPath)
  $link.TargetPath = Join-Path $stage 'RemoteSend.exe'
  $link.Arguments='--manage';$link.WorkingDirectory=$stage;$link.Save()
  Write-State ([ordered]@{schemaVersion=1;packageName='RemoteSend.Desktop';packageFamilyName=$installed[0].PackageFamilyName;directory=$stage;version=$bundle.version;certificateThumbprint=$bundle.certificateThumbprint})
 } catch {
  $failure = $_.Exception.Message
  try {
   foreach ($package in @(Own-Packages)) { Remove-AppxPackage -Package $package.PackageFullName -ErrorAction Stop }
   if ($previous) {
    Add-AppxPackage -Path (Join-Path $previous.directory 'RemoteSend.Identity.msix') -ExternalLocation $previous.directory -ForceUpdateFromAnyVersion -ErrorAction Stop
    $shell = New-Object -ComObject WScript.Shell;$link=$shell.CreateShortcut($shortcutPath)
    $link.TargetPath=Join-Path $previous.directory 'RemoteSend.exe';$link.Arguments='--manage';$link.WorkingDirectory=$previous.directory;$link.Save()
   } elseif (Test-Path -LiteralPath $shortcutPath) {
    $shell=New-Object -ComObject WScript.Shell;$link=$shell.CreateShortcut($shortcutPath)
    if ($link.TargetPath -eq (Join-Path $stage 'RemoteSend.exe')) { Remove-Item -LiteralPath $shortcutPath -Force }
   }
  } catch { $oldLocation=if($previous){$previous.directory}else{$stage};$failure += "；恢复注册也失败：$($_.Exception.Message)。文件保留在 $oldLocation。" }
  try { Restore-ClassicMenu $previousClassic; Notify-MenuChange } catch { $failure += "；恢复经典菜单失败：$($_.Exception.Message)" }
  throw $failure
 }
 Notify-MenuChange
 # Effect: 新版本提交成功后才清理；失败只报告残留，不回滚已生效的菜单。
 try {$cleanupErrors=@(Invoke-VersionCleanup)}
 catch {$cleanupErrors=@([pscustomobject]@{path=$deployRoot;message=('安装已完成，旧版本清理失败：'+$_.Exception.Message)})}
 Get-FullStatus -CleanupErrors $cleanupErrors | ConvertTo-Json -Depth 6 -Compress
} catch {
 [Console]::Error.WriteLine($_.Exception.Message)
 exit 1
} finally {
 if ($locked -and $mutex) { $mutex.ReleaseMutex() }
 if ($mutex) { $mutex.Dispose() }
}
