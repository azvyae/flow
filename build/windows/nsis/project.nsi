Unicode true
RequestExecutionLevel user
ManifestDPIAware true

!include "MUI2.nsh"
!include "x64.nsh"

!define MUI_ICON "build\windows\icon.ico"
!define MUI_UNICON "build\windows\icon.ico"
!define MUI_ABORTWARNING
!define UNINSTALL_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\dev.azvya.flow"

; NSIS on Windows only finds files behind backslashes.
!searchreplace WORK_DIR "${FLOW_WORK_DIR}" "/" "\"

Name "Flow"
OutFile "${FLOW_OUTPUT}"
InstallDir "$LOCALAPPDATA\Programs\Flow"
InstallDirRegKey HKCU "${UNINSTALL_KEY}" "InstallLocation"
VIProductVersion "${FLOW_VERSION}.0"
VIFileVersion "${FLOW_VERSION}.0"
VIAddVersionKey "CompanyName" "Azvya"
VIAddVersionKey "FileDescription" "Flow Installer"
VIAddVersionKey "ProductName" "Flow"
VIAddVersionKey "ProductVersion" "${FLOW_VERSION}"
VIAddVersionKey "FileVersion" "${FLOW_VERSION}"
VIAddVersionKey "LegalCopyright" "© 2026 Azvya Erstevan"

!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Function .onInit
  ${IfNot} ${RunningX64}
    MessageBox MB_ICONSTOP "Flow needs a 64-bit version of Windows." /SD IDOK
    SetErrorLevel 1
    Abort
  ${EndIf}
FunctionEnd

Section "Flow"
  SetShellVarContext current
  SetOutPath "$INSTDIR"
  File "${WORK_DIR}\flow.exe"
  File "LICENSE"
  File "THIRD_PARTY_NOTICES.txt"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  CreateShortcut "$SMPROGRAMS\Flow.lnk" "$INSTDIR\flow.exe"

  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayName" "Flow"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayVersion" "${FLOW_VERSION}"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "Publisher" "Azvya"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayIcon" "$INSTDIR\flow.exe"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "NoRepair" 1
SectionEnd

Section "Uninstall"
  SetShellVarContext current
  Delete "$SMPROGRAMS\Flow.lnk"
  Delete "$INSTDIR\flow.exe"
  Delete "$INSTDIR\LICENSE"
  Delete "$INSTDIR\THIRD_PARTY_NOTICES.txt"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
  DeleteRegKey HKCU "${UNINSTALL_KEY}"
SectionEnd
