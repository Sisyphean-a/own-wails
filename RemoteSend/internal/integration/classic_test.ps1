$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
[Console]::OutputEncoding=New-Object Text.UTF8Encoding($false)
. (Join-Path $PSScriptRoot 'classic.ps1')
$script:classicMenuPath='Software\RemoteSend\IntegrationTests\'+[guid]::NewGuid().ToString('N')+'\*\shell\RemoteSendSendFiles'
$testRoot=$script:classicMenuPath.Split('\')[0..3] -join '\'
$script:classicClassPath=$testRoot+'\CLSID\'+$script:classicClassID
$project=Split-Path (Split-Path (Split-Path $PSScriptRoot -Parent) -Parent) -Parent
$temporary=Join-Path $project ('.tmp/remotesend-classic-tests/'+[guid]::NewGuid().ToString('N'))
New-Item $temporary -ItemType Directory -Force|Out-Null
function Assert([bool]$Condition,[string]$Message){if(-not $Condition){throw $Message}}
function Must-Reject([scriptblock]$Operation){$rejected=$false;try{& $Operation}catch{$rejected=$true};Assert $rejected '错误允许操作其他来源菜单'}
try {
 $absent=Read-ClassicMenu
 Assert ($absent.state -eq 'missing') '初始状态错误'
 $directory=Join-Path $temporary '中文 folder'
 New-Item $directory -ItemType Directory|Out-Null
 Set-ClassicMenu $directory
 Assert (Test-ClassicMenu $directory) '经典菜单未完整注册'
 Set-ClassicMenu $directory
 Assert (Test-ClassicMenu $directory) '重复安装未保持同一入口'
 $snapshot=Read-ClassicMenu
 Set-ClassicMenu (Join-Path $temporary 'next version')
 Assert (-not (Test-ClassicMenu $directory)) '升级未更新应用图标位置'
 Restore-ClassicMenu $snapshot
 Assert (Test-ClassicMenu $directory) '升级失败后未恢复原菜单'
 Restore-ClassicMenu $absent
 Assert ((Read-ClassicMenu).state -eq 'missing') '首次失败恢复后遗留入口'
 'PASS 安装、重复安装、更新、回滚和移除，保留含空格中文路径'
 # Rule: 只取运行时的只读检测函数，包与信任服务替身隔离真实部署；注册表使用真实的测试专属键。
 $tokens=$null;$errors=$null
 $ast=[Management.Automation.Language.Parser]::ParseFile((Join-Path $PSScriptRoot 'runtime.ps1'),[ref]$tokens,[ref]$errors)
 if($errors.Count){throw ($errors|Out-String)}
 foreach($name in @('Get-Status','Get-SHA256')){
  $function=$ast.Find({param($node)$node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $name},$true)
  Invoke-Expression $function.Extent.Text
 }
 foreach($name in @('RemoteSend.exe','RemoteSendShell.dll','RemoteSend.Identity.msix')){[IO.File]::WriteAllText((Join-Path $directory $name),$name)}
 $SourceExecutable=Join-Path $directory 'RemoteSend.exe'
 $bundle=[pscustomobject]@{version='0.1.0.5';certificateThumbprint=('A'*40);hashes=@{'RemoteSendShell.dll'=(Get-SHA256 (Join-Path $directory 'RemoteSendShell.dll'));'RemoteSend.Identity.msix'=(Get-SHA256 (Join-Path $directory 'RemoteSend.Identity.msix'))}}
 $script:packages=@([pscustomobject]@{Version='0.1.0.5';PackageFamilyName='fixture'})
 function Own-Packages {return $script:packages}
 function Read-State {return [pscustomobject]@{directory=$directory;packageFamilyName='fixture'}}
 function Test-MachinePublisherTrust {return $true}
 Assert ((Get-Status).state -eq 'repair') '缺少经典菜单时误报完整安装'
 Set-ClassicMenu $directory
 Assert ((Get-Status).state -eq 'installed') '双菜单正确安装未被识别'
 $script:packages=@()
 $status=Get-Status
 Assert ($status.state -eq 'repair' -and $status.canRemove) '遗留经典入口未允许清理'
 Remove-ClassicMenu
 Assert ((Get-Status).state -eq 'not_installed') '移除双菜单后状态错误'
 'PASS 状态检测覆盖经典缺失、双菜单就绪和遗留入口'
 $key=[Microsoft.Win32.Registry]::CurrentUser.CreateSubKey($script:classicMenuPath)
 try{$key.SetValue('RemoteSendOwner','another-installer');$key.SetValue('KeepMe','unrelated')}finally{$key.Dispose()}
 Must-Reject {Set-ClassicMenu $directory}
 Must-Reject {Remove-ClassicMenu}
 $status=Get-Status
 Assert ($status.state -eq 'external' -and -not $status.canInstall -and -not $status.canRemove) '外部入口未禁止接管'
 $key=[Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($script:classicMenuPath)
 try{Assert ($key.GetValue('KeepMe') -eq 'unrelated') '其他来源数据被修改'}finally{$key.Dispose()}
 'PASS 同名外部菜单保留，不覆盖或删除'
} finally {
 [Microsoft.Win32.Registry]::CurrentUser.DeleteSubKeyTree($testRoot,$false)
 Remove-Item $temporary -Recurse -Force
}
