Unicode true
RequestExecutionLevel user
ManifestDPIAware true
!include "MUI2.nsh"
!include "x64.nsh"

!define UNINSTALL_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\MO-Workshop"
!define VERSION "2.0.1"

Name "心灵终结联机版本管家"
OutFile "${OUTPUT}"
InstallDir "$LOCALAPPDATA\Programs\MO-Workshop"
InstallDirRegKey HKCU "${UNINSTALL_KEY}" "InstallLocation"
ShowInstDetails nevershow
ShowUninstDetails nevershow
SetCompressor /SOLID lzma
VIProductVersion "${VERSION}.0"
VIAddVersionKey /LANG=2052 "ProductName" "心灵终结联机版本管家"
VIAddVersionKey /LANG=2052 "FileDescription" "私人联机玩法库安装程序"
VIAddVersionKey /LANG=2052 "FileVersion" "${VERSION}"
VIAddVersionKey /LANG=2052 "LegalCopyright" "私人联机工具"
!define MUI_DIRECTORYPAGE_TEXT_TOP "选择版本管家的安装位置。打开管家后，再在界面里选择心灵终结的游戏目录。"
!define MUI_PAGE_CUSTOMFUNCTION_LEAVE CheckInstallDirectory
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_RUN "$INSTDIR\MO-Workshop.exe"
!define MUI_FINISHPAGE_RUN_TEXT "打开联机版本管家"
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "SimpChinese"

Function .onInit
  ${IfNot} ${RunningX64}
    MessageBox MB_ICONSTOP "此版本需要 64 位 Windows。"
    Abort
  ${EndIf}
FunctionEnd

Function CheckInstallDirectory
  IfFileExists "$INSTDIR\MO-Workshop.exe" 0 check_conflicts
  IfFileExists "$INSTDIR\Uninstall.exe" done

check_conflicts:
  IfFileExists "$INSTDIR\MO-Workshop.exe" occupied
  IfFileExists "$INSTDIR\Uninstall.exe" occupied
  IfFileExists "$INSTDIR\connection.json" occupied
  IfFileExists "$INSTDIR\使用说明.txt" occupied
  IfFileExists "$INSTDIR\LICENSE.txt" occupied done

occupied:
  MessageBox MB_ICONEXCLAMATION "这个文件夹里已有安装器要写入的同名文件。请另选一个文件夹。" /SD IDOK
  Abort

done:
FunctionEnd

Section "安装"
  IfSilent 0 +2
  Call CheckInstallDirectory
  SetShellVarContext current
  SetOutPath "$INSTDIR"
  File "/oname=MO-Workshop.exe" "${PAYLOAD}/MO-Workshop.exe"
  File "/oname=connection.json" "${PAYLOAD}/connection.json"
  File "/oname=使用说明.txt" "${PAYLOAD}/使用说明.txt"
  File "/oname=LICENSE.txt" "${PAYLOAD}/LICENSE.txt"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  CreateShortCut "$DESKTOP\心灵终结联机版本管家.lnk" "$INSTDIR\MO-Workshop.exe"
  CreateShortCut "$SMPROGRAMS\心灵终结联机版本管家.lnk" "$INSTDIR\MO-Workshop.exe"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayName" "心灵终结联机版本管家"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayIcon" "$INSTDIR\MO-Workshop.exe"
SectionEnd

Section "Uninstall"
  SetShellVarContext current
  ReadRegStr $0 HKCU "${UNINSTALL_KEY}" "InstallLocation"
  ${If} $0 == "$INSTDIR"
    Delete "$DESKTOP\心灵终结联机版本管家.lnk"
    Delete "$SMPROGRAMS\心灵终结联机版本管家.lnk"
    DeleteRegKey HKCU "${UNINSTALL_KEY}"
  ${EndIf}
  Delete "$INSTDIR\MO-Workshop.exe"
  Delete "$INSTDIR\connection.json"
  Delete "$INSTDIR\使用说明.txt"
  Delete "$INSTDIR\LICENSE.txt"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
SectionEnd
