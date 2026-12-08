; Inno Setup script for the Windows installer. The packaging workflow runs
; ISCC with the binary from the build step.
;
; The agent has no window. It starts at login for every user, machine-wide
; under HKLM on purpose: the installer usually runs elevated as an
; administrator who is not the user of the machine. Each user can still turn
; the entry off in Settings > Apps > Startup. The settings are one file that
; is kept on an upgrade; the log is in the profile of each user.

#define AppName "NHSO SRM Login Agent"
#define AppExeName "nhso-srm-login-agent.exe"
; the double brace is how Inno Setup writes a literal brace, see AppId below
#define AppId "{{0B5ECE51-3C56-47A5-A137-F3252D9EF70F}"
#define AppConfigDir "{commonappdata}\nhso-srm-login"
#define AppConfigFile "{commonappdata}\nhso-srm-login\agent.env"
#define AppLogFile "%LOCALAPPDATA%\nhso-srm-login\agent.log"

[Setup]
AppId={#AppId}
AppName={#AppName}
AppVersion={#AppVersion}
AppPublisher=somprasongd
DefaultDirName={autopf}\nhso-srm-login
DefaultGroupName={#AppName}
UninstallDisplayIcon={app}\{#AppExeName}
OutputDir=..\..
OutputBaseFilename=nhso-srm-login-setup-{#AppVersion}
Compression=lzma
SolidCompression=yes
ArchitecturesInstallIn64BitMode=x64compatible
; the agent is a 64-bit program, so the installer stops on a 32-bit Windows
ArchitecturesAllowed=x64compatible
PrivilegesRequired=admin
WizardStyle=modern

[Tasks]
Name: "startlogin"; Description: "เริ่ม agent ตอนล็อกอิน (ทุกผู้ใช้) / Start the agent at login (all users)"; GroupDescription: "Agent:"; Flags: checkedonce

[Files]
Source: "..\..\LICENSE"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\NOTICE"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\THIRD_PARTY_LICENSES.txt"; DestDir: "{app}"; Flags: ignoreversion
; The settings are not a secret and the users edit them, so they can write the file
Source: "..\..\packaging\agent.env"; DestDir: "{#AppConfigDir}"; DestName: "agent.env"; Flags: onlyifdoesntexist uninsneveruninstall; Permissions: users-modify
Source: "..\..\bin\nhso-srm-login-agent.windows-amd64.exe"; DestDir: "{app}"; DestName: "{#AppExeName}"; Flags: ignoreversion

[Icons]
Name: "{group}\Start agent"; Filename: "{app}\{#AppExeName}"; Parameters: "--config ""{#AppConfigFile}"" --log ""{#AppLogFile}"""
Name: "{group}\Stop agent"; Filename: "{sys}\taskkill.exe"; Parameters: "/F /IM {#AppExeName}"
Name: "{group}\Log"; Filename: "notepad.exe"; Parameters: """{#AppLogFile}"""
Name: "{group}\Settings (agent.env)"; Filename: "notepad.exe"; Parameters: """{#AppConfigFile}"""

[Registry]
Root: HKLM; Subkey: "SOFTWARE\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "NhsoSrmLoginAgent"; ValueData: """{app}\{#AppExeName}"" --config ""{#AppConfigFile}"" --log ""{#AppLogFile}"""; Tasks: startlogin; Flags: uninsdeletevalue

[Run]
; The agent is started as the user who is logged in, not with the rights of the installer
Filename: "{app}\{#AppExeName}"; Parameters: "--config ""{#AppConfigFile}"" --log ""{#AppLogFile}"""; Description: "เริ่ม agent ตอนนี้ / Start the agent now"; Flags: runhidden nowait postinstall skipifsilent runasoriginaluser
Filename: "notepad.exe"; Parameters: """{#AppConfigFile}"""; Description: "เปิดไฟล์ตั้งค่า / Open the settings"; Flags: nowait postinstall skipifsilent

[UninstallRun]
Filename: "{sys}\taskkill.exe"; Parameters: "/F /IM {#AppExeName}"; Flags: runhidden; RunOnceId: "AgentStop"
