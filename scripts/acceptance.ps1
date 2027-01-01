[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [ValidateSet('offline', 'continuous', 'trigger', 'performance', 'recovery')]
    [string]$Mode,
    [string]$Evidence,
    [string]$Python = 'python'
)

$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent

function Test-TriggerEvidence([string]$Directory) {
    foreach ($index in 2047, 2048) {
        & $Python -m host.zcap_host event --dir (Join-Path $Directory "event-$index") --expect-pulse-index $index
        if ($LASTEXITCODE) { exit $LASTEXITCODE }
    }
}

function Test-RecoveryEvidence([string]$Directory) {
    $overrun = Get-Content -LiteralPath (Join-Path $Directory 'overrun/status.json') -Raw | ConvertFrom-Json
    $drop = Get-Content -LiteralPath (Join-Path $Directory 'network/compare.json') -Raw | ConvertFrom-Json
    $recovery = Get-Content -LiteralPath (Join-Path $Directory 'recovery.json') -Raw | ConvertFrom-Json
    if ($overrun.reason -ne 'capture_error' -or [long]$overrun.capture_errors -lt 1 -or
        $drop.missing_frames -lt 1 -or $drop.capture_errors -ne 0 -or $drop.tx_errors -ne 0 -or
        $null -eq $recovery.elapsed_seconds -or $recovery.elapsed_seconds -lt 0 -or $recovery.elapsed_seconds -gt 5) {
        throw 'Fault classification or recovery time failed SC-003.'
    }
    Write-Output 'PASS SC-003: overrun, transport loss, and measured restart.'
}

function Test-OfflineScriptBranches {
    $directory = Join-Path ([System.IO.Path]::GetTempPath()) ('zcap-accept-' + [guid]::NewGuid())
    New-Item -ItemType Directory -Path (Join-Path $directory 'overrun'), (Join-Path $directory 'network') | Out-Null
    try {
        foreach ($index in 2047, 2048) {
            $eventDir = Join-Path $directory "event-$index"
            New-Item -ItemType Directory -Path $eventDir | Out-Null
            [ordered]@{
                schema = 'zcap-status-v1'; state = 'terminal'; reason = 'complete'; mode = 'pulse';
                session_id = '1';
                event = [ordered]@{
                    first_sample = [string]($index - 1); trigger_index = [string]$index; pre = 1; post = 1
                }
            } | ConvertTo-Json -Depth 5 | Set-Content -LiteralPath (Join-Path $eventDir 'status.json') -Encoding ascii
            [System.IO.File]::WriteAllBytes(
                (Join-Path $eventDir 'capture.bin'),
                [byte[]](0x00, 0xFC, 0x00, 0x00, 0x00, 0x04, 0x01, 0x00, 0x00, 0xFC, 0x00, 0x00)
            )
        }
        [ordered]@{ reason = 'capture_error'; capture_errors = '1' } |
            ConvertTo-Json | Set-Content -LiteralPath (Join-Path $directory 'overrun/status.json') -Encoding ascii
        [ordered]@{ missing_frames = 2; capture_errors = 0; tx_errors = 0 } |
            ConvertTo-Json | Set-Content -LiteralPath (Join-Path $directory 'network/compare.json') -Encoding ascii
        [ordered]@{ elapsed_seconds = 1.2 } |
            ConvertTo-Json | Set-Content -LiteralPath (Join-Path $directory 'recovery.json') -Encoding ascii
        Test-TriggerEvidence $directory
        Test-RecoveryEvidence $directory
    } finally {
        if (Test-Path -LiteralPath $directory) { Remove-Item -Recurse -Force -LiteralPath $directory }
    }
}

Push-Location $root
try {
    if ($Mode -eq 'offline') {
        & $Python -m unittest discover -s tests -v
        if ($LASTEXITCODE) { exit $LASTEXITCODE }
        $target = Join-Path ([System.IO.Path]::GetTempPath()) ('zcap-window-' + [guid]::NewGuid() + '.exe')
        try {
            & gcc -std=c11 -Wall -Wextra -Werror -Ilinux/app tests/test_window.c linux/app/zcap_window.c -o $target
            if ($LASTEXITCODE) { exit $LASTEXITCODE }
            & $target
            if ($LASTEXITCODE) { exit $LASTEXITCODE }
        } finally {
            if (Test-Path -LiteralPath $target) { Remove-Item -LiteralPath $target }
        }
        Test-OfflineScriptBranches
        exit 0
    }
    if (-not $Evidence) { throw 'Pass -Evidence with the local directory containing the collected board and receiver reports.' }
    if ($Mode -eq 'trigger') {
        Test-TriggerEvidence $Evidence
        exit 0
    }
    if ($Mode -eq 'recovery') {
        Test-RecoveryEvidence $Evidence
        exit 0
    }
    $comparison = Join-Path $Evidence 'compare.json'
    & $Python -m host.zcap_host compare --receiver (Join-Path $Evidence 'receiver.json') --board-status (Join-Path $Evidence 'status.json') --out $comparison
    if ($LASTEXITCODE) { exit $LASTEXITCODE }
    $result = Get-Content -LiteralPath $comparison -Raw | ConvertFrom-Json
    if ($Mode -eq 'continuous' -and $result.received_frames -ne 4096) { throw 'SC-001 requires exactly 4096 frames.' }
    if ($Mode -eq 'performance' -and ($result.duration_seconds -lt 60 -or $result.samples_per_second -lt 990000 -or
        $result.source_frames -ne $result.received_frames -or $null -eq $result.board_cpu_busy_pct)) {
        throw 'Duration, throughput, capture completeness or CPU evidence failed SC-004.'
    }
    Write-Output "PASS $Mode"
} finally {
    Pop-Location
}
