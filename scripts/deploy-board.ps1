[CmdletBinding()]
param(
    [string]$Board = '192.168.7.2',
    [string]$User = 'amd-edf',
    [string]$Binary = 'dist/audio-noded',
    [int]$Port = 22
)

# Development deployment only. Copies a locally cross-built audio-noded to the
# board and restarts it over SSH. Real-time audio never uses SSH: it flows over
# UDP :9100 directly between the PC and the board. Final acceptance requires
# flashing the .wic.xz + BOOT.BIN produced by the image workflow.

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$RepoRoot = Split-Path -Parent $PSScriptRoot
Set-Location $RepoRoot

function Fail([string]$Message) {
    Write-Host "error: $Message" -ForegroundColor Red
    exit 1
}

$binaryPath = if ([System.IO.Path]::IsPathRooted($Binary)) {
    $Binary
} else {
    Join-Path $RepoRoot $Binary
}
if (-not (Test-Path -Path $binaryPath -PathType Leaf)) {
    Fail ("binary not found: $binaryPath. Build it first, e.g. " +
          "`$env:GOOS='linux'; `$env:GOARCH='arm'; `$env:GOARM='7'; `$env:CGO_ENABLED='0'; go build -o dist/audio-noded ./cmd/audio-noded, " +
          "then rebuild with scripts/build-board.sh.")
}

foreach ($tool in @('scp', 'ssh')) {
    if (-not (Get-Command $tool -ErrorAction SilentlyContinue)) {
        Fail "$tool not found in PATH (install the OpenSSH Client feature)"
    }
}

$target = "${User}@${Board}"

Write-Host "Dev deploy: ${binaryPath} -> ${target}:/tmp/audio-noded"
Write-Host 'Note: real-time audio uses UDP :9100, not SSH; SSH is only for deployment/diagnostics.'

& scp -P $Port -o ConnectTimeout=10 $binaryPath "${target}:/tmp/audio-noded"
if ($LASTEXITCODE -ne 0) {
    Fail "scp failed with exit code $LASTEXITCODE"
}

$remoteScript = @'
set -e
chmod 0755 /tmp/audio-noded
if command -v systemctl >/dev/null 2>&1 && systemctl list-unit-files audio-noded.service 2>/dev/null | grep -q '^audio-noded\.service'; then
    sudo install -m 0755 /tmp/audio-noded /usr/bin/audio-noded
    sudo systemctl restart audio-noded.service
    sudo systemctl --no-pager --full status audio-noded.service | head -n 20
else
    sudo pkill -f '/tmp/audio-noded' 2>/dev/null || true
    sudo sh -c 'nohup /tmp/audio-noded --udp :9100 --devmem /dev/mem --pl-base 0x40000000 --config /etc/audio-noded/config.json --asr-url http://192.168.7.1:8765 --asr-language auto >/tmp/audio-noded.log 2>&1 &'
    echo 'Started /tmp/audio-noded in background; log: /tmp/audio-noded.log'
fi
'@

$encoded = [Convert]::ToBase64String([System.Text.Encoding]::UTF8.GetBytes($remoteScript))
& ssh -tt -p $Port -o ConnectTimeout=10 $target "echo $encoded | base64 -d | bash -s"
if ($LASTEXITCODE -ne 0) {
    Fail "ssh restart failed with exit code $LASTEXITCODE"
}

Write-Host 'Dev deploy complete. For final images, flash the .wic.xz + BOOT.BIN artifacts instead.'
