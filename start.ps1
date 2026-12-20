param(
  [string]$DataDir = (Join-Path $PSScriptRoot "data"),
  [string]$Listen = "127.0.0.1:18080",
  [string]$AdminUser = "admin",
  [switch]$Rebuild,
  [switch]$NoBrowser
)

$ErrorActionPreference = "Stop"
$binDir = Join-Path $PSScriptRoot "bin"
$exe = Join-Path $binDir "realmdeck-windows-amd64.exe"

if ($Rebuild -or -not (Test-Path $exe)) {
  Write-Host "Building RealmDeck frontend and Windows binary..."
  $webDir = Join-Path $PSScriptRoot "web"
  Push-Location $webDir
  try {
    if (-not (Test-Path (Join-Path $webDir "node_modules"))) {
      pnpm install --frozen-lockfile
      if ($LASTEXITCODE -ne 0) { throw "pnpm install failed" }
    }
    pnpm build
    if ($LASTEXITCODE -ne 0) { throw "pnpm build failed" }
  } finally {
    Pop-Location
  }

  $goCmd = Get-Command go -ErrorAction SilentlyContinue | Select-Object -ExpandProperty Source
  if (-not $goCmd -and (Test-Path "C:\Program Files\Go\bin\go.exe")) {
    $goCmd = "C:\Program Files\Go\bin\go.exe"
  }
  if (-not $goCmd) { throw "Go compiler not found; install Go 1.26+ or place realmdeck-windows-amd64.exe in bin\" }

  New-Item -ItemType Directory -Force -Path $binDir | Out-Null
  $env:CGO_ENABLED = "0"
  & $goCmd build -tags embed_ui -o $exe ./cmd/realmdeck
  if ($LASTEXITCODE -ne 0) { throw "go build failed" }
}

$statusLine = & $exe --data-dir $DataDir status 2>&1
if ($LASTEXITCODE -ne 0) {
  throw "Failed to check RealmDeck status: $statusLine"
}

if ($statusLine -match "users=0\b") {
  Write-Host "First launch detected: initialize admin user '$AdminUser' (password >= 8 chars)."
  while ($true) {
    $sec = Read-Host -Prompt "Enter admin password" -AsSecureString
    $ptr = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($sec)
    try {
      $plain = [Runtime.InteropServices.Marshal]::PtrToStringBSTR($ptr)
    } finally {
      [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($ptr)
    }
    if ($plain.Length -ge 8) {
      $plain | & $exe --data-dir $DataDir init-admin --username $AdminUser
      if ($LASTEXITCODE -ne 0) { throw "init-admin failed" }
      break
    }
    Write-Warning "Password must be at least 8 characters."
  }
}

$urlHost = $Listen
if ($urlHost -match "^0\.0\.0\.0:(\d+)$") {
  $urlHost = "127.0.0.1:" + $Matches[1]
}
$url = "http://$urlHost"
Write-Host "RealmDeck starting at $url (data dir: $DataDir)"

if (-not $NoBrowser) {
  Start-Process $url | Out-Null
}
& $exe --data-dir $DataDir serve --listen $Listen
