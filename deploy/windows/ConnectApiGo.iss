#ifndef PackageDir
  #error PackageDir must reference the validated Windows package
#endif
#ifndef ProductVersion
  #error ProductVersion must match the Go version
#endif

[Setup]
AppId={{FA529150-FF53-46B3-ABA0-29A434FF217E}
AppName=Connect API Go
AppVersion={#ProductVersion}
AppPublisher=WWSoftware's
DefaultDirName={autopf}\Connect API Go
DisableDirPage=yes
UsePreviousAppDir=no
DefaultGroupName=Connect API Go
DisableProgramGroupPage=yes
UninstallDisplayIcon={app}\ConnectApiControl.exe
SetupIconFile={#PackageDir}\manager\favicon.ico
PrivilegesRequired=admin
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0.17763
WizardStyle=modern
Compression=lzma2
SolidCompression=yes
OutputBaseFilename=ConnectApiGo-Setup-Windows-x64
CloseApplications=yes
RestartApplications=no
SetupLogging=yes

[Languages]
Name: "brazilianportuguese"; MessagesFile: "compiler:Languages\BrazilianPortuguese.isl"

[Tasks]
Name: "tray"; Description: "Mostrar controlador na área de notificação ao entrar no Windows"; Flags: unchecked

[Files]
Source: "{#PackageDir}\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs; Excludes: "data\*,CONF\*"

[Icons]
Name: "{group}\Configurador"; Filename: "{app}\ConnectApiControl.exe"; Parameters: "--configure"
Name: "{group}\Assistente da extensão Find Hub"; Filename: "{app}\manager\downloads\Connect-FindHub-Auth-Deploy.exe"
Name: "{group}\Área de notificação"; Filename: "{app}\ConnectApiControl.exe"; Parameters: "--tray"
Name: "{commonstartup}\Connect API Go"; Filename: "{app}\ConnectApiControl.exe"; Parameters: "--tray"; Tasks: tray

[Run]
Filename: "{app}\ConnectApiControl.exe"; Parameters: "--configure"; Description: "Configurar e iniciar o serviço Connect API Go"; Flags: postinstall skipifsilent waituntilterminated
Filename: "{app}\ConnectApiControl.exe"; Parameters: "--tray"; Description: "Abrir controlador da área de notificação"; Flags: postinstall skipifsilent runasoriginaluser nowait unchecked; Tasks: tray

[Code]
var
  RestartOwnedService: Boolean;

function ServiceExists(): Boolean;
begin
  Result := RegKeyExists(HKLM, 'SYSTEM\CurrentControlSet\Services\ConnectApiGo');
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  ExistingExe: String;
  Code: Integer;
begin
  Result := '';
  RestartOwnedService := False;
  { A SYSTEM service must not be installed in a user-writable location.
    Arbitrary installation paths remain available using the portable ZIP. }
  if CompareText(ExpandFileName(WizardDirValue), ExpandFileName(ExpandConstant('{autopf}\Connect API Go'))) <> 0 then begin
    Result := 'O serviço deve ser instalado em Program Files. Use o pacote portátil para outros diretórios.';
    Exit;
  end;
  ExistingExe := AddBackslash(WizardDirValue) + 'ConnectApiGo.exe';
  if ServiceExists() then begin
    if not FileExists(ExistingExe) then begin
      Result := 'Já existe um serviço Connect API Go fora desta instalação. Nenhum serviço foi alterado.';
      Exit;
    end;
    if Exec(ExistingExe, '--service-admin check-running', '', SW_HIDE, ewWaitUntilTerminated, Code) then
      RestartOwnedService := (Code = 0);
    if not Exec(ExistingExe, '--service-admin stop', '', SW_HIDE, ewWaitUntilTerminated, Code) or (Code <> 0) then begin
      Result := 'Não foi possível parar o serviço desta instalação com segurança. Nenhum binário foi substituído.';
      Exit;
    end;
  end;
end;

procedure CurStepChanged(CurStep: TSetupStep);
var
  Code: Integer;
begin
  if (CurStep = ssPostInstall) and RestartOwnedService then begin
    if not Exec(ExpandConstant('{app}\ConnectApiGo.exe'), '--service-admin start', '', SW_HIDE, ewWaitUntilTerminated, Code) or (Code <> 0) then
      RaiseException('Os arquivos foram atualizados, mas o serviço não reiniciou. A configuração e os dados foram preservados; consulte o Configurador.');
  end;
end;

function InitializeUninstall(): Boolean;
var
  AppExe: String;
  Code: Integer;
begin
  Result := True;
  if ServiceExists() then begin
    AppExe := ExpandConstant('{app}\ConnectApiGo.exe');
    Result := FileExists(AppExe) and Exec(AppExe, '--service-admin remove', '', SW_HIDE, ewWaitUntilTerminated, Code) and (Code = 0);
    if not Result then MsgBox('Não foi possível remover o serviço desta instalação com segurança. Nenhum dado será apagado.', mbError, MB_OK);
  end;
  { Não há UninstallDelete de data/CONF, nem exclusão das credenciais. }
end;
