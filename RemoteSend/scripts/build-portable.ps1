param(
 [Parameter(Mandatory=$true)][string]$Architecture,
 [Parameter(Mandatory=$true)][string]$MakeAppx,
 [Parameter(Mandatory=$true)][string]$SignTool,
 [ValidateRange(0,65535)][int]$PackageRevision = 0,
 [string]$CertificateThumbprint = ''
)
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
# Rule: 避免继承 PowerShell 7 的模块路径导致 Windows PowerShell 证书驱动加载失败。
Import-Module (Join-Path $PSHOME 'Modules/Microsoft.PowerShell.Security/Microsoft.PowerShell.Security.psd1') -ErrorAction Stop
$root=Split-Path $PSScriptRoot -Parent
. (Join-Path $root 'internal/integration/signature.ps1')
function Get-SHA256([string]$Path){$stream=[IO.File]::OpenRead($Path);$hash=[Security.Cryptography.SHA256]::Create();try{return ([BitConverter]::ToString($hash.ComputeHash($stream))).Replace('-','').ToLowerInvariant()}finally{$hash.Dispose();$stream.Dispose()}}
function Invoke-Checked([string]$Program,[string[]]$Arguments){& $Program @Arguments;if($LASTEXITCODE -ne 0){throw "$Program 失败，退出码 $LASTEXITCODE"}}
Push-Location $root
try {
 $statePath=Join-Path $root 'build/portable-state.json'
 $state=$null
 if(Test-Path $statePath){$state=Get-Content $statePath -Raw -Encoding UTF8|ConvertFrom-Json}
 $candidate=$null
 if($CertificateThumbprint){$candidate=Get-Item "Cert:\CurrentUser\My\$CertificateThumbprint"}
 elseif($state){$path='Cert:\CurrentUser\My\'+$state.certificateThumbprint;if(Test-Path $path){$candidate=Get-Item $path}}
 if(-not $candidate -and -not $CertificateThumbprint){
  $candidate=Get-ChildItem 'Cert:\CurrentUser\My' | Where-Object { $_.FriendlyName -eq 'RemoteSend Portable Build' -and $_.Subject -eq 'CN=RemoteSend' -and $_.HasPrivateKey -and $_.NotAfter -gt (Get-Date).AddDays(1) } | Sort-Object NotAfter -Descending | Select-Object -First 1
 }
 if(-not $candidate){
  $candidate=New-SelfSignedCertificate -Type CodeSigningCert -Subject 'CN=RemoteSend' -FriendlyName 'RemoteSend Portable Build' -CertStoreLocation 'Cert:\CurrentUser\My' -KeyAlgorithm RSA -KeyLength 2048 -HashAlgorithm SHA256 -KeyExportPolicy NonExportable -NotAfter (Get-Date).AddYears(2)
 }
 $usage=@($candidate.EnhancedKeyUsageList|Where-Object {$_.ObjectId -eq '1.3.6.1.5.5.7.3.3'})
 if($candidate.Subject -ne 'CN=RemoteSend' -or -not $candidate.HasPrivateKey -or $candidate.NotAfter -le (Get-Date) -or -not $usage.Count){throw '构建签名证书的身份、用途、私钥或有效期不符。'}
 # Rule: 私钥仅保留构建机，不信任到构建机或目标机；目标机由用户点击确认信任公钥。
 $base=[version]((Get-Content wails.json -Raw -Encoding UTF8|ConvertFrom-Json).info.productVersion+'.0')
 $revision=$PackageRevision
 if($state){
  $old=[version]$state.version
  if($old.Major -eq $base.Major -and $old.Minor -eq $base.Minor -and $old.Build -eq $base.Build){$revision=[Math]::Max($revision,($old.Revision+1))}
  elseif($old -gt $base){throw '不能用较低源码版本覆盖单文件发行版。'}
 }
 if($revision -gt 65535){throw '单文件包修订号耗尽，请升级产品版本。'}
 $version="$($base.Major).$($base.Minor).$($base.Build).$revision"
 $payload=Join-Path $root 'internal/integration/payload'
 $package=Join-Path $root 'build/package'
 New-Item -ItemType Directory -Force $payload|Out-Null
 Export-Certificate -Cert $candidate -FilePath (Join-Path $payload 'publisher.cer') -Force|Out-Null
 Copy-Item "build/shell-$Architecture/Release/RemoteSendShell.dll" (Join-Path $payload 'RemoteSendShell.dll') -Force
 Invoke-Checked $SignTool @('sign','/sha1',$candidate.Thumbprint,'/fd','SHA256',(Join-Path $payload 'RemoteSendShell.dll'))
 [xml]$manifest=Get-Content build/windows/AppxManifest.xml -Raw -Encoding UTF8
 $manifest.Package.Identity.Version=$version
 $manifest.Package.Identity.ProcessorArchitecture=$Architecture
 $manifest.Save((Join-Path $package 'AppxManifest.xml'))
 $identity=Join-Path $payload 'RemoteSend.Identity.msix'
 Invoke-Checked $MakeAppx @('pack','/d',$package,'/p',$identity,'/o','/nv')
 Invoke-Checked $SignTool @('sign','/sha1',$candidate.Thumbprint,'/fd','SHA256',$identity)
 $hashes=[ordered]@{}
 foreach($name in @('RemoteSendShell.dll','RemoteSend.Identity.msix','publisher.cer')){$hashes[$name]=Get-SHA256 (Join-Path $payload $name)}
 [IO.File]::WriteAllText((Join-Path $payload 'bundle.json'),([ordered]@{version=$version;architecture=$Architecture;certificateThumbprint=$candidate.Thumbprint;hashes=$hashes}|ConvertTo-Json -Depth 4),(New-Object Text.UTF8Encoding($false)))
 [IO.File]::WriteAllText($statePath,([ordered]@{version=$version;certificateThumbprint=$candidate.Thumbprint}|ConvertTo-Json),(New-Object Text.UTF8Encoding($false)))
 $goArch=if($Architecture -eq 'x64'){'amd64'}else{'arm64'}
 # Flow: 先构建 DLL/MSIX 再内嵌进最终 EXE，避免 EXE 包含自身的循环依赖。
 Invoke-Checked 'wails' @('build','-s','-platform',"windows/$goArch")
 Invoke-Checked $SignTool @('sign','/sha1',$candidate.Thumbprint,'/fd','SHA256','build/bin/RemoteSend.exe')
 foreach($file in @('build/bin/RemoteSend.exe',(Join-Path $payload 'RemoteSendShell.dll'),$identity)){
  Assert-DeploymentSignature -Path $file -CertificatePath (Join-Path $payload 'publisher.cer') -ExpectedThumbprint $candidate.Thumbprint
 }
 & (Join-Path $root 'internal/integration/signature_test.ps1') -PayloadDirectory $payload -SourceExecutable (Join-Path $root 'build/bin/RemoteSend.exe')
 & (Join-Path $root 'internal/integration/trust_test.ps1') -CertificatePath (Join-Path $payload 'publisher.cer')
 & (Join-Path $root 'internal/integration/classic_test.ps1')
 & (Join-Path $root 'internal/integration/versions_test.ps1') -PayloadDirectory $payload -SourceExecutable (Join-Path $root 'build/bin/RemoteSend.exe')
 Write-Host "单文件发行版已构建：build/bin/RemoteSend.exe，包版本 $version"
 Write-Host '只需复制这个 EXE 到目标电脑；无需 Go/Node/C++/SDK。私钥未包含在产物中。'
 Write-Host '目标机首次安装需用户确认并通过 UAC 信任本机 TrustedPeople 公钥。构建机不会自动导入信任或注册菜单。'
} finally { Pop-Location }
