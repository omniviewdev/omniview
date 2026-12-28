# Builds Omniview_<version>_windows_<arch>_setup.exe, the per-user Windows installer.
#
# Omniview updates itself by renaming Omniview.exe aside and moving the new
# executable into the same folder without elevation, so the installer puts it in
# a folder the user owns (%LOCALAPPDATA%\Programs\Omniview) and never asks for admin.
#
# Build it with build/windows/installer/build-installer.sh, which supplies:
#   makensis -WX -DOMNIVIEW_EXE=<Omniview.exe> -DOMNIVIEW_ARCH=<amd64|arm64> -DOMNIVIEW_VERSION=<version> \
#     -DOMNIVIEW_FILE_VERSION=<a.b.c.d> -DWEBVIEW2_BOOTSTRAPPER=<MicrosoftEdgeWebview2Setup.exe> \
#     -DOUTFILE=<setup.exe> build/windows/installer/project.nsi

Unicode true
ManifestDPIAware true
SetCompressor /SOLID lzma

!ifndef OMNIVIEW_EXE | OMNIVIEW_ARCH | OMNIVIEW_VERSION | OMNIVIEW_FILE_VERSION | WEBVIEW2_BOOTSTRAPPER | OUTFILE
  !error "Define OMNIVIEW_EXE, OMNIVIEW_ARCH, OMNIVIEW_VERSION, OMNIVIEW_FILE_VERSION, WEBVIEW2_BOOTSTRAPPER and OUTFILE"
!endif

!define INSTALL_DIR "$LOCALAPPDATA\Programs\Omniview"
!define UNINSTALL_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\Omniview"
!define WEBVIEW2_CLIENT "Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}"

!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "FileFunc.nsh"
!include "WinVer.nsh"
!include "x64.nsh"

Name "Omniview"
OutFile "${OUTFILE}"
RequestExecutionLevel user

VIProductVersion "${OMNIVIEW_FILE_VERSION}"
VIFileVersion "${OMNIVIEW_FILE_VERSION}"
VIAddVersionKey "ProductName" "Omniview"
VIAddVersionKey "CompanyName" "Omniview"
VIAddVersionKey "LegalCopyright" "(c) Omniview"
VIAddVersionKey "FileDescription" "Omniview Setup"
VIAddVersionKey "ProductVersion" "${OMNIVIEW_VERSION}"
VIAddVersionKey "FileVersion" "${OMNIVIEW_VERSION}"

!define MUI_ICON "../icon.ico"
!define MUI_UNICON "../icon.ico"
!define MUI_ABORTWARNING
!define MUI_FINISHPAGE_RUN "$INSTDIR\Omniview.exe"
!define MUI_FINISHPAGE_RUN_TEXT "Run Omniview"

!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

# The folder is fixed: /D= is ignored, because a folder the user cannot write breaks updates.
Function .onInit
  ${IfNot} ${AtLeastWin10}
    MessageBox MB_OK|MB_ICONSTOP "Omniview requires Windows 10 or later." /SD IDOK
    SetErrorLevel 64
    Abort
  ${EndIf}
!if "${OMNIVIEW_ARCH}" == "arm64"
  ${IfNot} ${IsNativeARM64}
    MessageBox MB_OK|MB_ICONSTOP "This setup is for Windows on Arm. Download the windows_amd64 setup of Omniview." /SD IDOK
    SetErrorLevel 65
    Abort
  ${EndIf}
!else
  ${IfNot} ${IsNativeAMD64}
    MessageBox MB_OK|MB_ICONSTOP "This setup requires 64-bit (x64) Windows. For Windows on Arm, download the windows_arm64 setup of Omniview." /SD IDOK
    SetErrorLevel 65
    Abort
  ${EndIf}
!endif
  SetShellVarContext current
  SetRegView 64
  StrCpy $INSTDIR "${INSTALL_DIR}"
FunctionEnd

# Omniview cannot start without the WebView2 Runtime, so a failed runtime install
# stops setup before anything of Omniview is written.
Section "Omniview"
  # An empty, missing or 0.0.0.0 pv means the runtime is not installed.
  ReadRegStr $0 HKLM "SOFTWARE\WOW6432Node\${WEBVIEW2_CLIENT}" "pv"
  ReadRegStr $1 HKCU "Software\${WEBVIEW2_CLIENT}" "pv"
  ${If} $0 == "0.0.0.0"
    StrCpy $0 ""
  ${EndIf}
  ${If} $1 == "0.0.0.0"
    StrCpy $1 ""
  ${EndIf}
  ${If} $0 == ""
  ${AndIf} $1 == ""
    DetailPrint "Installing the WebView2 Runtime"
    InitPluginsDir
    SetOutPath "$PLUGINSDIR"
    File "/oname=MicrosoftEdgeWebview2Setup.exe" "${WEBVIEW2_BOOTSTRAPPER}"
    ClearErrors
    ExecWait '"$PLUGINSDIR\MicrosoftEdgeWebview2Setup.exe" /silent /install' $0
    ${If} ${Errors}
    ${OrIf} $0 != 0
      DetailPrint "The WebView2 Runtime installer failed (exit code $0)."
      MessageBox MB_OK|MB_ICONSTOP "The WebView2 Runtime, which Omniview needs, could not be installed. Connect to the internet and run setup again." /SD IDOK
      SetErrorLevel 66
      Abort
    ${EndIf}
  ${EndIf}

  SetOutPath "$INSTDIR"
  File "/oname=Omniview.exe" "${OMNIVIEW_EXE}"
  WriteUninstaller "$INSTDIR\uninstall.exe"

  # Omniview.exe carries no icon resource and the updater replaces it, so the
  # shortcut and the uninstall entry take the icon from uninstall.exe.
  CreateShortcut "$SMPROGRAMS\Omniview.lnk" "$INSTDIR\Omniview.exe" "" "$INSTDIR\uninstall.exe" 0

  # No DisplayVersion: the updater replaces Omniview.exe, so a version written here would go stale.
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayName" "Omniview"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "Publisher" "Omniview"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayIcon" "$INSTDIR\uninstall.exe,0"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegStr HKCU "${UNINSTALL_KEY}" "QuietUninstallString" '"$INSTDIR\uninstall.exe" /S'
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "NoRepair" 1
  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "EstimatedSize" $0
SectionEnd

Function un.onInit
  SetShellVarContext current
  SetRegView 64
  StrCpy $INSTDIR "${INSTALL_DIR}"
FunctionEnd

# The whole folder goes: it also holds the updater's Omniview.exe.old.* asides and
# staging folders. User data lives in the profile, never here.
# A running Omniview.exe cannot be deleted; then nothing is removed, so the
# uninstall entry stays and the user can uninstall again after closing Omniview.
Section "Uninstall"
  ClearErrors
  Delete "$INSTDIR\Omniview.exe"
  ${If} ${Errors}
    MessageBox MB_OK|MB_ICONSTOP "Close Omniview, then uninstall again." /SD IDOK
    SetErrorLevel 67
    Abort
  ${EndIf}
  RMDir /r "$INSTDIR"
  Delete "$SMPROGRAMS\Omniview.lnk"
  DeleteRegKey HKCU "${UNINSTALL_KEY}"
SectionEnd
