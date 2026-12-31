; Paragrav for Desktop (Windows 11 x64) - Per-Machine NSIS Installer
; Build on Linux (ubuntu-24.04) or Windows with:
;   makensis -DAPP_VERSION="1.1.3" -DVI_VERSION="1.1.3.0" \
;            -DSTAGE_DIR="dist/desktop-stage" \
;            -DICON_FILE="desktop/assets/paragrav.ico" \
;            -DOUT_FILE="dist/Paragrav-setup-v1.1.3-windows-amd64.exe" \
;            desktop/installer/paragrav.nsi

Unicode True

!ifndef APP_VERSION
  !define APP_VERSION "0.0.0"
!endif

!ifndef VI_VERSION
  !define VI_VERSION "0.0.0.0"
!endif

!ifndef STAGE_DIR
  !define STAGE_DIR "..\..\dist\desktop-stage"
!endif

!ifndef ICON_FILE
  !define ICON_FILE "..\assets\paragrav.ico"
!endif

!ifndef OUT_FILE
  !define OUT_FILE "..\..\dist\Paragrav-setup-v${APP_VERSION}-windows-amd64.exe"
!endif

!define APP_NAME "Paragrav"
!define APP_PUBLISHER "Comzvy / Paragrav"
!define APP_URL "https://github.com/Comzvy/Paragrav"
!define APP_EXE "paragrav-desktop.exe"
!define REG_APP_KEY "Software\Paragrav"
!define REG_UNINSTALL_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\Paragrav"

!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "x64.nsh"
!include "FileFunc.nsh"

Name "${APP_NAME} ${APP_VERSION}"
OutFile "${OUT_FILE}"
InstallDir "$PROGRAMFILES64\${APP_NAME}"
InstallDirRegKey HKLM "${REG_APP_KEY}" "InstallDir"
RequestExecutionLevel admin
SetCompressor /SOLID lzma
ShowInstDetails show
ShowUnInstDetails show

VIProductVersion "${VI_VERSION}"
VIAddVersionKey "ProductName" "${APP_NAME}"
VIAddVersionKey "CompanyName" "${APP_PUBLISHER}"
VIAddVersionKey "FileDescription" "${APP_NAME} Desktop Installer (Windows x64)"
VIAddVersionKey "InternalName" "ParagravSetup"
VIAddVersionKey "OriginalFilename" "Paragrav-setup-v${APP_VERSION}-windows-amd64.exe"
VIAddVersionKey "FileVersion" "${APP_VERSION}"
VIAddVersionKey "ProductVersion" "${APP_VERSION}"
VIAddVersionKey "LegalCopyright" "Apache-2.0 - Paragrav"
VIAddVersionKey "Comments" "Official Paragrav Desktop installer (${APP_URL})"

!define MUI_ICON "${ICON_FILE}"
!define MUI_UNICON "${ICON_FILE}"
!define MUI_ABORTWARNING

!define MUI_FINISHPAGE_RUN "$INSTDIR\${APP_EXE}"
!define MUI_FINISHPAGE_RUN_TEXT "Launch ${APP_NAME}"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_LICENSE "${STAGE_DIR}\LICENSE"
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "English"

Function .onInit
  SetRegView 64
  SetShellVarContext all
  ${IfNot} ${RunningX64}
    MessageBox MB_OK|MB_ICONSTOP "${APP_NAME} requires 64-bit Windows (x64)."
    Abort
  ${EndIf}
  nsExec::ExecToStack 'tasklist /FI "IMAGENAME eq ${APP_EXE}" /NH'
  Pop $0
  Pop $1
  ${If} $0 == 0
    ${If} $1 != ""
      StrCpy $2 $1 5
      ${If} $2 != "INFO:"
        MessageBox MB_OKCANCEL|MB_ICONEXCLAMATION "${APP_NAME} (${APP_EXE}) appears to be running.$\r$\nPlease close it before continuing, or click OK to proceed anyway." IDOK +2
        Abort
      ${EndIf}
    ${EndIf}
  ${EndIf}
