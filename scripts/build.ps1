[CmdletBinding()]
param()

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$RepoRoot = Split-Path -Parent $PSScriptRoot
Set-Location $RepoRoot

function Fail([string]$Message) {
    Write-Host "error: $Message" -ForegroundColor Red
    exit 1
}

if (-not (Test-Path (Join-Path $RepoRoot 'go.mod'))) {
    Fail "go.mod not found in repository root: $RepoRoot"
}

$go = Get-Command go -ErrorAction SilentlyContinue
if (-not $go) {
    Fail 'go toolchain not found in PATH'
}

$wails = Get-Command wails -ErrorAction SilentlyContinue
if (-not $wails) {
    $gopath = (& go env GOPATH 2>$null)
    $hint = 'go install github.com/wailsapp/wails/v2/cmd/wails@latest'
    Fail "wails CLI not found in PATH. Install it with: $hint (then add $(Join-Path $gopath 'bin') to PATH)."
}

if (-not (Test-Path (Join-Path $RepoRoot 'frontend/package.json'))) {
    Fail 'frontend/package.json not found; the Wails frontend must exist before building audio-link.exe'
}

$appDir = Join-Path $RepoRoot 'cmd/audio-link'

Write-Host '==> wails build -platform windows/amd64 (cmd/audio-link)'
Push-Location $appDir
try {
    & $wails.Source build -platform windows/amd64
    if ($LASTEXITCODE -ne 0) {
        Fail "wails build failed with exit code $LASTEXITCODE"
    }
} finally {
    Pop-Location
}

$linkExe = Join-Path $appDir 'build/bin/audio-link.exe'
if (-not (Test-Path $linkExe)) {
    Fail "expected Wails output not found: $linkExe"
}

$distDir = Join-Path $RepoRoot 'dist'
New-Item -ItemType Directory -Force -Path $distDir | Out-Null
$e2eExe = Join-Path $distDir 'audio-e2e.exe'

Write-Host '==> go build -o dist/audio-e2e.exe ./cmd/audio-e2e'
& go build -o $e2eExe ./cmd/audio-e2e
if ($LASTEXITCODE -ne 0) {
    Fail "audio-e2e build failed with exit code $LASTEXITCODE"
}
if (-not (Test-Path $e2eExe)) {
    Fail "expected audio-e2e output not found: $e2eExe"
}

Write-Host ''
Write-Host 'Artifacts:'
Write-Host "  audio-link.exe : $linkExe"
Write-Host "  audio-e2e.exe  : $e2eExe"
