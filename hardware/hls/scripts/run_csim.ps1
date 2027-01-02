# Run Vitis HLS C simulation for the audio_dsp_core HLS C++ core against the
# golden vectors in hardware/sim/hwdsp/vectors.
#
# Usage (from anywhere):
#   pwsh -NoProfile -File hardware/hls/scripts/run_csim.ps1
#
# Requires Vitis 2026.2. Override the install root with AUDIO_VITIS_ROOT.
# Work directory: build/hls/core_work (gitignored).

$ErrorActionPreference = "Stop"

$repo = (Resolve-Path (Join-Path $PSScriptRoot "../../..")).Path
$vitis = if ($env:AUDIO_VITIS_ROOT) { $env:AUDIO_VITIS_ROOT } else { "F:\AMDDesignTools\2026.2\Vitis" }

if (-not (Test-Path (Join-Path $vitis "bin\vitis-run.bat"))) {
    throw "vitis-run not found under $vitis (set AUDIO_VITIS_ROOT)"
}

$env:XILINX_VITIS = $vitis
$env:XILINX_HLS = $vitis
$env:RDI_PLATFORM = "win64"
$env:Path = (Join-Path $vitis "bin") + ";" +
            (Join-Path $vitis "gnuwin\bin") + ";" +
            (Join-Path $vitis "tps\mingw\10.0.0\win64.o\nt\bin") + ";" +
            (Join-Path $vitis "win64\csim") + ";" + $env:Path

# Native GNU make shipped with Vitis does not special-case /dev/null; if the
# current drive has a stray non-empty <drive>:\dev\null file (seen on some
# Windows hosts), make tries to parse it as a makefile. Map the repo root to
# a spare drive letter so /dev/null resolves to a missing path instead.
$qualifier = (Split-Path -Qualifier $repo)
$devNull = Join-Path ($qualifier + "\") "dev\null"
$workRoot = Join-Path $repo "build\hls"
$runRoot = $repo
$mapped = $null
if ((Test-Path $devNull -PathType Leaf) -and ((Get-Item $devNull).Length -gt 0)) {
    $used = @(Get-PSDrive -PSProvider FileSystem | ForEach-Object { $_.Name.ToUpper() })
    $letter = @("Z","Y","W","V","U","T","S","R","Q","P","N","M") | Where-Object { $used -notcontains $_ } | Select-Object -First 1
    if (-not $letter) { throw "no free drive letter for subst workaround" }
    $mapped = $letter + ":"
    & subst $mapped $repo | Out-Null
    $runRoot = $mapped + "\"
    $workRoot = $mapped + "\build\hls"
}
if ($mapped -and -not (Test-Path $workRoot)) { New-Item -ItemType Directory -Path $workRoot -Force | Out-Null }

$rc = 1
try {
    Set-Location (Join-Path $runRoot "hardware\hls")
    & vitis-run --mode hls --config hls_config.cfg --work_dir (Join-Path $workRoot "core_work") --csim
    $rc = $LASTEXITCODE
} finally {
    Set-Location $repo
    if ($mapped) { & subst $mapped /d | Out-Null }
}
exit $rc
