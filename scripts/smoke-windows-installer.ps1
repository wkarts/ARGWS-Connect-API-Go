param([Parameter(Mandatory)][string]$Installer)
$ErrorActionPreference = 'Stop'
$root = Join-Path $env:ProgramFiles 'Connect API Go'
$service = 'ConnectApiGo'
if ((Test-Path $root) -or (Get-Service $service -ErrorAction SilentlyContinue)) { throw 'Existing installation; refusing to replace it.' }
$installer = (Resolve-Path $Installer).Path
$install = { 
    $p = Start-Process $installer -ArgumentList '/VERYSILENT','/SUPPRESSMSGBOXES','/NORESTART','/SP-','/TASKS=""' -PassThru -Wait
    if ($p.ExitCode -ne 0) { throw "Installer failed: $($p.ExitCode)" }
}
$uninstall = {
    $u = Join-Path $root 'unins000.exe'
    $p = Start-Process $u -ArgumentList '/VERYSILENT','/SUPPRESSMSGBOXES','/NORESTART' -PassThru -Wait
    if ($p.ExitCode -ne 0) { throw "Uninstaller failed: $($p.ExitCode)" }
}
try {
    & $install
    $exe = Join-Path $root 'ConnectApiGo.exe'
    $control = Join-Path $root 'ConnectApiControl.exe'
    if (!(Test-Path $exe) -or !(Test-Path $control)) { throw 'Installed binaries missing' }
    $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback,0)
    $listener.Start(); $port = $listener.LocalEndpoint.Port; $listener.Stop()
    $key = 'fixture-install-key-not-production'
    $cfg = @{ AUTHENTICATION_API_KEY=$key; LISTEN_ADDR="127.0.0.1:$port"; DATA_DIR=(Join-Path $root 'data'); AUTO_CONNECT='false'; RABBITMQ_ENABLED='false'; S3_ENABLED='false' } | ConvertTo-Json -Compress
    $cfg | & $exe --test-service-config
    if ($LASTEXITCODE -ne 0) { throw 'Configure probe failed' }
    $cfg | & $exe --update-service-config
    if ($LASTEXITCODE -ne 0) { throw 'First encrypted configuration failed' }
    $info = & $exe --service-config-info
    if ($LASTEXITCODE -ne 0 -or "$info".Contains($key)) { throw 'Config info leaked a credential or failed' }
    $decoded = $info | ConvertFrom-Json
    if (!$decoded.configured -or !$decoded.api_key_configured) { throw 'Config info invalid' }
    $ui=Start-Process $control -ArgumentList '--self-test' -PassThru -Wait
    if ($ui.ExitCode -ne 0) { throw 'Graphical configurator self-test failed' }
    & $exe --service-admin install
    if ($LASTEXITCODE -ne 0) { throw 'Automatic installation of service failed' }
    $s = Get-CimInstance Win32_Service -Filter "Name='ConnectApiGo'"
    if ($s.StartMode -ne 'Auto') { throw 'Service not automatic' }
    & $exe --service-admin start
    if ($LASTEXITCODE -ne 0) { throw 'Service start failed' }
    $url="http://127.0.0.1:$port"
    if ((Invoke-RestMethod "$url/health" -TimeoutSec 10).status -ne 'ok') { throw 'Health failed' }
    $marker=Join-Path $root 'data\fixture-preserve.txt'
    Set-Content -LiteralPath $marker -Value 'fixture'
    $cipher=Join-Path $root 'CONF\service\config.dpapi'
    $hash=(Get-FileHash $cipher -Algorithm SHA256).Hash
    & $install
    if ((Get-Service $service).Status -ne 'Running') { throw 'Upgrade did not restore running service' }
    if (!(Test-Path $marker) -or (Get-FileHash $cipher -Algorithm SHA256).Hash -ne $hash) { throw 'Upgrade changed persisted data or config' }
    '{"AUTO_CONNECT":"false"}' | & $exe --update-service-config
    if ($LASTEXITCODE -ne 0) {throw 'Settings patch failed'}
    # Verify original API key still authorizes the local instance listing.
    Invoke-RestMethod "$url/instance/fetchInstances" -Headers @{apikey=$key} -TimeoutSec 10 | Out-Null
    $hash=(Get-FileHash $cipher -Algorithm SHA256).Hash
    & $uninstall
    if ((Get-Service $service -ErrorAction SilentlyContinue) -or !(Test-Path $marker) -or (Get-FileHash $cipher -Algorithm SHA256).Hash -ne $hash) { throw 'Uninstall damaged configuration/data or left service' }
    & $install
    & $exe --service-admin install
    if ($LASTEXITCODE -ne 0) { throw 'Reinstall cannot restore existing configured data' }
    & $exe --service-admin start
    if ($LASTEXITCODE -ne 0 -or (Invoke-RestMethod "$url/health" -TimeoutSec 10).status -ne 'ok') { throw 'Reinstalled service failed' }
    & $uninstall
    if (!(Test-Path $marker)) {throw 'Reinstall/uninstall removed data'}
    Write-Host 'PASS installer fresh, automatic service, safe patch, upgrade restart, uninstall preserves data, reinstall'
} finally {
    if (Test-Path (Join-Path $root 'unins000.exe')) {try { & $uninstall } catch {}}
    if (Get-Service $service -ErrorAction SilentlyContinue) {
      Stop-Service $service -ErrorAction SilentlyContinue
      & sc.exe delete $service | Out-Null
    }
    if (Test-Path $root) {Remove-Item -LiteralPath $root -Recurse -Force -ErrorAction SilentlyContinue}
}
