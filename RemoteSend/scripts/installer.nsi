Unicode true
!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "x64.nsh"
!ifndef PAYLOAD
 !error "请通过 scripts/build.ps1 -Installer 构建"
!endif
!ifndef APP_ARCH
 !error "缺少 APP_ARCH"
!endif
; Rule: 只移除本应用已知文件，不递归删除安装目录内的其他内容。
!macro RemoveOwnedFiles DIR
 Delete "${DIR}\RemoteSend.exe"
 Delete "${DIR}\RemoteSendShell.dll"
 Delete "${DIR}\RemoteSend.Identity.msix"
 Delete "${DIR}\Register-Package.ps1"
 Delete "${DIR}\classic.ps1"
 Delete "${DIR}\Uninstall.exe"
 Delete "${DIR}\.remotesend-install"
 RMDir "${DIR}"
!macroend
Name "发送到远程服务器"
OutFile "${PAYLOAD}\RemoteSend-Setup.exe"
InstallDir "$LOCALAPPDATA\Programs\RemoteSend"
RequestExecutionLevel user
SetCompressor /SOLID lzma
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "SimpChinese"
Var PowerShell
Var HadPrevious
Function .onInit
 SetShellVarContext current
 StrCpy $INSTDIR "$LOCALAPPDATA\Programs\RemoteSend"
 ${If} ${FileExists} "$INSTDIR\*.*"
  ${IfNot} ${FileExists} "$INSTDIR\.remotesend-install"
   MessageBox MB_OK|MB_ICONSTOP "安装目录存在非本应用文件，已停止，不会移动或删除该目录。"
   Abort
  ${EndIf}
 ${EndIf}
 StrCpy $PowerShell "$WINDIR\System32\WindowsPowerShell\v1.0\powershell.exe"
 ${If} ${RunningX64}
  StrCpy $PowerShell "$WINDIR\SysNative\WindowsPowerShell\v1.0\powershell.exe"
 ${EndIf}
 InitPluginsDir
 SetOutPath "$PLUGINSDIR"
 File /oname=Register-Package.ps1 "${PAYLOAD}\Register-Package.ps1"
 ExecWait '"$PowerShell" -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$PLUGINSDIR\Register-Package.ps1" -Action Check -InstallDirectory "$INSTDIR" -Architecture "${APP_ARCH}"' $0
 ${If} $0 != 0
  MessageBox MB_OK|MB_ICONSTOP "检查失败。请确认 Windows 11、系统架构，并关闭正在运行的 RemoteSend。"
  Abort
 ${EndIf}
 ${If} ${FileExists} "$INSTDIR.rollback\*.*"
  MessageBox MB_OK|MB_ICONSTOP "存在之前未处理的程序备份：$INSTDIR.rollback。请先核实并处理，安装器不会自动删除。"
  Abort
 ${EndIf}
FunctionEnd
Section "安装"
 StrCpy $HadPrevious "0"
 ${If} ${FileExists} "$INSTDIR\*.*"
  ClearErrors
  Rename "$INSTDIR" "$INSTDIR.rollback"
  ${If} ${Errors}
   MessageBox MB_OK|MB_ICONSTOP "无法备份旧程序，请先关闭应用后重试。"
   Abort
  ${EndIf}
  StrCpy $HadPrevious "1"
 ${EndIf}
 SetOutPath "$INSTDIR"
 ClearErrors
 File "${PAYLOAD}\RemoteSend.exe"
 File "${PAYLOAD}\RemoteSendShell.dll"
 File "${PAYLOAD}\RemoteSend.Identity.msix"
 File "${PAYLOAD}\Register-Package.ps1"
 File "${PAYLOAD}\classic.ps1"
 ${If} ${Errors}
  Goto rollback
 ${EndIf}
 ExecWait '"$PowerShell" -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$INSTDIR\Register-Package.ps1" -Action Install -InstallDirectory "$INSTDIR" -Architecture "${APP_ARCH}"' $0
 ${If} $0 != 0
  Goto rollback
 ${EndIf}
 FileOpen $1 "$INSTDIR\.remotesend-install" w
 FileWrite $1 "RemoteSend.Desktop"
 FileClose $1
 WriteUninstaller "$INSTDIR\Uninstall.exe"
 CreateShortCut "$SMPROGRAMS\发送到远程服务器.lnk" "$INSTDIR\RemoteSend.exe" "--manage"
 WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\RemoteSend" "DisplayName" "发送到远程服务器"
 WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\RemoteSend" "UninstallString" '"$INSTDIR\Uninstall.exe"'
 WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\RemoteSend" "DisplayIcon" "$INSTDIR\RemoteSend.exe"
 WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\RemoteSend" "InstallLocation" "$INSTDIR"
 ${If} $HadPrevious == "1"
  ClearErrors
  !insertmacro RemoveOwnedFiles "$INSTDIR.rollback"
  ${If} ${Errors}
   MessageBox MB_OK|MB_ICONINFORMATION "安装成功，但旧程序备份仍含未清理内容：$INSTDIR.rollback。请自行核实，安装器不会递归删除。"
  ${EndIf}
 ${EndIf}
 Goto done
 rollback:
 !insertmacro RemoveOwnedFiles "$INSTDIR"
 ${If} $HadPrevious == "1"
  Rename "$INSTDIR.rollback" "$INSTDIR"
 ${EndIf}
 MessageBox MB_OK|MB_ICONSTOP "安装或身份注册失败，未退回旧版菜单。已尝试恢复程序文件；请核实原安装和可能保留的 .rollback 目录。"
 Abort
 done:
SectionEnd
Function un.onInit
 SetShellVarContext current
 StrCpy $PowerShell "$WINDIR\System32\WindowsPowerShell\v1.0\powershell.exe"
 ${If} ${RunningX64}
  StrCpy $PowerShell "$WINDIR\SysNative\WindowsPowerShell\v1.0\powershell.exe"
 ${EndIf}
FunctionEnd
Section "Uninstall"
 ExecWait '"$PowerShell" -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$INSTDIR\Register-Package.ps1" -Action Check -InstallDirectory "$INSTDIR" -Architecture "${APP_ARCH}"' $0
 ${If} $0 != 0
  MessageBox MB_OK|MB_ICONSTOP "请先关闭所有 RemoteSend 窗口再卸载。"
  Abort
 ${EndIf}
 ExecWait '"$PowerShell" -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$INSTDIR\Register-Package.ps1" -Action Uninstall -InstallDirectory "$INSTDIR" -Architecture "${APP_ARCH}"' $0
 ${If} $0 != 0
  MessageBox MB_OK|MB_ICONSTOP "身份包移除失败，已保留程序文件。"
  Abort
 ${EndIf}
 Delete "$SMPROGRAMS\发送到远程服务器.lnk"
 DeleteRegKey HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\RemoteSend"
 !insertmacro RemoveOwnedFiles "$INSTDIR"
SectionEnd
