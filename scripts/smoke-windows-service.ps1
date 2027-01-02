param([Parameter(Mandatory)][string]$Package)
$ErrorActionPreference = 'Stop'
$service = 'ConnectApiGo'
if (Get-Service -Name $service -ErrorAction SilentlyContinue) { throw 'Existing service; refusing to overwrite it.' }
$root = Join-Path ([IO.Path]::GetTempPath()) ("connect-go-svc-" + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $root | Out-Null
$installed = $false
try {
    # Entire fixture lives in a private temporary install, never in the ZIP.
    $pkg = (Resolve-Path $Package).Path
    Copy-Item -Path "$pkg\*" -Destination $root -Recurse
    $exe = Join-Path $root 'ConnectApiGo.exe'
    $data = Join-Path $root 'data'
    $key = 'synthetic-service-smoke-key-not-production'
    $portListener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0)
    $portListener.Start()
    $port = $portListener.LocalEndpoint.Port
    $portListener.Stop()
    $url = "http://127.0.0.1:$port"
    $config = @{ AUTHENTICATION_API_KEY = $key; LISTEN_ADDR = "127.0.0.1:$port"; DATA_DIR = $data; AUTO_CONNECT = 'false' } | ConvertTo-Json -Compress
    $config | & $exe --configure-service
    if ($LASTEXITCODE -ne 0) { throw 'Native encrypted configuration failed' }
    $cipher = Join-Path $root 'CONF\service\config.dpapi'
    if (!(Test-Path $cipher) -or [Text.Encoding]::UTF8.GetString([IO.File]::ReadAllBytes($cipher)).Contains($key)) { throw 'Protected config missing or plaintext' }
    New-Service -Name $service -BinaryPathName ('"{0}" --service' -f $exe) -DisplayName 'Connect API Go (test fixture)' -StartupType Manual | Out-Null
    $installed = $true
    Start-Service $service
    (Get-Service $service).WaitForStatus('Running', [TimeSpan]::FromSeconds(60))
    $headers = @{apikey=$key}
    $health = Invoke-RestMethod -Uri "$url/health" -TimeoutSec 10
    if ($health.status -ne 'ok') { throw 'Service health failed' }
    $manager = Invoke-WebRequest -Uri "$url/manager/" -UseBasicParsing -TimeoutSec 10
    if ($manager.StatusCode -ne 200) { throw 'Manager not served by same port' }
    # Start manual server against same data directory and alternate port; it
    # must not be able to create a second engine owner.
    $env:DATA_DIR = $data
    $env:AUTHENTICATION_API_KEY = $key
    $env:LISTEN_ADDR = '127.0.0.1:0'
    $env:AUTO_CONNECT = 'false'
    $duplicate = Start-Process -FilePath $exe -PassThru -NoNewWindow
    if (!$duplicate.WaitForExit(10000)) { Stop-Process -Id $duplicate.Id -Force; throw 'Duplicate owner was not rejected' }
    if ($duplicate.ExitCode -eq 0) { throw 'Duplicate owner returned success' }
    Stop-Service $service
    (Get-Service $service).WaitForStatus('Stopped', [TimeSpan]::FromSeconds(45))
    if (!(Test-Path $cipher)) { throw 'Stop removed persistent configuration' }
    Start-Service $service
    (Get-Service $service).WaitForStatus('Running', [TimeSpan]::FromSeconds(60))
    if ((Invoke-RestMethod -Uri "$url/health" -TimeoutSec 10).status -ne 'ok') { throw 'Restart failed' }
    if (!(Test-Path $data)) { throw 'Data directory was not preserved' }
    Write-Host 'PASS SCM service, encrypted config, one owner, Manager same port, stop and restart'
}
finally {
    if ($installed) {
        Stop-Service $service -ErrorAction SilentlyContinue
        & sc.exe delete $service | Out-Null
    }
    Remove-Item Env:AUTHENTICATION_API_KEY,Env:DATA_DIR,Env:LISTEN_ADDR,Env:AUTO_CONNECT -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath $root -Recurse -Force -ErrorAction SilentlyContinue
}
