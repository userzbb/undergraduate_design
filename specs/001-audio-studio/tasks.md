# Tasks: Zynq Audio Studio (`001-audio-studio`)

**Input**: Design documents from `/specs/001-audio-studio/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/

**Organization**: Tasks are grouped by setup/foundational phases and user stories (US1–US4). `[P]` = parallel-safe different files; `[USn]` maps to user story. Every task must update `tasks.md` and cite evidence in `artifacts/` when completed.

## Phase 1: Setup / M0 Foundation

- [x] T001 Create orphan worktree/branch `audio-link` and move the project to an empty tree; keep old `main` untouched (evidence: `git branch --show-current`, `git log --oneline -1`).
- [x] T002 Initialize Spec Kit (`specify init --here --integration omp`) and create `specs/001-audio-studio/` through `/speckit.specify`, `/speckit.plan`, `/speckit.tasks` (evidence: this directory + `.specify/`).
- [x] T003 Add `.gitignore`, `README.md`, `go.mod` for module `github.com/userzbb/undergraduate_design` with Go 1.24; ignore build outputs, node_modules, data, images, logs, local caches (evidence: `git check-ignore` cases).
- [x] T004 [P] Implement `internal/protocol` header, packet types, audio/ACK/CONTROL/PING/PONG encode/decode per `contracts/udp-protocol.md` in `internal/protocol/protocol.go`.
- [x] T005 [P] Implement `internal/protocol` CONFIG/Stage validation, presets, and error codes in `internal/protocol/config.go`.
- [x] T006 [P] Implement STATUS/SPECTRUM/KWS_RESULT encode/decode and flag helpers in `internal/protocol/telemetry.go`.
- [x] T007 [P] Write golden-byte/round-trip/boundary/validation tests in `internal/protocol/protocol_test.go` covering every packet type and preset.
- [x] T008 Run `gofmt`, `go test ./internal/protocol`, and commit M0; push branch `userzbb/audio-link` (evidence: test output + commit hash).

## Phase 2: Foundational (shared by US1–US4)

- [ ] T009 Define package interfaces and build tags for `internal/stream` (client/board), `internal/audio`, `internal/dsp`, `internal/kws`, `internal/npu`; add compile-only stubs where needed.
- [ ] T010 [P] Implement deterministic reorder/jitter buffer helpers in `internal/stream/buffer.go` with unit tests in `buffer_test.go` (loss, duplicate, late, reorder, timeout silence).
- [ ] T011 [P] Create `cmd/audio-e2e` skeleton for headless WAV send/receive and JSON stats; add `scripts/` placeholder build/verify scripts.
- [ ] T012 Add `samples/` generation script or committed small test WAV recipe in `scripts/gen_test_audio.py` (sine, stereo center/side, noise+tone, click) — no binary blobs >100 KB committed.

## Phase 3: US1 — Real-time UDP Stream + Filter/EQ (P1 MVP)

**Goal**: PC selects WAV/MP3, streams UDP blocks, board applies bypass/biquad EQ, PC plays returned audio and shows stats; filter presets switch live.

**Independent Test**: local loopback + board 30 s stream; lowpass/highpass/PEQ quantitative tests; hear live filter changes.

### Tests/contracts

- [ ] T013 [P] [US1] Test WAV/MP3 decode + 48 kHz stereo conversion + 240-frame PCM blocks in `internal/audio/decode_test.go` (PCM16/24/32/float32, mono/stereo, 44.1/48/96 kHz).
- [ ] T014 [P] [US1] Test RBJ biquad coefficients/impulse/response in `internal/dsp/biquad_test.go` for LP/HP/BP/PEQ/LowShelf/HighShelf and stage chain.
- [ ] T015 [P] [US1] Test `internal/stream` client/board state machine + ACK/retry + packet routing with fake clock in `internal/stream/stream_test.go`.
- [ ] T016 [P] [US1] Loopback integration test: `audio-noded` (127.0.0.1) + `audio-e2e` sends WAV through bypass/lowpass and produces output WAV/JSON in `e2e/loopback_test.go` (build tag or normal test).

### Implementation

- [ ] T017 [US1] Implement `internal/audio` WAV parser (PCM16/24/32/float32, mono/stereo), MP3 decoder (`go-mp3`), linear resampler to 48 kHz stereo S16LE, block splitter in `internal/audio/decode.go`.
- [ ] T018 [US1] Implement Windows playback wrapper `internal/audio/player_windows.go` (build tag windows) using winmm `waveOut*` via `golang.org/x/sys/windows`; non-Windows stub for tests.
- [ ] T019 [US1] Implement `internal/dsp/biquad.go` with RBJ formulas, per-channel state, 0–6 stage chain, saturation counter.
- [ ] T020 [US1] Implement `internal/stream/board.go`: UDP socket, session handling, CONTROLS/ACK, CONFIG/ACK validation, 3-packet reorder, STATUS/PING/PONG, audio block loop.
- [ ] T021 [US1] Implement `cmd/audio-noded/main.go` with flags `--udp`, `--devmem`, `--npu-base`, `--config`, `--software-kws`; wire biquad chain and graceful shutdown/logging.
- [ ] T022 [US1] Implement `internal/stream/client.go` + `internal/config` presets/validation for PC; 5 ms pacing, 6-block jitter buffer, ACK retries, STATUS/SPECTRUM/KWS/PONG event parsing, disconnect timeout.
- [ ] T023 [US1] Implement `cmd/audio-link` Go backend (Wails app): file dialog, start/pause/stop, select board address, send CONFIG, emit `audio-state` events, expose preset/filter/stage APIs.
- [ ] T024 [US1] Build Wails frontend shell `frontend/index.html`, `frontend/src/*`, `frontend/style.css`: navigation for 6 pages, connection/status bar, playback controls, filter preset + stage editor; wire to Go bindings.
- [ ] T025 [US1] Implement `cmd/audio-e2e` (write WAV from received blocks, JSON metrics: rx/tx packets, lost, reordered, underruns, clipped, latency click alignment) and `scripts/e2e-board.ps1` first version (board IP parameter).
- [ ] T026 [US1] Verify M1 on existing board via SCP deployment: 30 s 48 kHz stereo stream, bypass/lowpass/highpass/PEQ tests; record `artifacts/acceptance/m1-stream-filter.json` and summary.

### Checkpoint

`go test ./...` green; board live stream without underrun; lowpass 10 kHz attenuation ≥30 dB; PEQ 2.5 kHz +6±1 dB; M1 evidence recorded.

## Phase 4: US2 — Vocal Extraction, Noise Reduction, Real-time Spectrum (P2)

**Goal**: Board implements STFT-based center vocal extraction, 1 s noise profile + spectral subtraction, and 1024-point spectrum; PC has three live pages.

**Independent Test**: synthetic center/side stereo, noise+tone SNR, 1 kHz spectrum peak; real song listening demo.

### Tests

- [ ] T027 [P] [US2] Test FFT/STFT round-trip and Hann window normalization in `internal/dsp/fft_test.go` / `stft_test.go` (reconstruction error < -80 dBFS, 1 kHz peak bin).
- [ ] T028 [P] [US2] Test vocal center mask (center 1 kHz ±1 dB, side 5 kHz attenuated ≥15 dB) in `internal/dsp/vocal_test.go`.
- [ ] T029 [P] [US2] Test noise profile learning + spectral subtraction SNR improvement ≥6 dB at strength 80 in `internal/dsp/denoise_test.go`.
- [ ] T030 [P] [US2] Test spectrum magnitude normalization and bin mapping in `internal/dsp/spectrum_test.go`.

### Implementation

- [ ] T031 [US2] Implement radix-2 float64 FFT (`internal/dsp/fft.go`) and STFT/ISTFT engine (`internal/dsp/stft.go`, 512/128 Hann, overlap-add FIFO).
- [ ] T032 [US2] Implement vocal center extraction in `internal/dsp/vocal.go` (mask formula + temporal smoothing), integrated in board pipeline; output mono duplicated; bypass when disabled.
- [ ] T033 [US2] Implement noise learning and spectral subtraction in `internal/dsp/denoise.go`; board state flags `noise_learning/noise_ready`; CONFIG error 5 when not learned.
- [ ] T034 [US2] Implement 1024-point Hann spectrum computation and 20 Hz SPECTRUM packet scheduling in `internal/stream/board.go` (final output mono mix).
- [ ] T035 [US2] Integrate DSP chain order and latency compensation in `cmd/audio-noded`/`internal/stream`: vocal → denoise → biquad → output; status timing/clipping counters; STFT flush behavior.
- [ ] T036 [US2] Expose vocal/denoise/spectrum Go methods/events in `cmd/audio-link`; implement frontend pages: vocal toggle/level bars/mono warning, noise learn button/strength/status, Canvas spectrum (20 Hz, log freq, dBFS, peak marker).
- [ ] T037 [US2] Add PC tests for config toggling and ACK errors (noise not learned, mono source warning) in `internal/stream`/frontend logic tests.
- [ ] T038 [US2] Verify M1/M2a on board: synthetic vocal/denoise/spectrum tests + real song demo; record `artifacts/acceptance/m2-vocal-denoise-spectrum.json`.

### Checkpoint

US2 acceptance scenarios pass; spectrum peak within ±1 bin; SNR +6 dB; vocal mask criteria met.

## Phase 5: US3 — [SUPERSEDED by Phase 9 architecture B] KWS Model, Go Reference, PL NPU (P3)

> **2027-01-02:** 用户选择 B（PC 本地 ASR、板端调用、中英文歌词字幕）。本 Phase 的 T039–T052 中 KWS/NPU/模型训练部分**不再执行**；由 Phase 9 替代。US3 的新定义见 `spec.md` 修订段与 `research.md` D12。

**Goal**: 10-keyword + unknown int8 KWS working in Go reference and PL RTL; new image reports `pl_ready=1`; PC KWS page displays results; RTL/Go/Python bit-exact.

### ML & Go reference

- [ ] T039 [P] [US3] Create `ml/pyproject.toml`, `download_dataset.py`, `dataset.py`, `features.py` (log-mel 40×49) with tests for shape/values; dataset path configurable.
- [ ] T040 [P] [US3] Implement `ml/train_kws.py` (architecture in contract; float train, calibration, PTQ or STE QAT), `models/kws/accuracy.json` target int8 ≥85%.
- [ ] T041 [US3] Implement `ml/export_npu.py` generating `models/kws/model.json`, `weights.mem`, `bias.mem`, `npu_params_pkg.sv`, 3 test vectors + expected logits; `verify_model.py` checks accuracy/consistency.
- [ ] T042 [P] [US3] Implement 48k→16k downsampler (31-tap FIR), VAD, log-mel + int8 quantizer in `internal/dsp/kws_features.go` with tests matching Python vectors.
- [ ] T043 [P] [US3] Implement `internal/kws` model loader and int8 Go reference inference (conv/pool/requant/GAP/FC, int32 logits/softmax) with test vectors bit-exact in `internal/kws/reference_test.go`.
- [ ] T044 [US3] Add KWS worker/state to board: raw input tap, 200 ms inference schedule, KWS_RESULT frame, VAD state, CONFIG error 6 when NPU unavailable and not `--software-kws`; STATUS flags.
- [ ] T045 [US3] Add KWS page to PC frontend: enable toggle, VAD indicator, label/confidence, 11 probability bars, last 20 events, model/PL readiness; Go event emission.

### PL NPU & board image

- [ ] T046 [P] [US3] Implement RTL `audio_npu_top.sv` AXI4-Lite slave + control FSM + register map per contract in `hardware/rtl/npu/`.
- [ ] T047 [P] [US3] Implement conv/pool/requant/GAP/FC datapath (8 MAC lanes, HWC, weight/bias/param ROM init) and generated `npu_params_pkg.sv`.
- [ ] T048 [US3] Write `hardware/sim/tb_audio_npu.sv` and XSim runner script; test 3 vectors, assert exact 11 int32 logits; resource/timing gate evidence.
- [ ] T049 [US3] Write `hardware/bd/rebuild.tcl`: PS7 config (UART1/GEM0 PHY3/SD0/DDR/FCLK0 100MHz/GP0), AXI interconnect + `audio_npu` at `0x4000_0000`, no PL IO/DMA/IRQ; export `audio_routed.xsa` + `audio.xsa` + timing/resource reports.
- [ ] T050 [US3] Implement `internal/npu` linux/arm `/dev/mem` mmap client (atomic access, version check, poll timeout) + mock; tests for word packing/register sequence without hardware.
- [ ] T051 [US3] Wire `audio-noded` to NPU (`pl_ready` from VERSION, load input words, start/poll/read logits, softmax, KWS_RESULT); software fallback only with `--software-kws`.
- [ ] T052 [US3] Run Vivado hardware flow (XSim + rebuild + SDTGen) and verify timing/resource gates; run board NPU check on new image (or FPGA-loaded bitstream for dev) proving PL logits == Go reference; record `artifacts/acceptance/m3-npu.json`.

### Checkpoint

int8 accuracy ≥85%; XSim 3 vectors exact; Docker… no: WNS ≥0; `pl_ready=1`; KWS result <300 ms on board.

## Phase 6: US4 — New Board Image, CI, Release (P3)

**Goal**: fresh XSA→SDT→machine→`meta-audio` layer builds `.wic.xz` + `BOOT.BIN`; systemd starts daemon; CI produces exe/artifacts; release complete.

- [ ] T053 [US4] Create `linux/image/meta-audio` layer: `audio-noded` recipe (installs CI-built static binary), `audio-noded.service` (root, restart), `10-eth0-static.network` (192.168.7.2/24), authorized_keys public-only, config.json.
- [ ] T054 [US4] Add device-tree fragment/SDT input with GEM0 `ethernet-phy@3` (board fact) and any needed nodes; document SDT→machine flow in `docs/board-setup.md`.
- [ ] T055 [US4] Add `scripts/build-board.sh` and `scripts/build.ps1`: cross-build `audio-noded`, copy into layer `files/`, build Wails exe; deterministic output paths; fail clearly if tool missing.
- [ ] T056 [US4] Create `.github/workflows/ci.yml`: hosted Ubuntu `go vet`/`go test ./...`/frontend build; Windows Wails exe build/upload; no Vivado.
- [ ] T057 [US4] Create `.github/workflows/build-hardware.yml`: self-hosted Windows + Vivado 2026.2; XSim 3-vector gate, rebuild Tcl, SDTGen, artifacts `audio-hardware-<n>`/`audio-sdt`; env/var-driven paths.
- [ ] T058 [US4] Create `.github/workflows/build-image.yml`: self-hosted Ubuntu + EDF; build `audio-noded`, bitbake rootfs + boot artifacts, collect `.wic.xz`/`BOOT.BIN`/`SHA256SUMS`, artifact `audio-edf-<n>`, optional release tag; no hardcoded paths.
- [ ] T059 [US4] Write `docs/ci.md` (runner labels/register, vars, trigger order, artifact download, Vivado vs bitbake matrix) and `docs/board-setup.md` (network, SD card, BOOT.BIN, SW1, static IP).
- [ ] T060 [US4] Build new image on Ubuntu runner, flash SD card + copy `BOOT.BIN`, boot board, verify serial logs, `systemctl status audio-noded`, static IP/SSH, `/dev/mem` NPU version; record evidence.

### Checkpoint

New image boots without manual steps; CI green; hardware + image artifacts exist with hashes.

## Phase 7: Polish / Cross-Cutting / Final Acceptance

- [ ] T061 [P] Implement error-path tests: invalid CONFIG/ACK errors, no-stream noise learn, NPU unavailable, disconnect timeout, unsupported file, config switch during playback; document in `docs/acceptance.md`.
- [ ] T062 [P] Implement latency measurement in `audio-e2e` (click alignment) + total estimated latency in UI; verify ≤50 ms processing/network and ≤80 ms total.
- [ ] T063 [US1/US2/US3] 10-minute stability run with all features enabled; record CPU/memory/processing time/loss/underrun/PL status; save `artifacts/acceptance/longrun-10min.json`.
- [ ] T064 Write `docs/architecture.md`, `docs/protocol.md`, `docs/dsp.md`, `docs/npu.md`, `docs/acceptance.md`; include limitations (KWS not ASR, vocal center mask, stationary denoise) and evidence index.
- [ ] T065 Add/verify sample audio generation & minimal repo assets; ensure `.gitignore` excludes build outputs, data, images, logs, node_modules, secrets; run `git check-ignore`.
- [ ] T066 Final acceptance: `go test ./...`, frontend/Wails build, Python verify, XSim, Vivado reports, `scripts/e2e-board.ps1`; record `artifacts/verification.md` and `artifacts/acceptance/*.json`; run `/speckit.converge` and update tasks.md; commit and push.
- [ ] T067 Release: tag/upload `audio-link.exe`, `.wic.xz`, `BOOT.BIN`, hardware XSA/SDT, `SHA256SUMS`; write release notes with exact hashes and limitations.
- [ ] T068 After user approval, switch default branch to `audio-link` (or replace main per decision) and tag old main `archive/capture-project`; do not delete old history without explicit approval.

## Phase 8: 4-LED Status Indicator (cross-cutting)

- [ ] T069 [US1/US2] Board daemon: add `LEDS` register write in `internal/npu`/`cmd/audio-noded` (0x000C, bit0..3) and state→LED mapping (bit0 stream, bit1 processing active, bit2 KWS ready, bit3 attention/error) per `contracts/npu-registers.md` 2.1; unit tests for all 16 combinations/transitions; update STATUS/log as needed.
- [ ] T070 [US3/US4] RTL/Vivado: add `LEDS` R/W register at 0x000C and `output logic [3:0] led_n = ~LEDS`; add XDC pins J14/K14/J18/H18 LVCMOS33 for `led_n[0..3]`; XSim check reset/low-active; no other PL IO.
- [ ] T071 [US4] Board verification: observe LED patterns 0000/0001/0011/0101/0111/1111 and error patterns while toggling stream/EQ/vocal/denoise/KWS/errors; record in `artifacts/acceptance/leds.json` and `docs/acceptance.md`.
- [ ] T072 Docs/UI: document LED table + active-low pins in `docs/board-setup.md`/`docs/acceptance.md`; optionally show the same 4-bit state in PC status page (computed from status/config) without protocol change.

---

## Phase 9: Architecture B — PC Local ASR (Chinese/English) + Board API Call + LED ASR Bit

> **优先执行；覆盖 Phase 5 的 KWS/NPU 任务。** ASR 是 PC 本地服务，不在板子上运行。

- [ ] T073 [US3] Protocol/contracts: remove KWS payload/labels, add `FlagASR` (bit2), `ASR_RESULT` type 11 (1024 B, UTF-8, language zh/en/unknown), ACK status 6 = ASR unavailable; update golden tests (`internal/protocol`; coordinator may pre-land; verify).
- [ ] T074 [US3] `asr/` local PC service (Python + `faster-whisper`, `uv`): `POST /v1/transcribe` accepts raw 48 kHz stereo S16LE window + query `start_ms, window_ms, rate, channels, language=auto|zh|en`; returns JSON `{status,text,language,window_start_ms,window_end_ms,error?}`; `/health`; model configurable (`small` default; docs recommend `medium/large-v3` on GPU); UTF-8 Chinese/English tests + mock backend tests; run instructions (`asr/README.md`) and firewall/`192.168.7.1:8765`.
- [ ] T075 [US3] Board ASR client (`internal/asr`, `cmd/audio-noded`): `--asr-url` (empty default), `--asr-language auto|zh|en`; when CONFIG ASR enabled, buffer 48k tap and every 2 s POST last 10 s window (overlap 8 s) with 30 s timeout; parse JSON; send `ASR_RESULT` with `result_seq/window/language/status/text`; error/timeout emits status=1 and sets ATTN, does not affect audio; CONFIG ASR with empty URL returns ACK status 6; tests with mock HTTP server (zh/en/error/timeout).
- [ ] T076 [US3] Remove KWS/PL NPU from board: delete/replace `internal/kws` and NPU inference; add `internal/pl` (or `audio_ctrl`) `/dev/mem` client for VERSION/ID/LEDS; map LEDs bit2=ASR ready, bit3 attention incl. ASR error; keep biquad/vocal/denoise/spectrum stream; update tests.
- [ ] T077 [PC] `cmd/audio-link` + `frontend`: replace KWS page with **歌词/字幕** page (ASR enable toggle, language auto/中文/English selector, rolling UTF-8 subtitles with window timestamps, language tag, error/empty status, history); parse `ASR_RESULT` type 11; send `FlagASR`; **multi-format decode via ffmpeg** (`ffmpeg -i file -f s16le -ac 2 -ar 48000 -`), keep pure-Go WAV/MP3 fallback; tests for Chinese/English mock results + formats (WAV/MP3/FLAC/OGG/M4A/AAC generated via ffmpeg if available; otherwise document).
- [ ] T078 [PL/Image] Replace `audio_npu` with `audio_ctrl`: RTL AXI4-Lite (ID 0x41554449, VERSION 0x00010000, LEDS 0x000C), `led_n[3:0]=~LEDS[3:0]`, XDC J14/K14/J18/H18 LVCMOS33; `hardware/bd/rebuild.tcl` PS7 (UART1/GEM0 PHY3/SD0/DDR/FCLK0 100MHz/GP0) + AXI interconnect + `audio_ctrl` at `0x4000_0000`; XSim LED test; update Yocto layer/workflows/docs to remove KWS model/NPU references and add ASR config; new `.wic.xz` + `BOOT.BIN`.
- [ ] T079 [Docs/Setup] Document local ASR service startup (`uv run ...`, model/language options, CPU/GPU tips, Windows firewall `New-NetFirewallRule` for TCP 8765 on 192.168.7.1), board `--asr-url http://192.168.7.1:8765`, Chinese/English usage, LED bit2 ASR meaning, latency expectations; update `quickstart.md`, `README.md`, `docs/board-setup.md`, `docs/ci.md`.
- [ ] T080 [Acceptance] Board/PC ASR acceptance: stream a Chinese song/speech WAV and an English WAV (various formats via ffmpeg), verify subtitles appear in correct language, UTF-8 intact, language tag `zh`/`en`, window timestamps; error path (ASR service stopped → status=1, audio continues, LED ATTN); 10-min long run; record `artifacts/acceptance/asr-zh-en.json` and LED patterns. 

> **Optional/out of scope:** board-side KWS/NPU and 10-word model are removed from this feature under B. Keep only if the user later asks for a separate optional demo.

---

## Dependencies & Execution Order

- Phase 1 (T001–T008) blocks all work.
- Phase 2 (T009–T012) blocks US1/US2/US3; T009 interfaces/protocol are the contract.
- US1 (T013–T026) is MVP; US2 (T027–T038) builds on STFT/buffer but independent files; US3 Go/ML (T039–T045) can run in parallel with US1/US2; RTL (T046–T052) needs model/vector contract (T039–T041) and board image wiring; US4 image/CI (T053–T060) can develop in parallel but final board run depends on US3 RTL/XSA.
- Parallel groups: Phase 3 US1 files vs Phase 5 ML/RTL files vs Phase 6 image layer/CI; do not concurrently edit `internal/stream/board.go`, `cmd/audio-noded/main.go`, or `frontend/` without coordination.
- Tests in each phase must fail before implementation (where practical); all gates recorded in `artifacts/acceptance/`.

## Implementation Strategy

1. M0 foundation done; commit/push.
2. Build MVP US1 end-to-end (PC + board + filter) before touching STFT/KWS UI.
3. Add US2 DSP/pages; verify synthetic metrics.
4. In parallel: ML KWS/Go reference + RTL NPU can proceed once protocol/model contract frozen; then integrate NPU + new image.
5. Build CI/image, run full acceptance, release, archive old main.

## Notes

- `[P]` = parallel-safe files; do not run `go test ./...` concurrently with unpinned `go.mod`/`go.sum` edits.
- Keep public keys only; never commit private keys/passwords/local paths.
- Record evidence path for every completed task in `artifacts/`; synthetic JSON cannot replace board tests.
