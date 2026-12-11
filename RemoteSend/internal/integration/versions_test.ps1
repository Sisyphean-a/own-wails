param([string]$PayloadDirectory='', [string]$SourceExecutable='')
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
Import-Module (Join-Path $PSHOME 'Modules/Microsoft.PowerShell.Security/Microsoft.PowerShell.Security.psd1') -ErrorAction Stop
[Console]::OutputEncoding=New-Object Text.UTF8Encoding($false)
. (Join-Path $PSScriptRoot 'versions.ps1')
$project=Split-Path (Split-Path (Split-Path $PSScriptRoot -Parent) -Parent) -Parent
$temporary=Join-Path $project ('.tmp/remotesend-versions-tests/'+[guid]::NewGuid().ToString('N'))
New-Item $temporary -ItemType Directory -Force|Out-Null
$script:junctions=@()
function Assert([bool]$Condition,[string]$Message){if(-not $Condition){throw $Message}}
function Must-Reject([scriptblock]$Operation){$rejected=$false;try{& $Operation}catch{$rejected=$true};Assert $rejected '危险清理没有被拒绝'}
# Rule: 签名系统是外部边界；默认用确定性替身测试删除逻辑，Portable 构建再验证真实已签名文件。
function Assert-DeploymentSignature {
 param([string]$Path,[string]$CertificatePath,[string]$ExpectedThumbprint)
 if((Get-Content -LiteralPath $Path -Raw) -notlike 'signed:*'){throw '签名校验失败'}
}
function New-Version([string]$Root){
 $path=Join-Path $Root ('versions/'+[guid]::NewGuid().ToString('D'))
 New-Item $path -ItemType Directory -Force|Out-Null
 foreach($name in @('RemoteSend.exe','RemoteSendShell.dll','RemoteSend.Identity.msix')){[IO.File]::WriteAllText((Join-Path $path $name),'signed:0.1.0.1')}
 return $path
}
try {
 $root=Join-Path $temporary '中文 deployment'
 $current=New-Version $root
 $old=New-Version $root
 $before=@(Get-ChildItem -LiteralPath $old).Count
 $inventory=Get-DeploymentVersionInventory -Root $root -CurrentDirectory $current -ProtectedDirectories @() -CertificatePath '' -Thumbprint 'fixture'
 Assert ($inventory.total -eq 2 -and $inventory.obsolete -eq 1 -and $inventory.candidates.Count -eq 1) '未检测到真实历史版本'
 Assert ((Get-ChildItem -LiteralPath $old).Count -eq $before) '只读检测改变了版本内容'
 $state=[ordered]@{schemaVersion=1;packageName='RemoteSend.Desktop';certificateThumbprint='fixture';directory=$old}
 $backup=Join-Path $root ('.state-'+[guid]::NewGuid().ToString('N')+'.previous')
 [IO.File]::WriteAllText($backup,($state|ConvertTo-Json))
 [IO.File]::WriteAllText((Join-Path $root 'deployment.json'),'keep-current-record')
 $issues=@(Remove-DeploymentOldVersions -Root $root -CurrentDirectory $current -ProtectedDirectories @() -CertificatePath '' -Thumbprint 'fixture')
 Assert ($issues.Count -eq 0 -and -not (Test-Path $old) -and -not (Test-Path $backup)) '历史副本或过期记录未清理'
 Assert ((Get-Content (Join-Path $root 'deployment.json') -Raw) -eq 'keep-current-record') '清理改写了当前部署记录'
 Assert ((Get-ChildItem $current).Count -eq 3) '当前版本被删除'
 $issues=@(Remove-DeploymentOldVersions -Root $root -CurrentDirectory $current -ProtectedDirectories @() -CertificatePath '' -Thumbprint 'fixture')
 Assert ($issues.Count -eq 0) '重复清理不是幂等操作'
 'PASS 只读检测、清理到单版本、保留当前记录和重复清理'

 $protected=New-Version $root
 $unknown=New-Version $root
 [IO.File]::WriteAllText((Join-Path $unknown 'my-file.txt'),'user-content')
 $tampered=New-Version $root
 [IO.File]::WriteAllText((Join-Path $tampered 'RemoteSend.exe'),'tampered')
 $link=Join-Path $root ('versions/'+[guid]::NewGuid().ToString('D'))
 New-Item -ItemType Junction -Path $link -Value $current|Out-Null
 $script:junctions+=@($link)
 $issues=@(Remove-DeploymentOldVersions -Root $root -CurrentDirectory $current -ProtectedDirectories @($protected) -CertificatePath '' -Thumbprint 'fixture')
 Assert ($issues.Count -eq 4) '运行中目录、未知内容、篡改文件或链接未明确报告'
 Assert ((Test-Path (Join-Path $unknown 'my-file.txt')) -and (Test-Path (Join-Path $tampered 'RemoteSend.exe')) -and (Test-Path $protected) -and (Get-ChildItem $current).Count -eq 3) '保护边界被删除操作破坏'
 [IO.Directory]::Delete($link,$false)
 $script:junctions=@()
 $pinTarget=New-Version $root
 $guard=Lock-VersionDirectories @($pinTarget)
 try {Must-Reject {[IO.Directory]::Move($pinTarget,(Join-Path $root 'moved'))}}
 finally {$guard.Dispose()}
 Assert (Test-Path $pinTarget) '清理期间目录可以被移走或替换'
 'PASS 保留运行中的旧版本、未知文件、错误签名及目录链接，并固定待删目录'

 $lockedRoot=Join-Path $temporary 'locked'
 $live=New-Version $lockedRoot
 $locked=New-Version $lockedRoot
 $handle=[IO.File]::Open((Join-Path $locked 'RemoteSendShell.dll'),[IO.FileMode]::Open,[IO.FileAccess]::Read,[IO.FileShare]::Read)
 try {
  $issues=@(Remove-DeploymentOldVersions -Root $lockedRoot -CurrentDirectory $live -ProtectedDirectories @() -CertificatePath '' -Thumbprint 'fixture')
  Assert ($issues.Count -gt 0 -and (Test-Path (Join-Path $locked 'RemoteSendShell.dll'))) '文件被占用却报告清理完成'
 } finally {$handle.Dispose()}
 $issues=@(Remove-DeploymentOldVersions -Root $lockedRoot -CurrentDirectory $live -ProtectedDirectories @() -CertificatePath '' -Thumbprint 'fixture')
 Assert ($issues.Count -eq 0 -and -not (Test-Path $locked)) '释放占用后无法继续清理部分残留'
 $outsideRecord=Join-Path $lockedRoot ('.state-'+[guid]::NewGuid().ToString('N')+'.previous')
 [IO.File]::WriteAllText($outsideRecord,([ordered]@{schemaVersion=1;packageName='RemoteSend.Desktop';certificateThumbprint='fixture';directory=$current}|ConvertTo-Json))
 $issues=@(Remove-DeploymentOldVersions -Root $lockedRoot -CurrentDirectory $live -ProtectedDirectories @() -CertificatePath '' -Thumbprint 'fixture')
 Assert ($issues.Count -eq 1 -and (Test-Path $outsideRecord) -and (Test-Path $current)) '越界历史记录被用于删除其他目录'
 $survivor=New-Version $lockedRoot
 [IO.File]::WriteAllText((Join-Path $live 'RemoteSend.exe'),'tampered')
 Must-Reject {Remove-DeploymentOldVersions -Root $lockedRoot -CurrentDirectory $live -ProtectedDirectories @() -CertificatePath '' -Thumbprint 'fixture'}
 Assert (Test-Path $survivor) '当前版本损坏时删除了恢复副本'
 Must-Reject {Remove-DeploymentOldVersions -Root $lockedRoot -CurrentDirectory $current -ProtectedDirectories @() -CertificatePath '' -Thumbprint 'fixture'}
 'PASS 占用失败不伪装成功、部分残留可重试、损坏当前版本保留恢复副本'

 # Rule: 子进程只连接临时目录与系统替身，穿过实际运行时安装、检测、清理和回滚流程。
 $harness=Join-Path $temporary 'runtime';New-Item $harness -ItemType Directory|Out-Null
 foreach($name in @('runtime.ps1','versions.ps1')){Copy-Item (Join-Path $PSScriptRoot $name) $harness}
 $local=Join-Path $temporary 'local';New-Item $local -ItemType Directory|Out-Null
 $payload=Join-Path $harness 'payload';New-Item $payload -ItemType Directory|Out-Null
 $source=Join-Path $harness 'RemoteSend.exe'
 $key=[Security.Cryptography.RSA]::Create()
 $request=[Security.Cryptography.X509Certificates.CertificateRequest]::new('CN=RemoteSend',$key,[Security.Cryptography.HashAlgorithmName]::SHA256,[Security.Cryptography.RSASignaturePadding]::Pkcs1)
 $cert=$request.CreateSelfSigned([DateTimeOffset]::Now.AddDays(-1),[DateTimeOffset]::Now.AddDays(2))
 try {[IO.File]::WriteAllBytes((Join-Path $payload 'publisher.cer'),$cert.Export([Security.Cryptography.X509Certificates.X509ContentType]::Cert));$thumbprint=$cert.Thumbprint}
 finally {$cert.Dispose();$key.Dispose()}
 [IO.File]::WriteAllText((Join-Path $harness 'signature.ps1'),@'
function Assert-DeploymentSignature {param($Path,$CertificatePath,$ExpectedThumbprint);if((Get-Content -LiteralPath $Path -Raw) -notlike 'signed:*'){throw 'signature fixture rejected'}}
'@)
 [IO.File]::WriteAllText((Join-Path $harness 'trust.ps1'),@'
function Test-MachinePublisherTrust {param($Thumbprint);return $true}
function Request-MachinePublisherTrust {param($CertificatePath,$ExpectedThumbprint)}
'@)
 [IO.File]::WriteAllText((Join-Path $harness 'classic.ps1'),@'
function Get-Process {return @()}
function Get-IntegrationShortcutPath {return Join-Path $env:LOCALAPPDATA 'RemoteSend.lnk'}
function Get-AppxPackage {param($Name);$p=Join-Path $env:LOCALAPPDATA 'appx.json';if(Test-Path $p){$items=Get-Content $p -Raw|ConvertFrom-Json;foreach($item in $items){$item}}}
function Add-AppxPackage {param($Path,$ExternalLocation,[switch]$ForceUpdateFromAnyVersion,$ErrorAction);$fail=Join-Path $env:LOCALAPPDATA 'fail-add';if(Test-Path $fail){[IO.File]::Delete($fail);throw 'simulated registration failure'};$version=(Get-Content $Path -Raw).Split(':')[1];[IO.File]::WriteAllText((Join-Path $env:LOCALAPPDATA 'appx.json'),([ordered]@{Version=$version;Publisher='CN=RemoteSend';PackageFamilyName='fixture.family';PackageFullName='fixture.package'}|ConvertTo-Json))}
function Remove-AppxPackage {param($Package,$ErrorAction);$p=Join-Path $env:LOCALAPPDATA 'appx.json';if(Test-Path $p){[IO.File]::Delete($p)}}
function Read-ClassicMenu {$p=Join-Path $env:LOCALAPPDATA 'classic.txt';if(Test-Path $p){return [pscustomobject]@{state='owned';directory=(Get-Content $p -Raw)}};return [pscustomobject]@{state='missing';directory=''}}
function Test-ClassicMenu {param($Directory);$s=Read-ClassicMenu;return $s.state -eq 'owned' -and $s.directory -eq $Directory}
function Set-ClassicMenu {param($Directory);[IO.File]::WriteAllText((Join-Path $env:LOCALAPPDATA 'classic.txt'),$Directory)}
function Restore-ClassicMenu {param($State);$p=Join-Path $env:LOCALAPPDATA 'classic.txt';if($State.state -eq 'owned'){Set-ClassicMenu $State.directory}elseif(Test-Path $p){[IO.File]::Delete($p)}}
function Remove-ClassicMenu {$p=Join-Path $env:LOCALAPPDATA 'classic.txt';if(Test-Path $p){[IO.File]::Delete($p)}}
function Notify-MenuChange {}
'@)
 # Rule: 开始菜单路径由系统替身重定向，不改写生产脚本或用户真实开始菜单。
 $runtimePath=Join-Path $harness 'runtime.ps1'
 function Set-PayloadVersion([string]$Version){
  foreach($name in @('RemoteSendShell.dll','RemoteSend.Identity.msix')){[IO.File]::WriteAllText((Join-Path $payload $name),('signed:'+$Version))}
  [IO.File]::WriteAllText($source,('signed:'+$Version))
  $hashes=@{}
  foreach($name in @('RemoteSendShell.dll','RemoteSend.Identity.msix','publisher.cer')){$h=[Security.Cryptography.SHA256]::Create();try{$hashes[$name]=([BitConverter]::ToString($h.ComputeHash([IO.File]::ReadAllBytes((Join-Path $payload $name))))).Replace('-','').ToLowerInvariant()}finally{$h.Dispose()}}
  [IO.File]::WriteAllText((Join-Path $payload 'bundle.json'),([ordered]@{version=$Version;architecture=[Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant();certificateThumbprint=$thumbprint;hashes=$hashes}|ConvertTo-Json))
 }
 function Invoke-Runtime([string]$Action,[bool]$ExpectSuccess=$true){
  $start=New-Object Diagnostics.ProcessStartInfo
  $start.FileName=Join-Path $PSHOME 'powershell.exe'
  $start.Arguments='-NoProfile -ExecutionPolicy Bypass -File "'+$runtimePath+'" -Action '+$Action+' -PayloadDirectory "'+$payload+'" -SourceExecutable "'+$source+'" -OwnerProcessID '+$PID
  $start.UseShellExecute=$false;$start.CreateNoWindow=$true;$start.RedirectStandardOutput=$true;$start.RedirectStandardError=$true
  $start.StandardOutputEncoding=New-Object Text.UTF8Encoding($false);$start.StandardErrorEncoding=New-Object Text.UTF8Encoding($false)
  $start.EnvironmentVariables['LOCALAPPDATA']=$local
  $p=[Diagnostics.Process]::Start($start)
  try {$stdout=$p.StandardOutput.ReadToEnd();$stderr=$p.StandardError.ReadToEnd();$p.WaitForExit();if($ExpectSuccess){Assert ($p.ExitCode -eq 0) ($stdout+$stderr);return $stdout|ConvertFrom-Json};Assert ($p.ExitCode -ne 0) '运行时失败却报告成功'}finally{$p.Dispose()}
 }
 Set-PayloadVersion '0.1.0.1'
 $first=Invoke-Runtime 'Install'
 Assert ($first.versionCount -eq 1 -and $first.oldVersionCount -eq 0) '首次安装未检测到单一版本'
 $installedRoot=Join-Path $local 'Programs/RemoteSendPortable'
 $legacy=New-Version $installedRoot
 $detected=Invoke-Runtime 'Status'
 Assert ($detected.oldVersionCount -eq 1 -and $detected.canCleanup -and (Test-Path $legacy)) '应用检测未发现旧副本，或只读检测擅自删除'
 $cleaned=Invoke-Runtime 'Cleanup'
 Assert ($cleaned.oldVersionCount -eq 0 -and -not (Test-Path $legacy)) '应用清理动作未接通真实运行时'
 Set-PayloadVersion '0.1.0.2'
 $second=Invoke-Runtime 'Install'
 Assert ($second.installedVersion -eq '0.1.0.2' -and $second.versionCount -eq 1 -and -not (Test-Path $first.directory)) '成功更新没有自动清理旧版本'
 Set-PayloadVersion '0.1.0.3'
 [IO.File]::WriteAllText((Join-Path $local 'fail-add'),'once')
 Invoke-Runtime 'Install' $false
 $afterFailure=Invoke-Runtime 'Status'
 Assert ($afterFailure.installedVersion -eq '0.1.0.2' -and (Test-Path $second.directory)) '注册失败后旧版本或菜单未恢复'
 [IO.File]::WriteAllText((Join-Path $local 'classic.txt'),$temporary)
 $mismatch=Invoke-Runtime 'Status'
 Assert (-not $mismatch.canCleanup) '菜单引用不一致时仍允许清理'
 Invoke-Runtime 'Cleanup' $false
 [IO.File]::WriteAllText((Join-Path $local 'classic.txt'),$second.directory)
 $registered=Get-Content (Join-Path $local 'appx.json') -Raw|ConvertFrom-Json
 [IO.File]::WriteAllText((Join-Path $local 'appx.json'),(@($registered,$registered)|ConvertTo-Json))
 $multiple=Invoke-Runtime 'Status'
 Assert ($multiple.state -eq 'external' -and -not $multiple.canCleanup) '多个身份包注册时误把任一目录当成唯一当前版本'
 Invoke-Runtime 'Cleanup' $false
 'PASS 应用运行时检测、显式清理、更新后自动清理、失败回滚及菜单引用核对'

 if($PayloadDirectory -and $SourceExecutable){
  . (Join-Path $PSScriptRoot 'signature.ps1')
  $realRoot=Join-Path $temporary 'real-signatures'
  $realCurrent=New-Version $realRoot;$realOld=New-Version $realRoot
  foreach($directory in @($realCurrent,$realOld)){
   Copy-Item $SourceExecutable (Join-Path $directory 'RemoteSend.exe') -Force
   foreach($name in @('RemoteSendShell.dll','RemoteSend.Identity.msix')){Copy-Item (Join-Path $PayloadDirectory $name) (Join-Path $directory $name) -Force}
  }
  $bundle=Get-Content (Join-Path $PayloadDirectory 'bundle.json') -Raw|ConvertFrom-Json
  $issues=@(Remove-DeploymentOldVersions -Root $realRoot -CurrentDirectory $realCurrent -ProtectedDirectories @() -CertificatePath (Join-Path $PayloadDirectory 'publisher.cer') -Thumbprint $bundle.certificateThumbprint)
  Assert ($issues.Count -eq 0 -and -not (Test-Path $realOld) -and (Test-Path $realCurrent)) ('真实签名文件清理失败：'+($issues|ConvertTo-Json -Compress))
  'PASS 真实签名 EXE、DLL、MSIX 的归属核验及目录句柄保护下清理'
 }
} finally {
 foreach($link in $script:junctions){if(Test-Path $link){[IO.Directory]::Delete($link,$false)}}
 if(Test-Path $temporary){Remove-Item -LiteralPath $temporary -Recurse -Force}
}
