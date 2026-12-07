param([Parameter(Mandatory=$true)][string]$CertificatePath)
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
[Console]::OutputEncoding=New-Object Text.UTF8Encoding($false)
. (Join-Path $PSScriptRoot 'trust.ps1')
$bytes=[IO.File]::ReadAllBytes((Resolve-Path $CertificatePath).ProviderPath)
$certificate=New-Object Security.Cryptography.X509Certificates.X509Certificate2(,$bytes)
try {
 $encoded=New-PublisherTrustCommand $bytes $certificate.Thumbprint
 $command=[Text.Encoding]::Unicode.GetString([Convert]::FromBase64String($encoded))
 $tokens=$null;$errors=$null
 $ast=[Management.Automation.Language.Parser]::ParseInput($command,[ref]$tokens,[ref]$errors)
 if($errors.Count){throw ($errors|Out-String)}
 # Rule: 只运行生成命令中的证书反序列化表达式，不执行证书库写入或提权。
 $statement=$ast.Find({param($node)$node -is [Management.Automation.Language.AssignmentStatementAst] -and $node.Left.Extent.Text -eq '$certificate'},$true)
 $decoded=Invoke-Expression $statement.Right.Extent.Text
 try {if($decoded.HasPrivateKey -or $decoded.Thumbprint -ne $certificate.Thumbprint){throw '公钥命令编码往返失败'}}finally{$decoded.Dispose()}
 'PASS 提权载荷只携带正确的 DER 公钥，Windows PowerShell 语法有效'
 $rejected=$false
 try{New-PublisherTrustCommand $bytes "'; throw 'injected'"|Out-Null}catch{$rejected=$true}
 if(-not $rejected){throw '指纹注入未被拒绝'}
 'PASS 拒绝非证书指纹参数'
} finally {$certificate.Dispose()}
# Rule: 替代 UAC 进程边界，测试拒绝和失败；不改变真实的管理员权限或证书信任。
$script:trusted=$true
$script:started=0
function Test-MachinePublisherTrust([string]$Thumbprint) {return $script:trusted}
function Start-Process {param($FilePath,$ArgumentList,$Verb,$WindowStyle,[switch]$PassThru,$ErrorAction);$script:started++;throw (New-Object ComponentModel.Win32Exception(1223))}
try {
 Request-MachinePublisherTrust (Resolve-Path $CertificatePath).ProviderPath ('A'*40)
 if($script:started -ne 0){throw '已信任时错误请求了 UAC'}
 'PASS 已有本机信任时不重复提权'
 $script:trusted=$false
 $caught=''
 try{Request-MachinePublisherTrust (Resolve-Path $CertificatePath).ProviderPath ('A'*40)}catch{$caught=$_.Exception.Message}
 if($caught -notmatch '已取消管理员确认' -or $script:started -ne 1){throw "取消 UAC 未明确失败：$caught"}
 'PASS 取消 UAC 明确失败，不继续注册'
 function Start-Process {
  param($FilePath,$ArgumentList,$Verb,$WindowStyle,[switch]$PassThru,$ErrorAction)
  $child=[pscustomobject]@{ExitCode=5}
  $child|Add-Member ScriptMethod WaitForExit {param($Timeout)}
  $child|Add-Member ScriptMethod Dispose {}
  return $child
 }
 $caught=''
 try{Request-MachinePublisherTrust (Resolve-Path $CertificatePath).ProviderPath ('A'*40)}catch{$caught=$_.Exception.Message}
 if($caught -notmatch '退出码 5'){throw "提权子进程失败未保留原因：$caught"}
 'PASS 管理员信任失败时保留失败，不报告成功'
 function Start-Process {
  param($FilePath,$ArgumentList,$Verb,$WindowStyle,[switch]$PassThru,$ErrorAction)
  $child=[pscustomobject]@{ExitCode=0}
  $child|Add-Member ScriptMethod WaitForExit {}
  $child|Add-Member ScriptMethod Dispose {}
  return $child
 }
 $caught=''
 try{Request-MachinePublisherTrust (Resolve-Path $CertificatePath).ProviderPath ('A'*40)}catch{$caught=$_.Exception.Message}
 if($caught -notmatch '仍未检测到本机 TrustedPeople'){throw "未校验提权后的真实信任：$caught"}
 'PASS 子进程成功仍检查实际信任，缺失时停止'
} finally {
 Remove-Item Function:Start-Process,Function:Test-MachinePublisherTrust
}
