; Per-user, shared installation slot. Full and Lite deliberately have the same
; executable path, shortcut target and Add/Remove Programs identity.
Unicode true
ManifestDPIAware true
RequestExecutionLevel user
SetCompressor zlib
SetOverwrite on
!include "MUI2.nsh"
!include "FileFunc.nsh"
!include "LogicLib.nsh"
!include "x64.nsh"

!ifdef TESTROOT
  !define CLIENT "${TESTROOT}\App"
  !define KEY "Software\CalibrenoSetupTests\${TESTID}"
  !define REG "${KEY}\Uninstall"
  !define SCHEMES "${KEY}\Classes"
  !define LINK "${TESTROOT}\Calibreno.lnk"
  !define DESKTOP_LINK "${TESTROOT}\Desktop.lnk"
!else
  !define CLIENT "$LOCALAPPDATA\Programs\Calibreno"
  !define REG "Software\Microsoft\Windows\CurrentVersion\Uninstall\org.randynamic.dalibre"
  !define SCHEMES "Software\Classes"
  !define LINK "$SMPROGRAMS\Calibreno.lnk"
  !define DESKTOP_LINK "$DESKTOP\Calibreno.lnk"
!endif

!if "${EDITION}" == "lite"
  !define DISPLAY "Calibreno Lite"
!else
  !define DISPLAY "Calibreno"
!endif
Name "${DISPLAY} ${VERSION}"
OutFile "${OUTPUT}"
InstallDir "${CLIENT}"
InstallDirRegKey HKCU "${REG}" "InstallLocation"
BrandingText "Calibreno"
VIProductVersion "${VERSION}.0"
VIAddVersionKey "FileDescription" "${DISPLAY} Setup"
VIAddVersionKey "ProductName" "${DISPLAY}"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "LegalCopyright" "Calibreno"
!define MUI_ICON "${ICON}"
!define MUI_UNICON "${ICON}"
!define MUI_WELCOMEPAGE_TEXT "安装向导将为当前用户安装 ${DISPLAY}。$\r$\n$\r$\n请先退出正在运行的 Calibreno。两个版本共用一个安装位置，切换版本会保留书库、阅读记录和个人设置。"
!define MUI_FINISHPAGE_RUN "$INSTDIR\Calibreno.exe"
!define MUI_FINISHPAGE_SHOWREADME
!define MUI_FINISHPAGE_SHOWREADME_TEXT "创建桌面快捷方式"
!define MUI_FINISHPAGE_SHOWREADME_FUNCTION DesktopLink
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "SimpChinese"

Var switches
Var result
Var params

!macro StopSetup code reason
  MessageBox MB_OK|MB_ICONEXCLAMATION "${reason}" /SD IDOK
  SetErrorLevel ${code}
  Quit
!macroend

!macro CheckResult
  ${If} $result == 3
    !insertmacro StopSetup 3 "程序正在运行或安装目录被占用。请退出 Calibreno 后再试。"
  ${ElseIf} $result == 4
    !insertmacro StopSetup 4 "无法确认安装目录中的文件归属。请检查目录后再试。"
  ${ElseIf} $result != 0
    !insertmacro StopSetup 5 "未能完成安装或卸载。请检查磁盘空间和文件权限，关闭占用文件的程序后重试。"
  ${EndIf}
!macroend

!macro RegisterLink scheme
  !ifdef TESTROOT
    ReadRegStr $0 HKCU "${SCHEMES}\${scheme}\shell\open\command" ""
  !else
    ReadRegStr $0 HKCR "${scheme}\shell\open\command" ""
  !endif
  ${If} $0 == ""
  ${OrIf} $0 == '"$INSTDIR\Calibreno.exe" "%1"'
    WriteRegStr HKCU "${SCHEMES}\${scheme}" "" "URL:Calibreno"
    WriteRegStr HKCU "${SCHEMES}\${scheme}" "URL Protocol" ""
    WriteRegStr HKCU "${SCHEMES}\${scheme}\DefaultIcon" "" '"$INSTDIR\Calibreno.exe",0'
    WriteRegStr HKCU "${SCHEMES}\${scheme}\shell\open\command" "" '"$INSTDIR\Calibreno.exe" "%1"'
  ${EndIf}
!macroend

!macro UnregisterLink scheme
  ReadRegStr $0 HKCU "${SCHEMES}\${scheme}\shell\open\command" ""
  ${If} $0 == '"$INSTDIR\Calibreno.exe" "%1"'
    DeleteRegKey HKCU "${SCHEMES}\${scheme}"
  ${EndIf}
!macroend

Function DesktopLink
  SetOutPath "$INSTDIR"
  CreateShortCut "${DESKTOP_LINK}" "$INSTDIR\Calibreno.exe"
FunctionEnd

