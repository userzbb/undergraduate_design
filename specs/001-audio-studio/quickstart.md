# Quickstart — Zynq Audio Studio

## Prerequisites

- Windows 11 x64, Go 1.24+, Node.js 20+/npm, Wails CLI v2, `ffmpeg` on PATH.
- For local ASR: Python 3.11+ and [`uv`](https://docs.astral.sh/uv/); NVIDIA GPU is
  optional but recommended (default `large-v3`).
- Board mode: AX7Z020 non-B, SD card with new `.wic` + `BOOT.BIN`, PC Ethernet
  `192.168.7.1/24`, board `192.168.7.2/24`, SW1=OFF/OFF; JTAG optional.

## Build & test (no board needed)

```powershell
# from the audio-link repository root
go vet ./...
go test ./...
cd frontend; npm ci; npm run build; cd ..

# ASR service unit tests (mock backend, no model download)
uv run --project asr --frozen pytest -q

# Windows client (exe + NSIS installer; needs NSIS for installer)
cd cmd/audio-link
wails build -platform windows/amd64 -nsis
```

Outputs: `cmd/audio-link/build/bin/audio-link.exe` and
`audio-link-amd64-installer.exe`. CI artifacts and release downloads are in
`docs/ci.md` (always resolve latest run dynamically, no hardcoded IDs).

## Run ASR service (PC)

Preferred one-click: **连接与诊断 → 本机 ASR 服务**; choose the `asr/` folder
(configurable, stored as `asrDir` in `settings.json`, no hardcoded path), select
model (`large-v3` default, `large-v3-turbo`, `medium`, `small`, `base`, `tiny`),
flip the switch. The client runs `uv run --project <asr-dir> --frozen --extra gpu
python <asr-dir>/server.py --host 0.0.0.0 --port 8765`, waits for `/health`, and
shows status/log.

Manual equivalent:

```powershell
uv sync --project asr --extra gpu     # installs CUDA 12 cuBLAS/cuDNN 9 wheels (GPU)
uv run --project asr --extra gpu python -m asr.server --host 0.0.0.0 --port 8765
# or: ASR_MODEL=large-v3-turbo uv run --project asr --extra gpu python asr/server.py
```

Local mode URL: `http://127.0.0.1:8765`; board mode: use PC LAN IP (default
direct cable `http://192.168.7.1:8765`) in the board's `--asr-url`.

## Using the client

1. Choose **板卡模式** (UDP to board) or **本地模式** (PC-only; no UDP/LED).
2. Pick an audio file (WAV/MP3/FLAC/OGG/AAC/M4A/Opus; ffmpeg decodes).
3. Apply filter/EQ preset or custom stages, vocal extraction, denoise (learn
   noise while playing), spectrum; ASR can be toggled independently and does not
   block other features if unavailable.
   **系统 → 硬件加速 → 启用板端硬件加速** is the single global toggle for
   CONFIG `FlagHWAccel` (bit4), applied on the next “应用配置”: the board runs
   vocal extraction, denoise, EQ/filter, spectrum and the streaming STFT in PL
   when enabled, and falls back to its CPU DSP as a whole when off, unavailable
   or failing. Status comes from STATUS `FlagHWReady` (bit8) /
  `FlagHWActive` (bit9) and is shown with the hardware named: `PL 硬件加速中`,
  `PL 就绪（硬件加速未启用）`, `已启用，等待板端 PL`,
  `CPU 回退（板端处理器处理）`, `未启用（CPU 处理）`,
  `本地模式不适用（无板端 PL）`. The page also documents the hardware:
   Zynq-7020 PL DSP engine `audio_dsp_top` (Vitis HLS-generated IP integrated
   in the Vivado BD), AXI4-Stream + AXI DMA (MM2S/S2MM,
   base 0x40020000), AXI4-Lite control/status (`audio_dsp` base 0x40010000),
   PS7 `S_AXI_HP0` to DDR, FCLK0 100 MHz, existing `audio_ctrl` LED block at
   0x40000000 unchanged; PL modules = STFT/ISTFT, vocal mask, denoise, 6-stage
   biquad, 1024-point spectrum FFT; ASR/Whisper stays on the PC service and the
   PS ARM Cortex-A9 only does HTTP/protocol/network/control and CPU-DSP
   fallback. 均衡与滤波 / 人声与降噪 / 实时频谱 / 播放 pages show a read-only
   status badge with the algorithm attribution (no toggle); 歌词字幕 has no
   hardware switch and ASR stays on the PC service. Older boards ignore the
   flag and report no HW bits, which the client shows as CPU fallback. Local
   mode has no board PL: the switch is disabled and the flag is never sent.
4. Optional “先过滤伴奏再识别” uses vocal/denoise output for ASR while playback
   keeps its own chain. ASR window is **10 s with 2 s hop** (30 s HTTP timeout).
5. Settings persist across refresh/restart (no auto-play).

## Board image / flashing (pending build)

1. XSA already built: `audio-pl/build/vivado/audio_routed.xsa` (or rebuilt with
   `hardware/bd/rebuild.tcl`).
2. Generate SDT from XSA with `linux/image/meta-audio/recipes-bsp/audio-dts/files/audio-board.dtsi`
   (PHY address 3), then `gen-machine-conf parse-sdt` on the Ubuntu EDF shell.
3. Add `linux/image/meta-audio` layer; build `.wic` + `BOOT.BIN` per
   `docs/ci.md` (`build-image.yml` or manual BitBake).
4. Flash `.wic.xz` to SD card; copy `BOOT.BIN` (uppercase) to FAT root;
   SW1=OFF/OFF; power on; verify serial/static IP/SSH/`/dev/zmem` LED block.
5. Real-board acceptance: LED 16-combo, UDP stream, local/board ASR with zh/en
   song, “board mode sounds bad” diagnosis — pending. Use `scripts/e2e-board.ps1`
   / `cmd/audio-e2e`.

## Notes / limits

- Local ASR is a PC service; the board never runs Python or Whisper.
- `large-v3` fits RTX 4060 8 GB; if VRAM is tight use `int8_float16` or medium.
- Real song lyric accuracy and board-mode audio quality still require real-board
  listening tests; no synthetic claim.
