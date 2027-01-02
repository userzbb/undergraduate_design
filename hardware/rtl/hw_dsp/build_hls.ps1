# Build the HLS DSP core and export the Vivado IP.
#
# Usage (from anywhere; paths are resolved relative to this script):
#   pwsh -NoProfile -File hardware/rtl/hw_dsp/build_hls.ps1 -Flow all
#   pwsh -NoProfile -File hardware/rtl/hw_dsp/build_hls.ps1 -Flow csim
#   pwsh -NoProfile -File hardware/rtl/hw_dsp/build_hls.ps1 -Flow csynth
#
# Flows:
#   csim   C simulation (test bench) via `vitis-run --mode hls --csim`
#   csynth C synthesis + IP export via `v++ --compile --mode hls`
#          (hls_config.cfg sets package.output.format=ip, so csynth also
#           writes <work_dir>/audio_dsp_core.zip and <work_dir>/hls/impl/ip)
#   all    csynth, then csim
#
# Outputs under build/hls/audio_dsp_core/ (gitignored):
#   hls/syn/report/csynth.rpt, csynth.xml     resource/timing/II report
#   hls/impl/ip/component.xml, hdl/verilog/   exported HLS IP (IP-XACT + RTL)
#   audio_dsp_core.zip                        IP archive (same directory tree)
#   logs/                                     synthesis/csim logs
#
# The Vitis tools are located from $env:AUDIO_VITIS or the default install
# path F:\AMDDesignTools\2026.2\Vitis (override with -VitisDir).

param(
    [ValidateSet("all", "csim", "csynth")]
    [string]$Flow = "all",
    [string]$VitisDir = $(if ($env:AUDIO_VITIS) { $env:AUDIO_VITIS } else { "F:\AMDDesignTools\2026.2\Vitis" }),
    [string]$WorkDir = ""
)

$ErrorActionPreference = "Stop"

$scriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$repoRoot = (Resolve-Path (Join-Path $scriptDir "..\..\..")).Path
$cfg = Join-Path $scriptDir "hls_config.cfg"
if (-not (Test-Path $cfg)) { throw "Missing HLS config: $cfg" }
if (-not (Test-Path (Join-Path $VitisDir "bin\v++.bat"))) { throw "Vitis not found under $VitisDir" }
if (-not $WorkDir) { $WorkDir = Join-Path $repoRoot "build\hls\audio_dsp_core" }

New-Item -ItemType Directory -Force -Path $WorkDir | Out-Null
New-Item -ItemType Directory -Force -Path (Join-Path $WorkDir "logs") | Out-Null

# Vitis HLS environment (same variables the tool's settings script sets).
$env:XILINX_VITIS = $VitisDir
$env:XILINX_HLS = $VitisDir
$env:RDI_PLATFORM = "win64"
$env:Path = (Join-Path $VitisDir "bin") + ";" +
            (Join-Path $VitisDir "gnuwin\bin") + ";" +
            (Join-Path $VitisDir "gnu\aarch32\nt\gcc-arm-none-eabi\bin") + ";" +
            (Join-Path $VitisDir "tps\mingw\10.0.0\win64.o\nt\bin") + ";" +
            (Join-Path $VitisDir "win64\csim") + ";" +
            $env:Path

$vplus = Join-Path $VitisDir "bin\v++.bat"
$vitisRun = Join-Path $VitisDir "bin\vitis-run.bat"

function Invoke-Logged([string]$exe, [string[]]$arguments, [string]$logName) {
    $log = Join-Path $WorkDir ("logs\" + $logName)
    Push-Location $scriptDir
    try {
        & $exe @arguments *> $log
        $rc = $LASTEXITCODE
    } finally {
        Pop-Location
    }
    return $rc
}

function Invoke-Csynth {
    Write-Host "[hls] csynth + export IP: $cfg -> $WorkDir"
    $rc = Invoke-Logged $vplus @("--compile", "--mode", "hls", "--config", $cfg, "--work_dir", $WorkDir) "csynth.log"
    if ($rc -ne 0) {
        Get-Content (Join-Path $WorkDir "logs\csynth.log") -Tail 40
        throw "HLS csynth failed (rc=$rc); see $(Join-Path $WorkDir 'logs\csynth.log')"
    }
    $ipDir = Join-Path $WorkDir "hls\impl\ip"
    $zip = Join-Path $WorkDir "audio_dsp_core.zip"
    if (-not (Test-Path (Join-Path $ipDir "component.xml"))) {
        throw "HLS export did not produce $ipDir\component.xml"
    }
    Write-Host "[hls] IP export: $ipDir"
    Write-Host "[hls] IP archive: $zip"
}

function Invoke-Csim {
    Write-Host "[hls] csim: $cfg -> $WorkDir"
    $log = Join-Path $WorkDir "logs\csim.log"

    # Vitis 2026.2 csim's MinGW make fails with "/dev/null:1: missing separator"
    # when the work_dir sits on a deep drive path. Running from a subst-mapped
    # short drive root (e.g. Y:\hardware\...) works; map a free drive letter
    # around the csim invocation and release it afterwards.
    $relScript = ""
    $relWork = ""
    $mapped = $false
    if ($scriptDir.StartsWith($repoRoot, [System.StringComparison]::OrdinalIgnoreCase) -and
        $WorkDir.StartsWith($repoRoot, [System.StringComparison]::OrdinalIgnoreCase)) {
        $relScript = $scriptDir.Substring($repoRoot.Length).TrimStart('\')
        $relWork = $WorkDir.Substring($repoRoot.Length).TrimStart('\')
    }
    if ($relScript -ne "" -and $relWork -ne "") {
        foreach ($letter in @("Z", "Y", "X", "W", "V", "U", "T", "S", "R", "Q")) {
            if (-not (Test-Path ($letter + ":\"))) {
                & subst.exe "${letter}:" $repoRoot | Out-Null
                if ($LASTEXITCODE -eq 0) {
                    $mapDrive = $letter
                    $mapped = $true
                }
                break
            }
        }
    }
    try {
        if ($mapped) {
            $runDir = "${mapDrive}:\$relScript"
            $runWork = "${mapDrive}:\$relWork"
        } else {
            $runDir = $scriptDir
            $runWork = $WorkDir
        }
        Push-Location $runDir
        try {
            & $vitisRun --mode hls --config hls_config.cfg --work_dir $runWork --csim *> $log
            $rc = $LASTEXITCODE
        } finally {
            Pop-Location
        }
    } finally {
        if ($mapped) { & subst.exe "${mapDrive}:" /D | Out-Null }
    }
    if ($rc -ne 0) {
        Get-Content $log -Tail 60
        throw "HLS csim failed (rc=$rc); see $log"
    }
    $pass = Select-String -Path $log -Pattern "PASS|Test Passed|passed" -SimpleMatch:$false
    if ($pass) { $pass | Select-Object -Last 5 | ForEach-Object { $_.Line } }
    Write-Host "[hls] csim log: $log"
}

if ($Flow -eq "all") {
    Invoke-Csynth
    Invoke-Csim
} elseif ($Flow -eq "csynth") {
    Invoke-Csynth
} else {
    Invoke-Csim
}
