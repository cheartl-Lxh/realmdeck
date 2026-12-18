param(
  [string]$DataDir = "D:\RealmDeckData",
  [string]$Listen = "127.0.0.1:18080"
)

$ErrorActionPreference = "Stop"
$exe = Join-Path $PSScriptRoot "..\..\bin\realmdeck-windows-amd64.exe"
if (-not (Test-Path $exe)) {
  $exe = Join-Path $PSScriptRoot "realmdeck-windows-amd64.exe"
}
if (-not (Test-Path $exe)) {
  throw "realmdeck-windows-amd64.exe not found"
}

Write-Host "Starting RealmDeck on http://$Listen (data: $DataDir)"
& $exe --data-dir $DataDir serve --listen $Listen
