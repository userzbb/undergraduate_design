# Tasks: Zynq Audio Studio (`001-audio-studio`)

**Input**: `specs/001-audio-studio/spec.md`, `plan.md`, `research.md`, `data-model.md`, `contracts/`

**Status legend**: `[x]` implemented/merged and verified; `[ ]` pending or in progress.

## Phase 1: Setup (done)

- [x] T001 Create orphan worktree/branch `userzbb/audio-link` (later renamed to `main`; old `main` archived as `archive/zynq-triggered-capture`).
- [x] T002 Initialize Spec Kit (`specify init`), create feature `001-audio-studio`, update spec/plan/research/data-model/contracts/quickstart/tasks to final Architecture B.
- [x] T003 Add `.gitignore`, README, `go.mod`; ignore build artifacts, node_modules, datasets, models cache, secrets; keep `.omp/.specify/.github` config exception.
- [x] T004 [P] Implement `internal/protocol` header/types/audio/ACK/control/ping per `contracts/udp-protocol.md`.
- [x] T005 [P] Implement CONFIG/Stage validation, presets, error codes in `internal/protocol/config.go`.
- [x] T006 [P] Implement STATUS/SPECTRUM/ASR_RESULT/flags in `internal/protocol/telemetry.go`.
- [x] T007 [P] Protocol golden/round-trip/boundary/validation tests.
- [x] T008 Run `gofmt`, `go test ./internal/protocol`; commit M0 (now on `main`; old history on `archive/zynq-triggered-capture`).

## Phase 2: Foundational

- [x] T009 Final contracts updated for Architecture B: ASR_RESULT type 11, `FlagASR`, `FlagASRVocalSource`, `audio_ctrl` LED block, no KWS/NPU.
- [x] T010 [P] UDP reorder/jitter/logic helpers in board/client/local with tests.
- [x] T011 [P] `cmd/audio-e2e` headless WAV send/receive + JSON stats; `scripts/e2e-board.ps1`.
- [x] T012 [P] Deterministic synthetic test audio helpers in Go/ASR tests (sine/center/side/noise; no large binaries).

## Phase 3: US1 — 板卡模式实时音频 / 滤波 EQ (P1)

- [x] T013 [P] [US1] WAV/MP3/ffmpeg multi-format decode + 48k stereo resample + 240-frame blocks (`internal/audio`).
- [x] T014 [P] [US1] RBJ biquad tests/implementation (LP/HP/BP/PEQ/LowShelf/HighShelf; 0–6 chain; saturation).
- [x] T015 [P] [US1] Client/board state machine, ACK/retry, routing tests (`internal/client`, `internal/board`).
- [x] T016 [P] [US1] Loopback/integration tests for stream/config.
- [x] T017 [US1] Board daemon `cmd/audio-noded`: UDP, session/config/control, DSP, status, PING, LED, `/dev/mem`.
- [x] T018 [US1] WinMM playback wrapper (Windows build tag + non-Windows stub) and jitter buffer.
- [x] T019 [US1] Board protocol error handling: invalid config, unknown packets, stream inactive, noise not learned, ASR unavailable (non-blocking).
- [x] T020 [US1] Wails/Go client backend: board address, start/pause/stop, modes, presets/stages, events.
- [ ] T021 [US1] Real board 5-minute 48 kHz stream + board-mode listening; diagnose/fix "板卡模式不好听"; record `artifacts/acceptance/board-stream.json`.

## Phase 4: US2 — 本地模式（无板子） / 人声 / 降噪 / 频谱 (P1)

- [x] T022 [P] [US2] FFT/STFT + Hann + overlap-add tests (512/hop128; 1024 spectrum 0–24 kHz, 46.875 Hz/bin, 20 Hz push).
- [x] T023 [P] [US2] Vocal center mask + tests (center/side synthetic).
- [x] T024 [P] [US2] Noise learning (1 s) + spectral subtraction + tests (SNR improvement).
- [x] T025 [US2] Board DSP chain order vocal → denoise → biquad → output; spectrum tap; clipping/processing stats.
- [x] T026 [US2] Local mode engine `internal/local`: same Go DSP/winmm; no UDP/LED; direct PC ASR HTTP.
- [x] T027 [US2] Client UI pages: connection/diagnostics, playback, filter/EQ, vocal, denoise, spectrum, lyrics; Magpie-inspired tokens, light/dark, resizable sidebar, responsive layout, docked non-overlapping config bar.
- [x] T028 [US2] Persistence: Go `settings.json` + localStorage UI prefs; refresh/restore without auto-play; non-blocking ASR behavior; tests.
- [ ] T029 [US2] Real listening demo of local mode vocal/denoise/spectrum with real song; record evidence.

## Phase 5: US3 — 本地 PC ASR 服务 + 中英文字幕 (P1)

