function Assert-VersionPlainPath([string]$Path) {
 $entry=[IO.Path]::GetFullPath($Path)
 while($entry){
  if(Test-Path -LiteralPath $entry){
   $item=Get-Item -LiteralPath $entry -Force
   if($item.Attributes -band [IO.FileAttributes]::ReparsePoint){throw "版本路径包含链接，未清理：$entry"}
  }
  $parent=Split-Path $entry -Parent
  if($parent -eq $entry){break}
  $entry=$parent
 }
}
function Lock-VersionDirectories([string[]]$Paths) {
 if(-not ('RemoteSendVersionDirectoryPins' -as [type])){
  Add-Type -TypeDefinition @'
using System;
using System.Collections.Generic;
using System.ComponentModel;
using System.Runtime.InteropServices;
using Microsoft.Win32.SafeHandles;
public sealed class RemoteSendVersionDirectoryPins : IDisposable {
 [StructLayout(LayoutKind.Sequential)] struct AttributeTag { public uint Attributes, Tag; }
 [DllImport("kernel32.dll", CharSet=CharSet.Unicode, SetLastError=true)]
 static extern SafeFileHandle CreateFile(string path, uint access, uint share, IntPtr security, uint disposition, uint flags, IntPtr template);
 [DllImport("kernel32.dll", SetLastError=true)]
 static extern bool GetFileInformationByHandleEx(SafeFileHandle file, int infoClass, out AttributeTag info, uint size);
 readonly List<SafeFileHandle> handles = new List<SafeFileHandle>();
 public RemoteSendVersionDirectoryPins(string[] paths) {
  try {
   foreach(var path in paths) {
    // Rule: 必须包含目录读取权限；仅属性句柄不参与 Windows 共享检查。
    // 不共享写入或删除，防止清理期间目录被改成链接或移走。
    var handle=CreateFile(path,0x81,1,IntPtr.Zero,3,0x02200000,IntPtr.Zero);
    if(handle.IsInvalid){handle.Dispose();throw new Win32Exception();}
    handles.Add(handle);
    AttributeTag info;
    if(!GetFileInformationByHandleEx(handle,9,out info,8))throw new Win32Exception();
    if((info.Attributes & 0x400)!=0 || (info.Attributes & 0x10)==0)throw new InvalidOperationException("版本路径不是普通目录");
   }
  } catch {Dispose();throw;}
 }
 public void Dispose(){for(int i=handles.Count-1;i>=0;i--)handles[i].Dispose();handles.Clear();}
}
'@ -ErrorAction Stop
 }
 return New-Object RemoteSendVersionDirectoryPins -ArgumentList (,$Paths)
}
function Get-DeploymentVersionInventory {
 param([string]$Root,[string]$CurrentDirectory,[string[]]$ProtectedDirectories,[string]$CertificatePath,[string]$Thumbprint)
 $versions=Join-Path $Root 'versions'
 $candidates=New-Object Collections.Generic.List[object]
 $issues=New-Object Collections.Generic.List[object]
 $total=0;$obsolete=0;[long]$bytes=0
 if(Test-Path -LiteralPath $versions){
  Assert-VersionPlainPath $versions
  foreach($entry in @(Get-ChildItem -LiteralPath $versions -Force)){
   if(-not $entry.PSIsContainer){$issues.Add([pscustomobject]@{path=$entry.FullName;message='版本目录下存在未知文件，未清理'});continue}
   $total++
   if($entry.FullName -eq $CurrentDirectory){continue}
   $obsolete++
   try {
    Assert-VersionPlainPath $entry.FullName
    $id=[guid]::Empty
    if(-not [guid]::TryParseExact($entry.Name,'D',[ref]$id)){throw '目录编号不是本应用的版本格式，未清理'}
    if($ProtectedDirectories -contains $entry.FullName){throw '仍被运行中的程序使用，请关闭旧窗口后从开始菜单打开当前版本'}
    $files=@(Get-ChildItem -LiteralPath $entry.FullName -Force)
    foreach($file in $files){
     if($file.PSIsContainer -or $file.Name -notin @('RemoteSend.exe','RemoteSendShell.dll','RemoteSend.Identity.msix')){throw '包含未知文件或子目录，未清理'}
     Assert-VersionPlainPath $file.FullName
     Assert-DeploymentSignature -Path $file.FullName -CertificatePath $CertificatePath -ExpectedThumbprint $Thumbprint
    }
    [long]$size=0
    foreach($file in $files){$size+=$file.Length}
    $bytes+=$size
    $candidates.Add([pscustomobject]@{directory=$entry.FullName;files=@($files|ForEach-Object{$_.Name});bytes=$size})
   } catch {$issues.Add([pscustomobject]@{path=$entry.FullName;message=$_.Exception.Message})}
  }
 }
 return [pscustomobject]@{total=$total;obsolete=$obsolete;bytes=$bytes;candidates=$candidates.ToArray();issues=$issues.ToArray()}
}
function Remove-DeploymentOldVersions {
 param([string]$Root,[string]$CurrentDirectory,[string[]]$ProtectedDirectories,[string]$CertificatePath,[string]$Thumbprint)
 Assert-VersionPlainPath $Root
 $versions=Join-Path ([IO.Path]::GetFullPath($Root)) 'versions'
 $current=[IO.Path]::GetFullPath($CurrentDirectory)
 $id=[guid]::Empty
 if([IO.Path]::GetDirectoryName($current) -ne $versions -or -not [guid]::TryParseExact([IO.Path]::GetFileName($current),'D',[ref]$id)){throw '当前版本不属于本应用的部署目录，未清理'}
 $parentGuard=Lock-VersionDirectories @($Root,$versions,$current)
 try {
 # Rule: 当前版本必须完整可用；不能以损坏的新版本为依据删除所有恢复副本。
 foreach($name in @('RemoteSend.exe','RemoteSendShell.dll','RemoteSend.Identity.msix')){
  $path=Join-Path $CurrentDirectory $name
  Assert-VersionPlainPath $path
  Assert-DeploymentSignature -Path $path -CertificatePath $CertificatePath -ExpectedThumbprint $Thumbprint
 }
 $inventory=Get-DeploymentVersionInventory -Root $Root -CurrentDirectory $CurrentDirectory -ProtectedDirectories $ProtectedDirectories -CertificatePath $CertificatePath -Thumbprint $Thumbprint
 $issues=New-Object Collections.Generic.List[object]
 foreach($issue in $inventory.issues){$issues.Add($issue)}
 foreach($candidate in $inventory.candidates){
  $guard=$null
  try {
   $guard=Lock-VersionDirectories @($candidate.directory)
   # Rule: 删除前重读整目录并核验全部文件，不递归、不删除未知项或链接。
   Assert-VersionPlainPath $candidate.directory
   $files=@(Get-ChildItem -LiteralPath $candidate.directory -Force)
   foreach($file in $files){
    if($file.PSIsContainer -or $file.Name -notin @('RemoteSend.exe','RemoteSendShell.dll','RemoteSend.Identity.msix')){throw '清理前目录内容发生变化，未清理'}
    Assert-VersionPlainPath $file.FullName
    Assert-DeploymentSignature -Path $file.FullName -CertificatePath $CertificatePath -ExpectedThumbprint $Thumbprint
   }
   # Flow: 先移除 EXE，DLL 被资源管理器占用时保留残留并报告，不重启资源管理器。
   foreach($name in @('RemoteSend.exe','RemoteSend.Identity.msix','RemoteSendShell.dll')){
    $path=Join-Path $candidate.directory $name
    if(Test-Path -LiteralPath $path){Assert-VersionPlainPath $path;[IO.File]::Delete($path)}
   }
   $guard.Dispose();$guard=$null
   Assert-VersionPlainPath $candidate.directory
   [IO.Directory]::Delete($candidate.directory,$false)
  } catch {$issues.Add([pscustomobject]@{path=$candidate.directory;message=('旧版本未完全清理：'+$_.Exception.Message)})}
  finally {if($guard){$guard.Dispose()}}
 }
 # Rule: 仅删除格式与归属匹配、且已不指向现存版本的历史状态记录。
 foreach($file in @(Get-ChildItem -LiteralPath $Root -Force -File)){
  if($file.Name -notmatch '^\.state-[0-9a-f]{32}\.previous$'){continue}
  try {
   Assert-VersionPlainPath $file.FullName
   $record=Get-Content -LiteralPath $file.FullName -Raw -Encoding UTF8|ConvertFrom-Json
   $path=[IO.Path]::GetFullPath([string]$record.directory)
   $id=[guid]::Empty
   if($record.schemaVersion -ne 1 -or $record.packageName -ne 'RemoteSend.Desktop' -or $record.certificateThumbprint -ne $Thumbprint -or [IO.Path]::GetDirectoryName($path) -ne (Join-Path $Root 'versions') -or -not [guid]::TryParseExact([IO.Path]::GetFileName($path),'D',[ref]$id)){throw '历史状态记录归属不明，未清理'}
   if(-not (Test-Path -LiteralPath $path)){Assert-VersionPlainPath $file.FullName;[IO.File]::Delete($file.FullName)}
  } catch {$issues.Add([pscustomobject]@{path=$file.FullName;message=$_.Exception.Message})}
 }
 return $issues.ToArray()
 } finally {$parentGuard.Dispose()}
}
