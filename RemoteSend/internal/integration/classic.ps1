$script:classicMenuPath='Software\Classes\*\shell\RemoteSendSendFiles'
$script:classicClassID='{E55B32AD-9765-45EC-9831-55095C12CFB9}'
$script:classicClassPath='Software\Classes\CLSID\'+$script:classicClassID
$script:classicMenuOwner='RemoteSend.PortableIntegration.v1'
function Get-IntegrationShortcutPath {return Join-Path ([Environment]::GetFolderPath('Programs')) 'RemoteSend.lnk'}
function Read-ClassicNode([string]$Path) {
 $key=[Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($Path)
 if(-not $key){return [pscustomobject]@{exists=$false;values=@{};children=@()}}
 try {
  $values=@{}
  foreach($name in $key.GetValueNames()){$values[$name]=[pscustomobject]@{value=$key.GetValue($name,$null,[Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames);kind=$key.GetValueKind($name)}}
  return [pscustomobject]@{exists=$true;values=$values;children=@($key.GetSubKeyNames())}
 } finally {$key.Dispose()}
}
function Classic-DirectoryPath {return $script:classicMenuPath.Replace('\*\shell\','\Directory\shell\')}
function Classic-ReceivePath {return $script:classicMenuPath.Replace('\*\shell\RemoteSendSendFiles','\Directory\Background\shell\RemoteSendReceiveFile')}
function Classic-ReceiveClassPath {return $script:classicClassPath.Replace($script:classicClassID,'{322E4C39-BC57-4384-976E-564AC983D5B1}')}
function Read-ClassicMenu {
 $menu=Read-ClassicNode $script:classicMenuPath
 $directory=Read-ClassicNode (Classic-DirectoryPath)
 $class=Read-ClassicNode $script:classicClassPath
 $server=Read-ClassicNode ($script:classicClassPath+'\InprocServer32')
 $receive=Read-ClassicNode (Classic-ReceivePath)
 $receiveClass=Read-ClassicNode (Classic-ReceiveClassPath)
 $receiveServer=Read-ClassicNode ((Classic-ReceiveClassPath)+'\InprocServer32')
 $state='missing'
 if($menu.exists -or $directory.exists -or $class.exists -or $receive.exists -or $receiveClass.exists){
  $state='owned'
  foreach($node in @($menu,$directory,$class,$receive,$receiveClass)){
   if($node.exists -and (-not $node.values.ContainsKey('RemoteSendOwner') -or $node.values['RemoteSendOwner'].value -ne $script:classicMenuOwner)){$state='external'}
  }
  if($menu.children.Count -or $directory.children.Count -or $server.children.Count -or $receive.children.Count -or $receiveServer.children.Count -or @($receiveClass.children|Where-Object{$_ -ne 'InprocServer32'}).Count -or @($class.children|Where-Object{$_ -ne 'InprocServer32'}).Count){$state='external'}
 }
 return [pscustomobject]@{state=$state;menu=$menu;directory=$directory;class=$class;server=$server;receive=$receive;receiveClass=$receiveClass;receiveServer=$receiveServer}
}
function Test-ClassicValues($Node,$Expected) {
 if(-not $Node.exists){return $false}
 foreach($name in $Expected.Keys){
  if(-not $Node.values.ContainsKey($name) -or $Node.values[$name].kind -ne [Microsoft.Win32.RegistryValueKind]::String -or $Node.values[$name].value -ne $Expected[$name]){return $false}
 }
 return $true
}
function Test-ClassicMenu([string]$Directory) {
 $snapshot=Read-ClassicMenu
 if($snapshot.state -ne 'owned'){return $false}
 $menu=@{MUIVerb='发送到远程服务器';ExplorerCommandHandler=$script:classicClassID;MultiSelectModel='Player';Icon=('"{0}\RemoteSendShell.dll",-101' -f $Directory);NeverDefault='';CommandStateSync=''}
 $receive=@{MUIVerb='从远程服务器获取文件';ExplorerCommandHandler='{322E4C39-BC57-4384-976E-564AC983D5B1}';Icon=('"{0}\RemoteSendShell.dll",-101' -f $Directory);NeverDefault='';CommandStateSync=''}
 return (Test-ClassicValues $snapshot.receive $receive) -and (Test-ClassicValues $snapshot.receiveServer @{''=(Join-Path $Directory 'RemoteSendShell.dll');ThreadingModel='Apartment'}) -and (Test-ClassicValues $snapshot.menu $menu) -and (Test-ClassicValues $snapshot.directory $menu) -and (Test-ClassicValues $snapshot.server @{''=(Join-Path $Directory 'RemoteSendShell.dll');ThreadingModel='Apartment'})
}
function Write-ClassicNode([string]$Path,$Values) {
 $key=[Microsoft.Win32.Registry]::CurrentUser.CreateSubKey($Path)
 try {foreach($name in $Values.Keys){$key.SetValue($name,$Values[$name],[Microsoft.Win32.RegistryValueKind]::String)}}finally{$key.Dispose()}
}
function Set-ClassicMenu([string]$Directory) {
 if((Read-ClassicMenu).state -eq 'external'){throw '经典菜单存在其他来源的同名入口或 COM 注册，已停止，不会覆盖。'}
 # Rule: 经典菜单按进程内 COM 激活；使用独立 CLSID，不改变新版菜单的打包代理注册。
 Write-ClassicNode $script:classicClassPath @{RemoteSendOwner=$script:classicMenuOwner}
 Write-ClassicNode ($script:classicClassPath+'\InprocServer32') @{''=(Join-Path $Directory 'RemoteSendShell.dll');ThreadingModel='Apartment'}
 Write-ClassicNode $script:classicMenuPath @{RemoteSendOwner=$script:classicMenuOwner}
 Write-ClassicNode $script:classicMenuPath @{MUIVerb='发送到远程服务器';ExplorerCommandHandler=$script:classicClassID;MultiSelectModel='Player';Icon=('"{0}\RemoteSendShell.dll",-101' -f $Directory);NeverDefault='';CommandStateSync=''}
 Write-ClassicNode (Classic-DirectoryPath) @{RemoteSendOwner=$script:classicMenuOwner}
 Write-ClassicNode (Classic-DirectoryPath) @{MUIVerb='发送到远程服务器';ExplorerCommandHandler=$script:classicClassID;MultiSelectModel='Player';Icon=('"{0}\RemoteSendShell.dll",-101' -f $Directory);NeverDefault='';CommandStateSync=''}
 Write-ClassicNode (Classic-ReceiveClassPath) @{RemoteSendOwner=$script:classicMenuOwner}
 Write-ClassicNode ((Classic-ReceiveClassPath)+'\InprocServer32') @{''=(Join-Path $Directory 'RemoteSendShell.dll');ThreadingModel='Apartment'}
 Write-ClassicNode (Classic-ReceivePath) @{RemoteSendOwner=$script:classicMenuOwner;MUIVerb='从远程服务器获取文件';ExplorerCommandHandler='{322E4C39-BC57-4384-976E-564AC983D5B1}';Icon=('"{0}\RemoteSendShell.dll",-101' -f $Directory);NeverDefault='';CommandStateSync=''}
 if(-not (Test-ClassicMenu $Directory)){throw '经典菜单写入后校验失败。'}
}
function Remove-ClassicMenu {
 $snapshot=Read-ClassicMenu
 if($snapshot.state -eq 'missing'){return}
 if($snapshot.state -ne 'owned'){throw '经典菜单存在其他来源的同名入口或 COM 注册，不会移除。'}
 # Rule: 非递归删除；不删除其他扩展，也不更改系统的经典/新版菜单设置。
 foreach($path in @($script:classicMenuPath,(Classic-DirectoryPath),($script:classicClassPath+'\InprocServer32'),$script:classicClassPath,(Classic-ReceivePath),((Classic-ReceiveClassPath)+'\InprocServer32'),(Classic-ReceiveClassPath))){
  [Microsoft.Win32.Registry]::CurrentUser.DeleteSubKey($path,$false)
 }
}
function Restore-ClassicMenu($Snapshot) {
 if($Snapshot.state -eq 'external'){throw '无法恢复不属于本应用的经典菜单入口。'}
 Remove-ClassicMenu
 if($Snapshot.state -eq 'missing'){return}
 foreach($item in @(@($script:classicClassPath,$Snapshot.class),@(($script:classicClassPath+'\InprocServer32'),$Snapshot.server),@($script:classicMenuPath,$Snapshot.menu),@((Classic-DirectoryPath),$Snapshot.directory),@((Classic-ReceiveClassPath),$Snapshot.receiveClass),@(((Classic-ReceiveClassPath)+'\InprocServer32'),$Snapshot.receiveServer),@((Classic-ReceivePath),$Snapshot.receive))){
  if(-not $item[1].exists){continue}
  $key=[Microsoft.Win32.Registry]::CurrentUser.CreateSubKey($item[0])
  try {foreach($name in $item[1].values.Keys){$value=$item[1].values[$name];$key.SetValue($name,$value.value,$value.kind)}}finally{$key.Dispose()}
 }
}
function Notify-MenuChange {
 if(-not ('RemoteSendMenuChange' -as [type])){
  Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class RemoteSendMenuChange {
 [DllImport("shell32.dll")] public static extern void SHChangeNotify(uint events,uint flags,IntPtr item1,IntPtr item2);
}
'@
 }
 [RemoteSendMenuChange]::SHChangeNotify(0x08000000,0,[IntPtr]::Zero,[IntPtr]::Zero)
}
