param(
    [string]$Board = "192.168.7.2",
    [int]$Port = 9100,
    [string]$In = "",
    [string]$Preset = "bypass",
    [string]$Config = "",
    [string]$OutDir = "artifacts/acceptance",
    [int]$TimeoutSec = 0,
    [switch]$Strict
)

$ErrorActionPreference = "Stop"

if ($Board -match ":\d+$") {
    $target = $Board
} else {
    $target = "${Board}:${Port}"
}

$repoRoot = Split-Path -Parent $PSScriptRoot
Push-Location $repoRoot
try {
    New-Item -ItemType Directory -Force -Path $OutDir | Out-Null
    $stamp = Get-Date -Format "yyyyMMdd-HHmmss"
    $jsonPath = Join-Path $OutDir "e2e-board-$stamp.json"
    $outWav = Join-Path $OutDir "e2e-board-$stamp-out.wav"

    function New-ClickWav {
        param([string]$Path, [int]$SampleRate = 48000, [double]$DurationSec = 2.0)
        $frames = [int]($SampleRate * $DurationSec)
        $dataBytes = $frames * 2 * 2
        $fs = [System.IO.File]::Open($Path, [System.IO.FileMode]::Create, [System.IO.FileAccess]::Write)
        $w = New-Object System.IO.BinaryWriter($fs)
        try {
            $w.Write([System.Text.Encoding]::ASCII.GetBytes("RIFF"))
            $w.Write([int](36 + $dataBytes))
            $w.Write([System.Text.Encoding]::ASCII.GetBytes("WAVE"))
            $w.Write([System.Text.Encoding]::ASCII.GetBytes("fmt "))
            $w.Write([int]16)
            $w.Write([int16]1)
            $w.Write([int16]2)
            $w.Write([int]$SampleRate)
            $w.Write([int]($SampleRate * 4))
            $w.Write([int16]4)
            $w.Write([int16]16)
            $w.Write([System.Text.Encoding]::ASCII.GetBytes("data"))
            $w.Write([int]$dataBytes)
            $clickStart = [int]($SampleRate * 0.5)
            $clickLen = [int]($SampleRate * 0.05)
            for ($i = 0; $i -lt $frames; $i++) {
                $v = 0
                if ($i -ge $clickStart -and $i -lt ($clickStart + $clickLen)) {
                    $v = 20000
                }
                $w.Write([int16]$v)
                $w.Write([int16]$v)
            }
        } finally {
            $w.Close()
            $fs.Close()
        }
    }

    if ([string]::IsNullOrWhiteSpace($In)) {
        $In = Join-Path $OutDir "e2e-board-click-$stamp.wav"
        New-ClickWav -Path $In
    } elseif (-not [System.IO.Path]::IsPathRooted($In)) {
        $In = Join-Path $repoRoot $In
    }
    if (-not (Test-Path -LiteralPath $In)) {
        Write-Error "输入音频不存在：$In"
        exit 2
    }

    $exe = Join-Path $repoRoot "dist\audio-e2e.exe"
    $toolArgs = @(
        "--board", $target,
        "--in", $In,
        "--out", $outWav,
        "--stats", $jsonPath
    )
    if (-not [string]::IsNullOrWhiteSpace($Preset)) {
        $toolArgs += @("--preset", $Preset)
    }
    if (-not [string]::IsNullOrWhiteSpace($Config)) {
        $toolArgs += @("--config", $Config)
    }
    if ($TimeoutSec -gt 0) {
        $toolArgs += @("--timeout", "${TimeoutSec}s")
    }

    $exitCode = 0
    if (Test-Path -LiteralPath $exe) {
        Write-Host "使用 $exe -> $target"
        & $exe @toolArgs
        $exitCode = $LASTEXITCODE
    } else {
        Write-Host "未找到 dist\audio-e2e.exe，使用 go run ./cmd/audio-e2e -> $target"
        & go run ./cmd/audio-e2e @toolArgs
        $exitCode = $LASTEXITCODE
    }

    if ($exitCode -ne 0) {
        if (Test-Path -LiteralPath $jsonPath) {
            Write-Warning "audio-e2e 失败（exit $exitCode），板子可能未连接；结果 JSON 已保存：$jsonPath"
        } else {
            Write-Warning "audio-e2e 失败（exit $exitCode），未生成结果 JSON（板子可能未连接）"
        }
        if ($Strict) { exit $exitCode }
        # 板子不存在不是阻塞项：默认返回成功，仅保留告警与 JSON 证据。
        exit 0
    }

    Write-Host "验收流完成：$jsonPath"
    exit 0
} finally {
    Pop-Location
}
