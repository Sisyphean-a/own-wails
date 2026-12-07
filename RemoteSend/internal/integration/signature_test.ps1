param(
 [Parameter(Mandatory=$true)][string]$PayloadDirectory,
 [Parameter(Mandatory=$true)][string]$SourceExecutable
)
[Console]::OutputEncoding=New-Object Text.UTF8Encoding($false)
$OutputEncoding=[Console]::OutputEncoding
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
Import-Module (Join-Path $PSHOME 'Modules/Microsoft.PowerShell.Security/Microsoft.PowerShell.Security.psd1') -ErrorAction Stop
. (Join-Path $PSScriptRoot 'signature.ps1')
$PayloadDirectory=[IO.Path]::GetFullPath($PayloadDirectory)
$SourceExecutable=[IO.Path]::GetFullPath($SourceExecutable)
$certificatePath=Join-Path $PayloadDirectory 'publisher.cer'
$bundle=Get-Content (Join-Path $PayloadDirectory 'bundle.json') -Raw -Encoding UTF8|ConvertFrom-Json
$root=Split-Path (Split-Path (Split-Path $PSScriptRoot -Parent) -Parent) -Parent
$temporary=Join-Path $root ('.tmp/remotesend-signature-tests/'+[guid]::NewGuid().ToString('N'))
New-Item $temporary -ItemType Directory -Force|Out-Null
function Assert-Rejected([string]$Path,[string]$Thumbprint,[string]$Case) {
 $rejected=$false
 try { Assert-DeploymentSignature -Path $Path -CertificatePath $certificatePath -ExpectedThumbprint $Thumbprint } catch { $rejected=$true }
 if(-not $rejected){throw "错误接纳：$Case"}
 Write-Host "PASS 拒绝 $Case"
}
$certificate=New-Object Security.Cryptography.X509Certificates.X509Certificate2($certificatePath)
try {
 # Rule: 调用真实系统 SIP，不改变任何用户证书库或应用注册。
 foreach($file in @($SourceExecutable,(Join-Path $PayloadDirectory 'RemoteSendShell.dll'),(Join-Path $PayloadDirectory 'RemoteSend.Identity.msix'))){
  Assert-DeploymentSignature -Path $file -CertificatePath $certificatePath -ExpectedThumbprint $bundle.certificateThumbprint
  Write-Host ('PASS 验证 '+[IO.Path]::GetFileName($file))
 }
 Assert-Rejected $SourceExecutable ('0'*40) '错误的证书指纹'
 Assert-Rejected (Join-Path $env:SystemRoot 'System32/kernel32.dll') $bundle.certificateThumbprint '其他发布者的文件'
 $unsigned=Join-Path $temporary 'unsigned.exe'
 [IO.File]::WriteAllText($unsigned,'unsigned')
 Assert-Rejected $unsigned $bundle.certificateThumbprint '无签名文件'
 # Rule: 修改 PE 第一节的内容，保留证书表；避免只验证证书存在而漏掉文件完整性。
 $tamperedExe=Join-Path $temporary 'tampered.exe'
 $bytes=[IO.File]::ReadAllBytes($SourceExecutable)
 $pe=[BitConverter]::ToInt32($bytes,0x3c)
 $section=$pe+24+[BitConverter]::ToUInt16($bytes,$pe+20)
 $raw=[BitConverter]::ToUInt32($bytes,$section+20)
 $bytes[$raw]=$bytes[$raw] -bxor 1
 [IO.File]::WriteAllBytes($tamperedExe,$bytes)
 if([RemoteSendPinnedTrust]::Verify($tamperedExe,$certificate) -eq 0){throw '系统验证错误接纳被篡改的 PE 内容'}
 Assert-Rejected $tamperedExe $bundle.certificateThumbprint '被篡改的 EXE 内容'
 # Rule: 保留 AppxSignature.p7x，仅改一个实际载荷，要求 SIP 拒绝包摘要不符。
 Add-Type -AssemblyName System.IO.Compression
 Add-Type -AssemblyName System.IO.Compression.FileSystem
 $tamperedPackage=Join-Path $temporary 'tampered.msix'
 Copy-Item (Join-Path $PayloadDirectory 'RemoteSend.Identity.msix') $tamperedPackage
 $zip=[IO.Compression.ZipFile]::Open($tamperedPackage,[IO.Compression.ZipArchiveMode]::Update)
 try {
  $entry=$zip.GetEntry('Assets/StoreLogo.png')
  if(-not $entry){throw '签名测试缺少身份包图标载荷'}
  $stream=$entry.Open()
  try{$first=$stream.ReadByte();$stream.Position=0;$stream.WriteByte($first -bxor 1)}finally{$stream.Dispose()}
 } finally {$zip.Dispose()}
 if([RemoteSendPinnedTrust]::Verify($tamperedPackage,$certificate) -eq 0){throw '系统验证错误接纳被篡改的 MSIX 载荷'}
 Assert-Rejected $tamperedPackage $bundle.certificateThumbprint '被篡改的 MSIX 载荷'
} finally {
 $certificate.Dispose()
 Remove-Item $temporary -Recurse -Force
}
