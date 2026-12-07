function Test-MachinePublisherTrust([string]$Thumbprint) {
 return Test-Path -LiteralPath ('Cert:\LocalMachine\TrustedPeople\' + $Thumbprint)
}
function New-PublisherTrustCommand([byte[]]$CertificateBytes,[string]$ExpectedThumbprint) {
 # Rule: 提权命令只接收 DER 公钥和固定格式指纹，不执行缓存脚本、不读取用户提供的路径。
 if ($ExpectedThumbprint -notmatch '\A[0-9A-F]{40}\z') { throw '发布证书指纹格式无效。' }
 $der = [Convert]::ToBase64String($CertificateBytes)
 $script = @'
$ErrorActionPreference='Stop'
try {
 $certificate=[Security.Cryptography.X509Certificates.X509Certificate2]::new([Convert]::FromBase64String('__CERTIFICATE__'))
 try {
  $usage=$false
  foreach($extension in $certificate.Extensions){
   if($extension.Oid.Value -eq '2.5.29.37'){
    foreach($oid in $extension.EnhancedKeyUsages){if($oid.Value -eq '1.3.6.1.5.5.7.3.3'){$usage=$true}}
   }
  }
  if($certificate.HasPrivateKey -or $certificate.Subject -ne 'CN=RemoteSend' -or $certificate.Thumbprint -ne '__THUMBPRINT__' -or $certificate.NotBefore -gt [DateTime]::Now -or $certificate.NotAfter -le [DateTime]::Now -or -not $usage){throw 'Invalid publisher certificate'}
  $store=[Security.Cryptography.X509Certificates.X509Store]::new([Security.Cryptography.X509Certificates.StoreName]::TrustedPeople,[Security.Cryptography.X509Certificates.StoreLocation]::LocalMachine)
  try {$store.Open([Security.Cryptography.X509Certificates.OpenFlags]::ReadWrite);$store.Add($certificate)}finally{$store.Close()}
 } finally {$certificate.Dispose()}
 exit 0
} catch { exit 1 }
'@
 return [Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($script.Replace('__CERTIFICATE__',$der).Replace('__THUMBPRINT__',$ExpectedThumbprint)))
}
function Request-MachinePublisherTrust([string]$CertificatePath,[string]$ExpectedThumbprint) {
 if (Test-MachinePublisherTrust $ExpectedThumbprint) { return }
 $encoded = New-PublisherTrustCommand -CertificateBytes ([IO.File]::ReadAllBytes($CertificatePath)) -ExpectedThumbprint $ExpectedThumbprint
 $program = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
 $child = $null
 try {
  # Effect: 仅显式安装确认触发 UAC。提权子进程只写 LocalMachine/TrustedPeople，不部署程序或注册包。
  $child = Start-Process -FilePath $program -ArgumentList @('-NoLogo','-NoProfile','-NonInteractive','-EncodedCommand',$encoded) -Verb RunAs -WindowStyle Hidden -PassThru -ErrorAction Stop
  $child.WaitForExit()
  if ($child.ExitCode -ne 0) { throw "管理员证书信任失败，退出码 $($child.ExitCode)；未继续注册菜单，请检查管理员权限或设备策略。" }
 } catch {
  $exception = $_.Exception
  while ($exception) {
   if ($exception -is [ComponentModel.Win32Exception] -and $exception.NativeErrorCode -eq 1223) { throw '已取消管理员确认，未继续安装右键菜单。' }
   $exception = $exception.InnerException
  }
  throw
 } finally { if ($child) { $child.Dispose() } }
 if (-not (Test-MachinePublisherTrust $ExpectedThumbprint)) { throw '管理员确认后仍未检测到本机 TrustedPeople 公钥信任，未继续注册菜单。' }
}
