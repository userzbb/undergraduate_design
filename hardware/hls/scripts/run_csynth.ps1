# Run Vitis HLS C synthesis (csynth) for audio_dsp_core (xc7z020clg400-2,
# 100 MHz / 10 ns) and emit reports + packaged IP archive under
# build/hls/core_syn (gitignored).
#
# Usage (from anywhere):
#   pwsh -NoProfile -File hardware/hls/scripts/run_csynth.ps1
#
# Requires Vitis 2026.2. Override the install root with AUDIO_VITIS_ROOT.

$ErrorActionPreference = "Stop"

$repo = (Resolve-Path (Join-Path $PSScriptRoot "../../..")).Path
$vitis = if ($env:AUDIO_VITIS_ROOT) { $env:AUDIO_VITIS_ROOT } else { "F:\AMDDesignTools\2026.2\Vitis" }

if (-not (Test-Path (Join-Path $vitis "bin\v++.bat"))) {
    throw "v++ not found under $vitis (set AUDIO_VITIS_ROOT)"
}

$env:XILINX_VITIS = $vitis
$env:XILINX_HLS = $vitis
$env:RDI_PLATFORM = "win64"
$env:Path = (Join-Path $vitis "bin") + ";" +
            (Join-Path $vitis "gnuwin\bin") + ";" +
            (Join-Path $vitis "tps\mingw\10.0.0\win64.o\nt\bin") + ";" + $env:Path

$qualifier = (Split-Path -Qualifier $repo)
$devNull = Join-Path ($qualifier + "\") "dev\null"
$runRoot = $repo
$mapped = $null
if ((Test-Path $devNull -PathType Leaf) -and ((Get-Item $devNull).Length -gt 0)) {
    $used = @(Get-PSDrive -PSProvider FileSystem | ForEach-Object { $_.Name.ToUpper() })
    $letter = @("Z","Y","W","V","U","T","S","R","Q","P","N","M") | Where-Object { $used -notcontains $_ } | Select-Object -First 1
    if (-not $letter) { throw "no free drive letter for subst workaround" }
    $mapped = $letter + ":"
    & subst $mapped $repo | Out-Null
    $runRoot = $mapped + "\"
}
$workRoot = Join-Path $runRoot "build\hls"
if (-not (Test-Path $workRoot)) { New-Item -ItemType Directory -Path $workRoot -Force | Out-Null }
$workDir = Join-Path $workRoot "core_syn"
# Idempotent: drop the previous synthesis directory so stale generated files
# (including paths from a different subst drive) never leak into a new run.
if (Test-Path $workDir) { Remove-Item -Recurse -Force $workDir }

$rc = 1
try {
    Set-Location (Join-Path $runRoot "hardware\hls")
    & v++ --compile --mode hls --config hls_config.cfg --work_dir $workDir
    $rc = $LASTEXITCODE
} finally {
    Set-Location $repo
    if ($mapped) { & subst $mapped /d | Out-Null }
}
exit $rc
