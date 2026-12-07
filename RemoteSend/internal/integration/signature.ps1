function Assert-DeploymentSignature {
 param([string]$Path,[string]$CertificatePath,[string]$ExpectedThumbprint)
 $Path = (Resolve-Path -LiteralPath $Path).ProviderPath
 $CertificatePath = (Resolve-Path -LiteralPath $CertificatePath).ProviderPath
 $certificate = New-Object Security.Cryptography.X509Certificates.X509Certificate2($CertificatePath)
 try {
  $usage = @($certificate.Extensions | Where-Object { $_.Oid.Value -eq '2.5.29.37' } | ForEach-Object { $_.EnhancedKeyUsages } | Where-Object { $_.Value -eq '1.3.6.1.5.5.7.3.3' })
  if ($certificate.HasPrivateKey -or $certificate.Subject -ne 'CN=RemoteSend' -or $certificate.Thumbprint -ne $ExpectedThumbprint -or $certificate.NotBefore -gt (Get-Date) -or $certificate.NotAfter -le (Get-Date) -or -not $usage.Count) {
   throw '内嵌公钥证书的身份、有效期或代码签名用途无效。'
  }
  # Rule: 此处只提取签名者；Authenticode 默认的根信任策略不等于本应用的公钥定点信任策略。
  $signature = Get-AuthenticodeSignature -LiteralPath $Path
  if (-not $signature.SignerCertificate -or $signature.SignerCertificate.Thumbprint -ne $ExpectedThumbprint) { throw "文件发布者与内嵌公钥不匹配：$Path" }
  if (-not ('RemoteSendPinnedTrust' -as [type])) {
   Add-Type -TypeDefinition @'
using System;
using System.ComponentModel;
using System.Runtime.InteropServices;
using System.Security.Cryptography.X509Certificates;
public static class RemoteSendPinnedTrust {
 [StructLayout(LayoutKind.Sequential)] struct EngineConfig {
  public uint size; public IntPtr restrictedRoot, restrictedTrust, restrictedOther;
  public uint additionalCount; public IntPtr additional;
  public uint flags, timeout, maximum, cycle; public IntPtr exclusiveRoot, exclusivePeople; public uint exclusiveFlags;
 }
 [StructLayout(LayoutKind.Sequential)] struct Usage { public uint count; public IntPtr identifiers; }
 [StructLayout(LayoutKind.Sequential)] struct UsageMatch { public uint type; public Usage usage; }
 [StructLayout(LayoutKind.Sequential)] struct ChainParameters { public uint size; public UsageMatch requestedUsage; }
 [StructLayout(LayoutKind.Sequential)] struct ChainCreate { public uint size; public IntPtr engine, parameters; public uint flags; public IntPtr reserved; }
 [StructLayout(LayoutKind.Sequential)] struct ChainPolicy { public uint size; public IntPtr signer, counterSigner, callback, argument; }
 [StructLayout(LayoutKind.Sequential, CharSet=CharSet.Unicode)] struct FileInfo { public uint size; [MarshalAs(UnmanagedType.LPWStr)] public string path; public IntPtr file, subject; }
 [StructLayout(LayoutKind.Sequential)] struct TrustData {
  public uint size; public IntPtr policy, sip; public uint ui, revocation, choice;
  public IntPtr file; public uint action; public IntPtr state, url; public uint flags, context; public IntPtr settings;
 }
 [DllImport("crypt32.dll",SetLastError=true)] static extern IntPtr CertOpenStore(IntPtr provider,uint encoding,IntPtr crypt,uint flags,IntPtr parameter);
 [DllImport("crypt32.dll",SetLastError=true)] static extern bool CertAddCertificateContextToStore(IntPtr store,IntPtr certificate,uint disposition,IntPtr context);
 [DllImport("crypt32.dll",SetLastError=true)] static extern bool CertCreateCertificateChainEngine(ref EngineConfig config,out IntPtr engine);
 [DllImport("crypt32.dll")] static extern void CertFreeCertificateChainEngine(IntPtr engine);
 [DllImport("crypt32.dll")] static extern bool CertCloseStore(IntPtr store,uint flags);
 [DllImport("wintrust.dll",ExactSpelling=true)] static extern int WinVerifyTrust(IntPtr window,ref Guid action,ref TrustData data);
 static IntPtr Allocate<T>(T value) { var memory=Marshal.AllocHGlobal(Marshal.SizeOf(typeof(T))); Marshal.StructureToPtr(value,memory,false); return memory; }
 public static int Verify(string path, X509Certificate2 certificate) {
  IntPtr store=IntPtr.Zero,engine=IntPtr.Zero,oid=IntPtr.Zero,identifiers=IntPtr.Zero,parameters=IntPtr.Zero,create=IntPtr.Zero,policy=IntPtr.Zero,file=IntPtr.Zero;
  // Rule: 通用链验证仍调用系统 SIP 校验 EXE、DLL 和 MSIX 的签名及内容摘要。
  var action=new Guid("fc451c16-ac75-11d1-b4b8-00c04fb66ea0");var data=new TrustData();
  try {
   // Rule: 信任只存在本次调用的内存证书库，不导入系统根证书，也不忽略链错误。
   store=CertOpenStore(new IntPtr(2),0,IntPtr.Zero,0x2000,IntPtr.Zero);if(store==IntPtr.Zero)throw new Win32Exception();
   if(!CertAddCertificateContextToStore(store,certificate.Handle,4,IntPtr.Zero))throw new Win32Exception();
   var config=new EngineConfig {size=(uint)Marshal.SizeOf(typeof(EngineConfig)),exclusiveRoot=store,exclusivePeople=store};
   if(!CertCreateCertificateChainEngine(ref config,out engine))throw new Win32Exception();
   oid=Marshal.StringToHGlobalAnsi("1.3.6.1.5.5.7.3.3");identifiers=Marshal.AllocHGlobal(IntPtr.Size);Marshal.WriteIntPtr(identifiers,oid);
   parameters=Allocate(new ChainParameters {size=(uint)Marshal.SizeOf(typeof(ChainParameters)),requestedUsage=new UsageMatch {usage=new Usage {count=1,identifiers=identifiers}}});
   // Rule: 定点公钥信任和仅缓存链解析，不向外联网查找本地自签名证书的根或吊销列表。
   create=Allocate(new ChainCreate {size=(uint)Marshal.SizeOf(typeof(ChainCreate)),engine=engine,parameters=parameters,flags=0x80000400});
   policy=Allocate(new ChainPolicy {size=(uint)Marshal.SizeOf(typeof(ChainPolicy)),signer=create});
   file=Allocate(new FileInfo {size=(uint)Marshal.SizeOf(typeof(FileInfo)),path=path});
   data=new TrustData {size=(uint)Marshal.SizeOf(typeof(TrustData)),policy=policy,ui=2,choice=1,file=file,action=1,flags=0x3010};
   return WinVerifyTrust(new IntPtr(-1),ref action,ref data);
  } finally {
   if(data.state!=IntPtr.Zero){data.action=2;WinVerifyTrust(new IntPtr(-1),ref action,ref data);}
   if(file!=IntPtr.Zero){Marshal.DestroyStructure(file,typeof(FileInfo));Marshal.FreeHGlobal(file);}
   foreach(var memory in new[]{policy,create,parameters,identifiers,oid})if(memory!=IntPtr.Zero)Marshal.FreeHGlobal(memory);
   if(engine!=IntPtr.Zero)CertFreeCertificateChainEngine(engine);if(store!=IntPtr.Zero)CertCloseStore(store,0);
  }
 }
}
'@ -ErrorAction Stop
  }
  $result = [RemoteSendPinnedTrust]::Verify($Path,$certificate)
  if ($result -ne 0) {
   $detail = [Runtime.InteropServices.Marshal]::GetExceptionForHR($result).Message
   throw ('文件数字签名验证失败：{0} (0x{1:X8}：{2})' -f $Path,$result,$detail)
  }
 } finally { $certificate.Dispose() }
}
