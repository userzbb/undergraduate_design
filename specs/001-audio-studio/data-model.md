# Data Model — Zynq Audio Studio (Architecture B)

**Feature**: `001-audio-studio`

## Transport / Audio

- **AudioBlock**: 240 frames × 2 ch × s16le = 960 B payload; sequence, session,
  timestamp; 48 kHz stereo.
- **UDP Packet (`ZAS1`)**: 32 B header + payload; types 1–11 (7 reserved):
  `AUDIO_PC2BOARD`, `AUDIO_BOARD2PC`, `CONFIG`, `ACK`, `STATUS`, `SPECTRUM`,
  `ASR_RESULT`, `CONTROL`, `PING`, `PONG`. See `contracts/udp-protocol.md`.
- **StreamConfig**: 128 B payload; flags bit0 vocal, bit1 denoise, bit2 ASR,
  bit3 ASR vocal_source; `denoise_strength` 0..100, `noise_learn` pulse,
  0..6 `Stage` entries.
- **Stage**: enabled, type (LP/HP/BP/PEQ/LowShelf/HighShelf), fc_hz,
  q, gain_db; validated (fc 20..20000, q 0.1..20, gain -24..24).
- **StatusSnapshot**: uptime, rx/tx counters, lost/reordered, avg/max processing
  us, clipped samples, flags (pl_ready, noise_ready, noise_learning, asr_ready,
  stream_active, denoise_active, vocal_active, asr_active), config_seq,
  model_version.
- **SpectrumFrame**: sample_index, 512 bins (0..24 kHz, 46.875 Hz/bin),
  normalized uint16 magnitude, pushed at 20 Hz.

## ASR

- **ASRResult (packet type 11, payload 1024 B)**: `result_seq` (u32),
  `window_start_ms`, `window_end_ms` (u32), `text_len` (u16 <=1000),
  `status` (0 ok,1 error,2 empty), `flags`, `language[8]` ASCII, `text[1000]`
  UTF-8 zero padded.
- **ASRWindow**: board/local default 10 s (480000 frames), hop 2 s (96000),
  HTTP timeout 30 s; board posts S16LE stereo window to
  `POST /v1/transcribe?language=auto|zh|en&window_ms=10000&start_ms=...`.
- **ASRServiceSettings**: `asrDir` (configurable folder containing
  `pyproject.toml`, `uv.lock`, `server.py`), `asrModel` (default `large-v3`;
  options `large-v3-turbo`, `medium`, `small`, `base`, `tiny`), `asrUrl`
  (default `http://127.0.0.1:8765` for local; board uses PC LAN IP:8765),
  `asrLanguage` (`auto|zh|en`), `ASRVocalSource` optional.
- **LocalASRHealth**: `checked`, `ok`, `url`, `message`, `model` (from /health);
  displayed inline in ASR card.
- **ManagedServiceState**: `stopped|starting|ready|error`; pid, command,
  configured dir, log tail; start `uv run --project <asrDir> --frozen [--extra gpu]
  python <asrDir>/server.py --host 0.0.0.0 --port 8765`; health poll; process-tree
  stop.
- **ASR service config** (env/CLI): model/language/device/compute_type/engine/
  host/port/beam; default `large-v3`, `auto`, CUDA float16, beam 5,
  `0.0.0.0:8765`.

## Client State / Persistence

- **RunMode**: `board` (板卡模式) | `local` (本地模式). Board only drives LEDs
  and UDP; local reuses Go DSP and calls local ASR directly.
- **Settings (`settings.json`)**: mode, board address, local ASR URL, `asrDir`,
  `asrModel`, language, EQ stages/preset, vocal/denoise/ASR/vocal-source flags,
  selected file path; atomic save; no hardcoded paths.
- **UI prefs (localStorage)**: theme, sidebar width, current page; restored on
  refresh, validated/clamped.
- **Draft/Applied Config**: UI edits are draft; “应用配置” applies; status shows
  “有待应用的更改”; restoring does not auto-play; transient runtime counters/
  buffers/led states/noise profile/history are not persisted.
- **Transcript rolling merge**: consecutive overlapping ASR results are
  normalized and merged by common prefix/suffix overlap; history avoids
  duplicate lines.

## Board / PL / Image

- **LedState**: 4 bits (bit0 stream, bit1 processing, bit2 ASR, bit3 attention);
  `audio_ctrl` `LEDS` @0x400C; active-low output; 16 combos documented in
  `contracts/npu-registers.md`; local mode has no LED.
- **AudioCtrl registers**: 0x0000 ID=0x41554449, 0x0004 STATUS=0,
  0x0008 VERSION=0x00010000, 0x000C LEDS[3:0].
- **BoardImage**: new `audio_routed.xsa` (exists), SDT directory, machine
  config, `.wic.xz`, `BOOT.BIN` (uppercase), SHA256SUMS, optional GitHub release.
- **Old removed entities**: no KWS result/ModelSpec/NPU registers; legacy names
  remain only in `contracts/npu-registers.md` filename (content is PL register
  + LED map).
