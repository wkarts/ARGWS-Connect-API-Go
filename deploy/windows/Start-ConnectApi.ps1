# Run from any working directory. Never stores or prints the API key.
$ErrorActionPreference = 'Stop'
if ([string]::IsNullOrWhiteSpace($env:AUTHENTICATION_API_KEY)) {
    $secure = Read-Host 'Chave de administracao da API (minimo 16 caracteres)' -AsSecureString
    $bstr = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($secure)
    try { $env:AUTHENTICATION_API_KEY = [Runtime.InteropServices.Marshal]::PtrToStringBSTR($bstr) }
    finally { [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($bstr) }
}
if ($env:AUTHENTICATION_API_KEY.Length -lt 16) { throw 'Chave de API insuficiente.' }
& (Join-Path $PSScriptRoot 'ConnectApiGo.exe')
exit $LASTEXITCODE
