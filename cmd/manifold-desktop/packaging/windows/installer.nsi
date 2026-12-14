# Installs Manifold for every user of a 64-bit Windows 10 or later machine.
#
# The names, install folder and uninstall key are the ones every earlier
# installer used, so running a newer one upgrades the app in place.
#
# scripts/build-desktop-windows.ps1 -Installer defines:
#   VERSION       three-part version
#   ARCH          amd64 or arm64
#   BINARY        Manifold.exe to install
#   ICON          installer icon
#   BOOTSTRAPPER  MicrosoftEdgeWebview2Setup.exe
#   OUTPUT        installer to write
Unicode true
RequestExecutionLevel admin
ManifestDPIAware true

!include "MUI2.nsh"
!include "x64.nsh"
!include "WinVer.nsh"
!include "FileFunc.nsh"

!define UNINSTALL_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\IntelligenceManifold"
!define WEBVIEW_KEY "Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}"

Name "Manifold"
OutFile "${OUTPUT}"
InstallDir "$PROGRAMFILES64\Intelligence\Manifold"
ShowInstDetails show

VIProductVersion "${VERSION}.0"
VIFileVersion "${VERSION}.0"
VIAddVersionKey "CompanyName" "Intelligence"
VIAddVersionKey "FileDescription" "Manifold Installer"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "LegalCopyright" "Copyright ${U+00A9} 2026 Intelligence"
VIAddVersionKey "ProductName" "Manifold"

!define MUI_ICON "${ICON}"
!define MUI_UNICON "${ICON}"
!define MUI_FINISHPAGE_NOAUTOCLOSE
!define MUI_ABORTWARNING
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Function .onInit
    ${IfNot} ${AtLeastWin10}
        MessageBox MB_OK "Manifold needs Windows 10 or later." /SD IDOK
        SetErrorLevel 64
        Quit
    ${EndIf}
    !if "${ARCH}" == "arm64"
    ${IfNot} ${IsNativeARM64}
    !else
    ${IfNot} ${IsNativeAMD64}
    !endif
        MessageBox MB_OK "This installer is for ${ARCH} Windows." /SD IDOK
        SetErrorLevel 65
        Quit
    ${EndIf}
FunctionEnd

Section
    SetShellVarContext all
    SetRegView 64

    # Windows 11 and updated Windows 10 already have the web view.
    ReadRegStr $0 HKLM "SOFTWARE\WOW6432Node\${WEBVIEW_KEY}" "pv"
    ${If} $0 == ""
        DetailPrint "Installing the WebView2 runtime"
        InitPluginsDir
        File "/oname=$PLUGINSDIR\webview2.exe" "${BOOTSTRAPPER}"
        ExecWait '"$PLUGINSDIR\webview2.exe" /silent /install'
    ${EndIf}

    SetOutPath $INSTDIR
    File "/oname=Manifold.exe" "${BINARY}"
    CreateShortcut "$SMPROGRAMS\Manifold.lnk" "$INSTDIR\Manifold.exe"
    CreateShortcut "$DESKTOP\Manifold.lnk" "$INSTDIR\Manifold.exe"

    WriteRegStr HKLM "Software\Classes\manifold" "" "Manifold link"
    WriteRegStr HKLM "Software\Classes\manifold" "URL Protocol" ""
    WriteRegStr HKLM "Software\Classes\manifold\DefaultIcon" "" "$INSTDIR\Manifold.exe,0"
    WriteRegStr HKLM "Software\Classes\manifold\shell\open\command" "" '"$INSTDIR\Manifold.exe" "%1"'

    WriteUninstaller "$INSTDIR\uninstall.exe"
    WriteRegStr HKLM "${UNINSTALL_KEY}" "Publisher" "Intelligence"
    WriteRegStr HKLM "${UNINSTALL_KEY}" "DisplayName" "Manifold"
    WriteRegStr HKLM "${UNINSTALL_KEY}" "DisplayVersion" "${VERSION}"
    WriteRegStr HKLM "${UNINSTALL_KEY}" "DisplayIcon" "$INSTDIR\Manifold.exe"
    WriteRegStr HKLM "${UNINSTALL_KEY}" "UninstallString" '"$INSTDIR\uninstall.exe"'
    WriteRegStr HKLM "${UNINSTALL_KEY}" "QuietUninstallString" '"$INSTDIR\uninstall.exe" /S'
    ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
    WriteRegDWORD HKLM "${UNINSTALL_KEY}" "EstimatedSize" $0
SectionEnd

# Profiles and web view data stay: they belong to the people who use the app.
Section "uninstall"
    SetShellVarContext all
    SetRegView 64
    Delete "$INSTDIR\Manifold.exe"
    Delete "$INSTDIR\uninstall.exe"
    RMDir "$INSTDIR"
    Delete "$SMPROGRAMS\Manifold.lnk"
    Delete "$DESKTOP\Manifold.lnk"
    DeleteRegKey HKLM "Software\Classes\manifold"
    DeleteRegKey HKLM "${UNINSTALL_KEY}"
SectionEnd