- [x] T030 [US3] `asr/` FastAPI service `/health`/`/v1/transcribe`: raw S16LE mono/stereo any rate -> 16k mono; zh/en/auto; UTF-8; mock backend; FastAPI tests.
- [x] T031 [US3] GPU support: `gpu` extra pinned nvidia cuBLAS/cuDNN wheels; `cuda_runtime.py` DLL discovery/registration; CUDA tests; default `large-v3` float16 beam5; real RTX 4060 smoke.
- [x] T032 [US3] Board ASR client: **10 s window / 2 s hop / 30 s timeout**; language auto/zh/en; optional vocal-fed (`ASRVocalSource` independent of playback vocal); `ASR_RESULT`; errors non-blocking (`internal/asr`, `internal/board`).
- [x] T033 [US3] Local mode ASR windows 10 s/2 s + direct local URL; board/local shared service.
- [x] T034 [US3] Client subtitles page: language preference (auto/zh/en), ASR switch, optional “先过滤伴奏再识别”, rolling UTF-8 subtitles, inline service state; model info.
- [x] T035 [US3] Rolling transcript merge/dedupe for overlapping 10 s windows (Chinese/English) + tests (follow-up in progress on `audio-pc` until merged).
- [x] T036 [US3] One-click local ASR service manager: configurable `asrDir` (no hardcoded path), folder validation, `uv run --project ... --frozen [--extra gpu]`, hidden console, `/health` polling, ring log, process-tree kill, exit cleanup; Wails methods/events.
- [x] T037 [US3] Model selector: `large-v3` default, `large-v3-turbo`, `medium`, `small`, `base`, `tiny`; persisted; restart managed service; external hint (follow-up in progress on `audio-pc` until merged).
- [x] T038 [US3] Non-blocking ASR regression: ASR down + vocal/EQ/denoise/playback still apply; no global error banner; stale error clears; tests.
- [ ] T039 [US3] Real song zh/en lyrics test (e.g. user mp3), model A/B (`large-v3` vs turbo/medium), latency + completeness evidence; tune window if needed.

## Phase 6: US4 — PL audio_ctrl + 4-LED + 新镜像 + 上板 (P2)

- [x] T040 [US4] `hardware/rtl/audio_ctrl`: AXI-Lite ID/VERSION/LEDS; `led_n=~LEDS`; XDC J14/K14/J18/H18 LVCMOS33.
- [x] T041 [US4] XSim testbench + `scripts/sim-pl.ps1`; reset/ID/VERSION/LEDS/readback/low-active; `TEST_PASS`.
- [x] T042 [US4] `hardware/bd/rebuild.tcl` Vivado 2026.2: PS7 + AXI interconnect + `audio_ctrl @0x40000000`; bitstream/XSA/timing/utilization (WNS +4.283 ns, WHS +0.098 ns).
- [x] T043 [US4] Yocto layer `linux/image/meta-audio`: `audio-noded` recipe/service, static IP 192.168.7.2/24, SSH public key, config, PHY-3 dtsi; no models/NPU.
- [x] T044 [US4] Update `specs`/docs/README for final B architecture and LED map; ensure no stale KWS/NPU in requirements.
- [ ] T045 [US4] Generate SDT from `audio_routed.xsa` + `audio-board.dtsi`, gen-machine-conf, add layer to Ubuntu EDF project; build `.wic.xz` + `BOOT.BIN` + `SHA256SUMS`.
- [ ] T046 [US4] Flash SD, boot board, verify serial/U-Boot/Linux, static IP/SSH, `/dev/zmem` audio_ctrl and LED 16 combos; record evidence.
- [ ] T047 [US4] Real board validation: LED states, UDP stream, board-mode local ASR (zh/en), spectrum, long-run/latency; compare board vs local audio quality.

## Phase 7: US5 — CI / 发布 / 下载文档 (P2)

- [x] T048 [US5] Hosted Linux CI: `go vet`, `go test` (12 packages/173 tests), `npm ci && npm run build`, `uv run --project asr --frozen pytest -q` (84 tests).
- [x] T049 [US5] Hosted Windows CI: Wails build + NSIS; artifact `audio-link-windows` (`audio-link.exe` + `audio-link-amd64-installer.exe`).
- [x] T050 [US5] `release-client.yml`: tag `v*`/dispatch publishes exe/installer/SHA256SUMS to GitHub Release.
- [x] T051 [US5] Self-hosted `build-hardware.yml` / `build-image.yml` with repo variables/runner labels, no hardcoded paths or run IDs.
- [x] T052 [US5] `docs/ci.md`: generic `gh run list`/`gh run download`/`gh release download` for client/hardware/image/release; no hardcoded IDs; artifact extraction paths documented.
- [ ] T053 [US5] Publish a client release tag (e.g. `v0.1.0`) after final model/window follow-up merge; verify release assets.
- [ ] T054 [US5] Run self-hosted hardware/image workflows (or manual equivalents) and archive XSA/SDT/`.wic.xz`/`BOOT.BIN` hashes.

## Dependencies / order

1. US1/US2 core stream/DSP/local/UI are implemented and merged in `audio-link`.
2. US3 ASR service + board/local integration done; pending T035/T037/T039 follow-ups.
3. US4 PL done; T045–T047 image build/board verification are the main remaining deliverable.
4. US5 CI client is green; final release after follow-up merges.