FunctionEnd

Function un.onInit
  SetRegView 64
  SetShellVarContext all
  nsExec::ExecToStack 'tasklist /FI "IMAGENAME eq ${APP_EXE}" /NH'
  Pop $0
  Pop $1
  ${If} $0 == 0
    ${If} $1 != ""
      StrCpy $2 $1 5
      ${If} $2 != "INFO:"
        MessageBox MB_OKCANCEL|MB_ICONEXCLAMATION "${APP_NAME} (${APP_EXE}) appears to be running.$\r$\nPlease close it before uninstalling, or click OK to proceed anyway." IDOK +2
        Abort
      ${EndIf}
    ${EndIf}
  ${EndIf}
FunctionEnd

Section "Paragrav Desktop (required)" SecMain
  SectionIn RO
  SetOutPath "$INSTDIR"

  ; Remove previous web/ bundle on upgrade so stale assets do not linger
  RMDir /r "$INSTDIR\web"

  ; Clean up legacy per-user duplicate installs (%LOCALAPPDATA%\Programs\Paragrav)
  ; and stale per-user Start Menu/Desktop shortcuts that can launch an old v1.0.0 binary.
  ; NOTE: NEVER touch %LOCALAPPDATA%\Paragrav (user configs, keys, models, and logs).
  ReadEnvStr $R1 "LOCALAPPDATA"
  ${If} $R1 != ""
    ${If} ${FileExists} "$R1\Programs\${APP_NAME}\${APP_EXE}"
      RMDir /r "$R1\Programs\${APP_NAME}\web"
      Delete "$R1\Programs\${APP_NAME}\${APP_EXE}"
      Delete "$R1\Programs\${APP_NAME}\${APP_EXE}.bak"
      Delete "$R1\Programs\${APP_NAME}\paragrav.ico"
      Delete "$R1\Programs\${APP_NAME}\Uninstall.exe"
      RMDir "$R1\Programs\${APP_NAME}"
    ${EndIf}
  ${EndIf}
  SetShellVarContext current
  Delete "$SMPROGRAMS\${APP_NAME}.lnk"
  Delete "$SMPROGRAMS\${APP_NAME}\${APP_NAME}.lnk"
  Delete "$SMPROGRAMS\${APP_NAME}\Uninstall ${APP_NAME}.lnk"
  RMDir "$SMPROGRAMS\${APP_NAME}"
  Delete "$DESKTOP\${APP_NAME}.lnk"
  DeleteRegKey HKCU "${REG_UNINSTALL_KEY}"
  DeleteRegKey HKCU "${REG_APP_KEY}"
  SetShellVarContext all

  File /r "${STAGE_DIR}\*.*"
  File "/oname=$INSTDIR\paragrav.ico" "${ICON_FILE}"

  WriteUninstaller "$INSTDIR\Uninstall.exe"

  ; Start Menu shortcuts (all users / per-machine)
  CreateDirectory "$SMPROGRAMS\${APP_NAME}"
  CreateShortCut "$SMPROGRAMS\${APP_NAME}\${APP_NAME}.lnk" "$INSTDIR\${APP_EXE}" "" "$INSTDIR\paragrav.ico" 0
  CreateShortCut "$SMPROGRAMS\${APP_NAME}\Uninstall ${APP_NAME}.lnk" "$INSTDIR\Uninstall.exe" "" "$INSTDIR\paragrav.ico" 0

  ; Registry metadata & Add/Remove Programs entry
  WriteRegStr HKLM "${REG_APP_KEY}" "InstallDir" "$INSTDIR"
  WriteRegStr HKLM "${REG_APP_KEY}" "Version" "${APP_VERSION}"

  WriteRegStr HKLM "${REG_UNINSTALL_KEY}" "DisplayName" "${APP_NAME}"
  WriteRegStr HKLM "${REG_UNINSTALL_KEY}" "DisplayVersion" "${APP_VERSION}"
  WriteRegStr HKLM "${REG_UNINSTALL_KEY}" "Publisher" "${APP_PUBLISHER}"
  WriteRegStr HKLM "${REG_UNINSTALL_KEY}" "URLInfoAbout" "${APP_URL}"
  WriteRegStr HKLM "${REG_UNINSTALL_KEY}" "DisplayIcon" "$INSTDIR\paragrav.ico"
  WriteRegStr HKLM "${REG_UNINSTALL_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKLM "${REG_UNINSTALL_KEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKLM "${REG_UNINSTALL_KEY}" "QuietUninstallString" '"$INSTDIR\Uninstall.exe" /S'
  WriteRegDWORD HKLM "${REG_UNINSTALL_KEY}" "NoModify" 1
  WriteRegDWORD HKLM "${REG_UNINSTALL_KEY}" "NoRepair" 1

  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  IntFmt $0 "0x%08X" $0
  WriteRegDWORD HKLM "${REG_UNINSTALL_KEY}" "EstimatedSize" "$0"
SectionEnd

Section "Create Desktop Shortcut" SecDesktopShortcut
  CreateShortCut "$DESKTOP\${APP_NAME}.lnk" "$INSTDIR\${APP_EXE}" "" "$INSTDIR\paragrav.ico" 0
SectionEnd

!insertmacro MUI_FUNCTION_DESCRIPTION_BEGIN
  !insertmacro MUI_DESCRIPTION_TEXT ${SecMain} "Installs ${APP_NAME} Desktop, bundled WebView UI, Start Menu shortcuts, and uninstaller."
  !insertmacro MUI_DESCRIPTION_TEXT ${SecDesktopShortcut} "Places a ${APP_NAME} shortcut on the Desktop for all users."
!insertmacro MUI_FUNCTION_DESCRIPTION_END

Section "Uninstall"
  ; Remove shortcuts
  Delete "$DESKTOP\${APP_NAME}.lnk"
  Delete "$SMPROGRAMS\${APP_NAME}\${APP_NAME}.lnk"
  Delete "$SMPROGRAMS\${APP_NAME}\Uninstall ${APP_NAME}.lnk"
  RMDir "$SMPROGRAMS\${APP_NAME}"

  ; Remove installed program files and updater staging leftovers
  Delete "$INSTDIR\${APP_EXE}"
  Delete "$INSTDIR\${APP_EXE}.bak"
  Delete "$INSTDIR\.${APP_EXE}.new"
  Delete "$INSTDIR\paragrav.ico"
  Delete "$INSTDIR\LICENSE"
  Delete "$INSTDIR\NOTICE"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir /r "$INSTDIR\web"
  RMDir /r "$INSTDIR\.web.new"
  RMDir /r "$INSTDIR\.web.bak"
  RMDir "$INSTDIR"

  ; Remove registry entries
  DeleteRegKey HKLM "${REG_UNINSTALL_KEY}"
  DeleteRegKey HKLM "${REG_APP_KEY}"

  ; Optionally remove user data (%LOCALAPPDATA%\Paragrav) during interactive uninstall
  IfSilent skip_user_data
  ReadEnvStr $R0 "LOCALAPPDATA"
  ${If} $R0 != ""
    ${If} ${FileExists} "$R0\${APP_NAME}\*.*"
      MessageBox MB_YESNO|MB_ICONQUESTION|MB_DEFBUTTON2 \
        "Do you also want to delete ${APP_NAME} user data (configs, API keys, logs, and local models) in:$\r$\n$\r$\n$R0\${APP_NAME}?" \
        IDYES delete_user_data IDNO skip_user_data
      delete_user_data:
        RMDir /r "$R0\${APP_NAME}"
    ${EndIf}
  ${EndIf}
  skip_user_data:
SectionEnd
