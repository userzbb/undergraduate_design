[CmdletBinding()]
param(
    [switch]$RunSim,
    [switch]$RunBoard
)

# Offline/entry verification:
#   - go test ./...                 (when go.mod exists)
#   - frontend npm ci + npm run build (when frontend/package.json exists)
#   - -RunSim   invokes scripts/sim-pl.ps1     (RTL worker; XSim audio_ctrl LED/register gate)
#   - -RunBoard invokes scripts/e2e-board.ps1  (PC worker; board acceptance)
# -RunSim and -RunBoard require the corresponding scripts to exist; a missing
# script is reported as FAIL, never silently skipped.

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Continue'

$RepoRoot = Split-Path -Parent $PSScriptRoot
Set-Location $RepoRoot

$script:results = [System.Collections.Generic.List[object]]::new()
$script:failures = 0

function Record([string]$Name, [string]$Status, [string]$Detail) {
    $script:results.Add([pscustomobject]@{ Name = $Name; Status = $Status; Detail = $Detail }) | Out-Null
    $color = switch ($Status) {
        'PASS' { 'Green' }
        'FAIL' { 'Red' }
        default { 'Yellow' }
    }
    $suffix = if ($Detail) { " - $Detail" } else { '' }
    Write-Host ("[{0}] {1}{2}" -f $Status, $Name, $suffix) -ForegroundColor $color
    if ($Status -eq 'FAIL') {
        $script:failures++
    }
}

function Invoke-Step([string]$Name, [scriptblock]$Body) {
    Write-Host "==> $Name"
    $global:LASTEXITCODE = 0
    $code = 0
    try {
        & $Body
        $code = $LASTEXITCODE
    } catch {
        Write-Host $_.Exception.Message -ForegroundColor Red
        $code = 1
    }
    if ($null -eq $code) { $code = 0 }
    if ($code -eq 0) {
        Record $Name 'PASS' ''
        return $true
    }
    Record $Name 'FAIL' "exit $code"
    return $false
}

# 1. Go tests
if (Test-Path (Join-Path $RepoRoot 'go.mod')) {
    if (Get-Command go -ErrorAction SilentlyContinue) {
        [void](Invoke-Step 'go test ./...' { & go test ./... })
    } else {
        Record 'go test ./...' 'FAIL' 'go not found in PATH'
    }
} else {
    Record 'go test ./...' 'SKIP' 'go.mod not found'
}

# 2. Frontend build
$frontendDir = Join-Path $RepoRoot 'frontend'
if (Test-Path (Join-Path $frontendDir 'package.json')) {
    if (Get-Command npm -ErrorAction SilentlyContinue) {
        [void](Invoke-Step 'frontend npm run build' {
            Push-Location $frontendDir
            try {
                if (-not (Test-Path (Join-Path $frontendDir 'node_modules'))) {
                    & npm ci
                    if ($LASTEXITCODE -ne 0) { return }
                }
                & npm run build
            } finally {
                Pop-Location
            }
        })
    } else {
        Record 'frontend npm run build' 'FAIL' 'npm not found in PATH'
    }
} else {
    Record 'frontend npm run build' 'SKIP' 'frontend/package.json not found'
}

$pwshPath = (Get-Process -Id $PID).Path

# 3. Optional XSim gates (scripts/sim-pl.ps1, scripts/sim-hw-dsp-wrap.ps1)
if ($RunSim) {
    $simGates = @(
        @{ Name = 'sim-pl'; Script = 'sim-pl.ps1' },
        @{ Name = 'sim-hw-dsp'; Script = 'sim-hw-dsp-wrap.ps1' }
    )
    foreach ($gate in $simGates) {
        $simScript = Join-Path $PSScriptRoot $gate.Script
        if (-not (Test-Path $simScript)) {
            Record $gate.Name 'FAIL' "scripts/$($gate.Script) not found at $simScript"
        } else {
            [void](Invoke-Step $gate.Name { & $pwshPath -NoProfile -File $simScript })
        }
    }
}

# 4. Optional board acceptance (scripts/e2e-board.ps1)
if ($RunBoard) {
    $e2eScript = Join-Path $PSScriptRoot 'e2e-board.ps1'
    if (-not (Test-Path $e2eScript)) {
        Record 'e2e-board' 'FAIL' "scripts/e2e-board.ps1 not found at $e2eScript"
    } else {
        [void](Invoke-Step 'e2e-board' { & $pwshPath -NoProfile -File $e2eScript })
    }
}

Write-Host ''
Write-Host 'Summary:'
foreach ($r in $script:results) {
    $detail = if ($r.Detail) { " ($($r.Detail))" } else { '' }
    Write-Host ("  {0,-4} {1}{2}" -f $r.Status, $r.Name, $detail)
}
if ($script:failures -gt 0) {
    Write-Host "FAILED: $($script:failures) check(s) failed" -ForegroundColor Red
    exit 1
}
Write-Host 'ALL CHECKS PASSED (or skipped where inputs were absent)' -ForegroundColor Green
exit 0