Section "Install"
  ${IfNot} ${RunningX64}
    !insertmacro StopSetup 2 "此安装包需要 64 位 Windows。"
  ${EndIf}
  ; Never let /D redirect an existing registration to an unrelated folder.
  ReadRegStr $0 HKCU "${REG}" "InstallLocation"
  ${If} $0 == ""
    StrCpy $0 "${CLIENT}"
  ${EndIf}
  ${If} $0 != $INSTDIR
    !insertmacro StopSetup 4 "本安装包仅支持当前用户的 Calibreno 安装目录。"
  ${EndIf}
  ${GetParameters} $params
  StrCpy $switches ""
  ClearErrors
  ${GetOptions} "$params" "/SWITCH" $0
  ${IfNot} ${Errors}
    StrCpy $switches "-switch"
  ${EndIf}
  ClearErrors
  ${GetOptions} "$params" "/DOWNGRADE" $0
  ${IfNot} ${Errors}
    StrCpy $switches "$switches -downgrade"
  ${EndIf}
  InitPluginsDir
  SetOutPath "$PLUGINSDIR"
  File /oname=setup.exe "${HELPER}"
  SetCompress off
  File /oname=payload.zip "${ARCHIVE}"
  SetCompress auto
  WriteUninstaller "$PLUGINSDIR\Uninstall.exe"
  DetailPrint "正在校验并安装 ${DISPLAY} …"
  install_retry:
  nsExec::ExecToStack '"$PLUGINSDIR\setup.exe" -dir "$INSTDIR" -edition ${EDITION} -zip "$PLUGINSDIR\payload.zip" -sha256 ${DIGEST} $switches'
  Pop $result
  Pop $0
  DetailPrint "$0"
  ${If} $result == 6
    MessageBox MB_YESNO|MB_ICONQUESTION|MB_DEFBUTTON2 "将切换至 ${DISPLAY} 并替换现有程序。书库和阅读资料会保留。继续吗？" /SD IDNO IDYES switch_edition
    SetErrorLevel 6
    Quit
    switch_edition:
    StrCpy $switches "$switches -switch"
    Goto install_retry
  ${ElseIf} $result == 7
    MessageBox MB_YESNO|MB_ICONQUESTION|MB_DEFBUTTON2 "当前已安装较新版本。请先备份个人资料，旧版本可能无法读取新格式的数据。仍要回退吗？" /SD IDNO IDYES downgrade
    SetErrorLevel 7
    Quit
    downgrade:
    StrCpy $switches "$switches -downgrade"
    Goto install_retry
  ${EndIf}
  !insertmacro CheckResult
  SetOutPath "$INSTDIR"
  ClearErrors
  WriteRegStr HKCU "${REG}" "DisplayName" "${DISPLAY}"
  WriteRegStr HKCU "${REG}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${REG}" "Edition" "${EDITION}"
  WriteRegStr HKCU "${REG}" "Publisher" "Calibreno"
  WriteRegStr HKCU "${REG}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${REG}" "DisplayIcon" "$INSTDIR\Calibreno.exe"
  WriteRegStr HKCU "${REG}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKCU "${REG}" "QuietUninstallString" '"$INSTDIR\Uninstall.exe" /S'
  WriteRegDWORD HKCU "${REG}" "NoModify" 1
  WriteRegDWORD HKCU "${REG}" "NoRepair" 1
  CreateShortCut "${LINK}" "$INSTDIR\Calibreno.exe"
  ${If} ${Errors}
    !insertmacro StopSetup 8 "程序已安装，但无法登记卸载信息或快捷方式。请重新运行安装包修复。"
  ${EndIf}
  !insertmacro RegisterLink "calibreno"
  !insertmacro RegisterLink "dalibre"
  SetErrorLevel 0
SectionEnd

Section "Uninstall"
  ReadRegStr $0 HKCU "${REG}" "InstallLocation"
  ${If} $0 != $INSTDIR
    !insertmacro StopSetup 4 "当前程序目录与已登记的安装位置不符，已取消卸载。"
  ${EndIf}
  InitPluginsDir
  SetOutPath "$PLUGINSDIR"
  File /oname=setup.exe "${HELPER}"
  nsExec::ExecToStack '"$PLUGINSDIR\setup.exe" -dir "$INSTDIR" -remove'
  Pop $result
  Pop $0
  DetailPrint "$0"
  !insertmacro CheckResult
  !insertmacro UnregisterLink "calibreno"
  !insertmacro UnregisterLink "dalibre"
  DeleteRegKey HKCU "${REG}"
  Delete "${LINK}"
  Delete "${DESKTOP_LINK}"
  RMDir "$INSTDIR"
  !ifdef TESTROOT
    DeleteRegKey /ifempty HKCU "${SCHEMES}"
    DeleteRegKey /ifempty HKCU "${KEY}"
    DeleteRegKey /ifempty HKCU "Software\CalibrenoSetupTests"
  !endif
  SetErrorLevel 0
SectionEnd
