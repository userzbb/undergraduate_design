# Research & Decisions

**Feature**: `001-audio-studio`  
**Status**: Architecture B final; earlier KWS/NPU decisions are removed.

## D1 — Transport: UDP for audio, reliable control via ACK/retry

Audio is 48 kHz stereo S16LE in 5 ms blocks (240 frames, 960 B payload) over UDP.
UDP avoids head-of-line latency; `ZAS1` header carries session/seq/timestamp.
CONFIG/CONTROL use explicit ACK and 50 ms retry; audio packets are not retransmitted
(board reorders 3 packets; PC jitter buffer is 6 blocks; missing gaps insert silence).

## D2 — Language and desktop shell

- Board daemon, PC client backend, DSP and tests: Go (stdlib + `golang.org/x/sys/windows`
  where needed; board is stdlib only).
- Desktop UI: Wails v2 + WebView2 (Win11 runtime built in) + React 19 + Vite 8 +
  TypeScript 7. Magpie (`yetone/magpie`) is the visual/interaction reference
  (`internal/gui/assets/app.css`, `context.css`, app shell behavior), not copied;
  Magpie uses Wails v3 beta + vanilla JS/CSS. Wails v2 is used for stability; the
  look comes from design tokens/layout, not the shell version.
- Visual direction: Magpie-like minimal dark/light themes, centralized CSS tokens,
  resizable sidebar (persisted, clamped, double-click reset), responsive auto-fit
  layout, docked non-overlapping config bar, Canvas spectrum.
- No React Native/Tauri/Electron: Wails gives a single Windows exe with embedded
  frontend and native Go calls.

## D3 — PC-local ASR service (Architecture B)

The user chose B after rejecting 10-word KWS/NPU: full speech/lyric recognition
runs on the PC (`asr/`, FastAPI + faster-whisper). Board mode: board posts 10 s
stereo windows to `--asr-url` and relays `ASR_RESULT`; local mode: client calls
the same service directly. Same API for both modes; no Python on board.
Service defaults: `large-v3`, device `auto` (CUDA when available), CUDA `float16`,
beam 5, port 8765, bind `0.0.0.0` so board mode can reach PC IP. Chinese/English
(`auto`/`zh`/`en`) required.

## D4 — GPU/CUDA on Windows

ctranslate2 needs `cublas64_12.dll`/cuDNN 9. Windows wheels are supplied via
optional `gpu` extra pinned to `nvidia-cublas-cu12==12.9.2.10` and
`nvidia-cudnn-cu12==9.29.0.40`; `asr/cuda_runtime.py` adds their `bin` dirs to
`os.add_dll_directory`/`PATH` before model load (path prepend also done on non-Windows
so CI tests behave consistently). Measured on RTX 4060 Laptop 8 GB: large-v3
float16 beam5 works; cold load ~10–13 s; short-clip warm inference ~1–2 s. Tiny
Chinese accuracy was poor; medium/large-v3 with beam5 chosen for quality.

## D5 — Recognition window: 10 s window / 2 s hop (replaces 3 s / 1 s)

The original 3 s window cut sentences and gave incomplete/fragmented lyrics.
Whisper expects longer context. Final: 10 s window (`480000` frames), 2 s hop
(`96000` frames), HTTP timeout 30 s. Overlapping transcript results are merged/
deduplicated in the client (longest common prefix/suffix overlap; update latest
line instead of appending duplicates). Tradeoff: first subtitle latency ≈ 10 s +
inference; acceptable for complete-phrase accuracy; can revisit if needed.

## D6 — Vocal extraction / denoise / optional vocal-fed ASR

- Vocal extraction: stereo STFT 512, hop 128, Hann, center mask
  `( |M|^2 - c|S|^2 ) / (|M|^2 + c|S|^2 )` (temporal smoothing), output mono
  duplicated; center-channel scope, not AI source separation.
- Denoise: 1 s noise-profile learning + spectral subtraction; strength 0–100.
- ASR source is **optional and independent**: default raw stream; `ASR_VOCAL_SOURCE`
  uses vocal+denoise (pre-EQ) for ASR while playback retains its own chain/mix.
  Does not require playback vocal switch to be on; computing vocal for ASR alone
  is allowed.

## D7 — One-click local ASR service + persistence

Client stores `asrDir` in `settings.json` (no absolute path hardcoded); folder must
contain `pyproject.toml`, `uv.lock`, `server.py`. Toggle starts/stops:
`uv run --project <asrDir> --frozen [--extra gpu] python <asrDir>/server.py
--host 0.0.0.0 --port 8765`, hidden console, log ring buffer, `/health` polling,
process-tree kill on stop/app exit. Model selector (`large-v3` default,
`large-v3-turbo`, `medium`, `small`, `base`, `tiny`) persists as `asrModel` and
restarts managed service; external service shows manual-restart hint.
Persistence split: backend `settings.json` for app config; localStorage for
theme/sidebar/page; no transient state saved; restore config without auto-play.

## D8 — ASR must not block other features

Local engine and client apply non-ASR config even when ASR service is down; force
`ASREnabled=false` for that apply (or pending), keep DSP running; ASR errors are
inline in the ASR card, never a global blocking action error. Stale error banners
clear on page change/disable. Regression tests cover vocal/EQ/denoise with ASR off.

## D9 — PL minimal audio_ctrl + 4 LEDs

PL no longer has KWS/NPU. `audio_ctrl` AXI4-Lite @0x40000000: ID 0x41554449,
VERSION 0x00010000, LEDS @0x000C; top `led_n[3:0] = ~LEDS[3:0]`; LED1..4 =
J14/K14/J18/H18, Bank35 LVCMOS33, active-low (ax7z020 skill). LED bits: 0 stream,
1 processing (EQ/vocal/denoise), 2 ASR ready, 3 attention (errors incl ASR
-unavailable/noise not learned); 16 combos in `contracts/pl-registers.md`.
Board only; local mode does not drive LEDs. Vivado 2026.2 build passed: WNS
+4.283 ns, WHS +0.098 ns, 408 LUT, 510 FF, XSim TEST_PASS.

## D10 — CI / release / runner split

Hosted GitHub CI: Linux (`go vet/test`, frontend build, ASR pytest) + Windows
(`wails build -nsis`, exe + NSIS installer) artifacts. Hosted `release-client.yml`
(tag `v*` or dispatch) publishes exe/installer/SHA256SUMS. Self-hosted runners
only for Vivado and EDF BitBake (manual dispatch, repo variables, no machine
paths). Docs download commands resolve latest successful run dynamically; no
hardcoded run IDs. Artifact with `-n` extracts directly into `-D`.

## D11 — Open / pending verification

New `audio_routed.xsa` exists; SDT → gen-machine-conf → BitBake image
(`.wic.xz` + `BOOT.BIN`) and board flashing/verification are pending. Real song
lyric accuracy with 10 s window + large-v3 and "board mode sounds bad" diagnosis
are pending real-hardware tests.
