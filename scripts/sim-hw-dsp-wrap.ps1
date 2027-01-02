[CmdletBinding()]
param()

# XSim protocol gate for the audio_dsp_top wrapper (HLS IP wrapper).
# Compiles hardware/rtl/hw_dsp/audio_dsp_top.sv + hardware/sim/tb_audio_dsp_wrap.sv
# (the TB carries a behavioural audio_dsp_core protocol model), elaborates
# tb_audio_dsp_wrap, runs it, and requires TEST_PASS with no TEST_FAIL.
# Tools resolve from AUDIO_VIVADO_BIN (executable or bin directory) or PATH.

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$RepoRoot = Split-Path -Parent $PSScriptRoot
$RtlFiles = @(
    (Join-Path $RepoRoot 'hardware/rtl/hw_dsp/audio_dsp_top.sv')
)
$TbFile = Join-Path $RepoRoot 'hardware/sim/tb_audio_dsp_wrap.sv'
$WorkDir = Join-Path $RepoRoot 'build/sim/hw_dsp_wrap'

function Find-VivadoTool {
    param([Parameter(Mandatory = $true)][string]$Name)

    $names = @("$Name.bat", "$Name.exe", "$Name.cmd", $Name)
    $envBin = [Environment]::GetEnvironmentVariable('AUDIO_VIVADO_BIN')
    if (-not [string]::IsNullOrWhiteSpace($envBin)) {
        $candidateDir = $null
        if (Test-Path -LiteralPath $envBin -PathType Container) {
            $candidateDir = $envBin
        } elseif (Test-Path -LiteralPath $envBin -PathType Leaf) {
            $candidateDir = Split-Path -Parent $envBin
        }
        if ($candidateDir) {
            foreach ($n in $names) {
                $p = Join-Path $candidateDir $n
                if (Test-Path -LiteralPath $p -PathType Leaf) {
                    return $p
                }
            }
        }
    }

    foreach ($n in $names) {
        $cmd = Get-Command $n -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
        if ($cmd) { return $cmd.Source }
    }
    return $null
}

$tools = @{}
foreach ($tool in @('xvlog', 'xelab', 'xsim')) {
    $path = Find-VivadoTool -Name $tool
    if (-not $path) {
        Write-Host "ERROR: Vivado tool '$tool' not found. Add Vivado 2026.2 bin to PATH or set AUDIO_VIVADO_BIN." -ForegroundColor Red
        exit 1
    }
    $tools[$tool] = $path
}

foreach ($f in @($RtlFiles) + @($TbFile)) {
    if (-not (Test-Path -LiteralPath $f -PathType Leaf)) {
        Write-Host "ERROR: required source not found: $f" -ForegroundColor Red
        exit 1
    }
}

if (Test-Path -LiteralPath $WorkDir) {
    Remove-Item -LiteralPath $WorkDir -Recurse -Force
}
New-Item -ItemType Directory -Force -Path $WorkDir | Out-Null

Push-Location $WorkDir
try {
    Write-Host "==> xvlog ($($tools.xvlog))"
    & $tools.xvlog -sv --incr -log xvlog.log @RtlFiles $TbFile
    if ($LASTEXITCODE -ne 0) {
        Write-Host "ERROR: xvlog failed (exit $LASTEXITCODE)." -ForegroundColor Red
        exit $LASTEXITCODE
    }

    Write-Host "==> xelab ($($tools.xelab))"
    & $tools.xelab --incr -s tb_audio_dsp_wrap_sim -log xelab.log tb_audio_dsp_wrap
    if ($LASTEXITCODE -ne 0) {
        Write-Host "ERROR: xelab failed (exit $LASTEXITCODE)." -ForegroundColor Red
        exit $LASTEXITCODE
    }

    Write-Host "==> xsim ($($tools.xsim))"
    & $tools.xsim tb_audio_dsp_wrap_sim -runall -log sim.log
    $simExit = $LASTEXITCODE
    if ($simExit -ne 0) {
        Write-Host "ERROR: xsim failed (exit $simExit)." -ForegroundColor Red
        exit $simExit
    }

    $simLogPath = Join-Path $WorkDir 'sim.log'
    if (-not (Test-Path -LiteralPath $simLogPath -PathType Leaf)) {
        Write-Host "ERROR: xsim log not produced: $simLogPath" -ForegroundColor Red
        exit 1
    }
    $simLog = Get-Content -LiteralPath $simLogPath -Raw
    if ($simLog -match '(?m)^TEST_FAIL') {
        Write-Host "ERROR: XSim test reported TEST_FAIL (see $simLogPath)." -ForegroundColor Red
        exit 1
    }
    if ($simLog -notmatch '(?m)^TEST_PASS\s*$') {
        Write-Host "ERROR: TEST_PASS not found in $simLogPath." -ForegroundColor Red
        exit 1
    }

    Write-Host "XSim audio_dsp_top wrapper protocol gate passed (TEST_PASS). Log: $simLogPath" -ForegroundColor Green
    exit 0
} finally {
    Pop-Location
}
