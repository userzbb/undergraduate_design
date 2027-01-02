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
- [x] T035 [US3] Rolling transcript merge/dedupe for overlapping 10 s windows (Chinese/English) + tests.
- [x] T036 [US3] One-click local ASR service manager: configurable `asrDir` (no hardcoded path), folder validation, `uv run --project ... --frozen [--extra gpu]`, hidden console, `/health` polling, ring log, process-tree kill, exit cleanup; Wails methods/events.
- [x] T037 [US3] Model selector: `large-v3` default, `large-v3-turbo`, `medium`, `small`, `base`, `tiny`; persisted; restart managed service; external hint.
- [x] T038 [US3] Non-blocking ASR regression: ASR down + vocal/EQ/denoise/playback still apply; no global error banner; stale error clears; tests.
- [ ] T039 [US3] Real song zh/en lyrics test (e.g. user mp3), model A/B (`large-v3` vs turbo/medium), latency + completeness evidence; tune window if needed.

## Phase 6: US4 — PL audio_ctrl + 4-LED + 新镜像 + 上板 (P2)

- [x] T040 [US4] `hardware/rtl/audio_ctrl`: AXI-Lite ID/VERSION/LEDS; `led_n=~LEDS`; XDC J14/K14/J18/H18 LVCMOS33.
- [x] T041 [US4] XSim testbench + `scripts/sim-pl.ps1`; reset/ID/VERSION/LEDS/readback/low-active; `TEST_PASS`.
- [x] T042 [US4] `hardware/bd/rebuild.tcl` Vivado 2026.2: PS7 + AXI interconnect + `audio_ctrl @0x40000000`; bitstream/XSA/timing/utilization (WNS +4.283 ns, WHS +0.098 ns).
- [x] T043 [US4] Yocto layer `linux/image/meta-audio`: `audio-noded` recipe/service, static IP 192.168.7.2/24, SSH public key, config, PHY-3 dtsi; no models/NPU.
- [x] T044 [US4] Update `specs`/docs/README for final B architecture and LED map; ensure no stale KWS/NPU in requirements.
- [x] T045 [US4] Generate SDT from `audio_routed.xsa` + `audio-board.dtsi`, gen-machine-conf, add layer to Ubuntu EDF project; build `.wic.xz` + `BOOT.BIN` + `SHA256SUMS` (self-hosted `build-image` run `53302598161`, artifact `audio-edf-8`, sha256 verified via `make download-image`).
- [ ] T046 [US4] Flash SD, boot board, verify serial/U-Boot/Linux, static IP/SSH, `/dev/mem` audio_ctrl and LED 16 combos; record evidence.
- [ ] T047 [US4] Real board validation: LED states, UDP stream, board-mode local ASR (zh/en), spectrum, long-run/latency; compare board vs local audio quality.

## Phase 7: US5 — CI / 发布 / 下载文档 (P2)

- [x] T048 [US5] Hosted Linux CI: `go vet`, `go test` (12 packages/202 tests), `npm ci && npm run build`, `uv run --project asr --frozen pytest -q` (84 tests).
- [x] T049 [US5] Hosted Windows CI: Wails build + NSIS; artifact `audio-link-windows` (`audio-link.exe` + `audio-link-amd64-installer.exe`).
- [x] T050 [US5] `release-client.yml`: tag `v*`/dispatch publishes exe/installer/SHA256SUMS to GitHub Release.
- [x] T051 [US5] Self-hosted `build-hardware.yml` / `build-image.yml` with repo variables/runner labels, no hardcoded paths or run IDs.
- [x] T052 [US5] `docs/ci.md`: generic `gh run list`/`gh run download`/`gh release download` for client/hardware/image/release; no hardcoded IDs; artifact extraction paths documented.
- [ ] T053 [US5] Publish a client release tag (e.g. `v0.1.0`); verify release assets.
- [ ] T054 [US5] Run self-hosted hardware/image workflows (or manual equivalents) and archive XSA/SDT/`.wic.xz`/`BOOT.BIN` hashes.

## Phase 8: US6 — FPGA 硬件加速 DSP（PL 后端 + AXI DMA，保留 CPU 回退）

- [ ] T055 [US6] 规格与定点黄金模型：`docs/hw-dsp.md` + `specs/001-audio-studio/contracts/hw-dsp.md`（AXI-Lite 控制 0x40010000 + AXI DMA 0x40020000 + AXI4-Stream、寄存器/延迟 512/定点格式、协议 FlagHWAccel/HWReady/HWActive）+ Go 定点参考模型 + `hardware/sim/hwdsp/vectors/`（`hw-dsp-spec`）。
- [ ] T056 [US6] PL 硬件实现（Vitis HLS）：HLS C++ 算法核心（`ap_fixed`/`hls::stream`/`hls::task`；STFT 512/Hann/hop128、人声提取、降噪、6 段 biquad、频谱 1024 FFT、ISTFT/OLA）→ HLS csim 对齐 `hardware/sim/hwdsp/vectors/` → `vitis-run --mode hls`/`v++ --mode hls` csynth 导出 IP（可复现 Tcl 入库）+ 薄 SystemVerilog wrapper 做 AXI4-Lite/AXI4-Stream 契约适配；HLS csim/综合门禁（`hw-dsp-hls` / `hw-dsp-hls-ip`）。
- [ ] T057 [US6] 板端软件：协议 FlagHWAccel/HWReady/HWActive、内核模块 `audio_dma`（`/dev/audio_dma`、recipe `inherit module`）、Go 硬件后端（AXI DMA 双缓冲、512 延迟对齐、配置/噪声学习/频谱映射、超时/溢出/ID 不符回退原 CPU DSP）+ fake-bus 测试（`hw-dsp-sw`）；原 `internal/dsp` CPU 实现保留。
- [ ] T058 [US6] 客户端：系统→硬件加速页唯一总开关“启用板端硬件加速”（仅板卡模式、草稿应用配置）、持久化、CONFIG FlagHWAccel、STATUS FlagHWReady/FlagHWActive 状态短名与工作台只读徽标；typecheck/build（`hw-dsp-client`）。
- [ ] T059 [US6] BD/硬件门禁：`audio_bd.tcl` 加入 `audio_dsp @0x40010000`（HLS 生成 IP + 薄 wrapper）+ AXI DMA @0x40020000 + PS7 `S_AXI_HP0` + 流连接；`rebuild.tcl` 纳入 HLS IP/薄 wrapper；Vivado 2026.2 重建：HLS IP 导出/PL 仿真门禁、综合/实现/bitstream、WNS≥0、无未约束内部端点；导出 XSA+报告（`hw-dsp-hls-bd`，按 Ross skills：vivado-spec-generator/vivado-ipi-assembler/vivado-ip-configurator/vivado-simulate-rtl）。
- [ ] T060 [US6] XSA→SDT→机器配置：按 `esw-xsa-to-sdt`/`esw-gen-machine-conf` 重跑阶段 2→3（PS7 启用 HP 端口后必须重生成 SDT/machine），生成的 DTS 含 PHY 节点与 HP 配置。
- [ ] T061 [US6] 层/镜像重建：`meta-audio` 增加 `audio-dma` 内核模块 recipe 并装进镜像；EDF 构建 `.wic.xz` + `BOOT.BIN` + `SHA256SUMS`（`esw-yocto-build`，不写死路径/run ID）。
- [ ] T062 [US6] 上板门禁：烧 SD；`/dev/audio_dma` 存在、`0x40010000` 读 ID=0x48574453/VERSION、`0x40020000` DMA 可配置；开硬件加速播放/UDP 流，STATUS HWReady/HWActive=1；断硬件/关开关回退 CPU 仍可播；记录镜像/BOOT.BIN 哈希与串口证据。
- [ ] T063 [US6] 精度/性能验收：硬件 vs CPU 输出对比（中心人声/侧伴奏/低频贝斯、RMS/SNR）、延迟 512 样本对齐、频谱 bin、长稳、CPU 占用对比；证据归档 `artifacts/hw-dsp/`。
- [ ] T064 [US6] CI/Release：自托管 `build-hardware`（含新 XSA/报告/SDT）与 `build-image` 成功；文档更新（`docs/pl.md`/`docs/board-setup.md`/README）；用 `make release TAG=...` 发布后验证资产哈希。

## Dependencies / order

1. US1/US2 core stream/DSP/local/UI are implemented and merged in `main`.
2. US3 ASR service + board/local integration done; T039 real-song test pending.
3. US4 PL done; T045–T047 image build/board verification are the main remaining deliverable.
4. US5 CI client is green; final release remains pending.
5. US6 硬件加速（T055–T064）：改动 PL/BD/PS7（S_AXI_HP0）与协议/镜像，必须重走阶段 1→2→3→5→6→7→8；CPU `internal/dsp` 保留为回退。依赖顺序：T055 契约/模型 → T056 Vitis HLS C++ 核心/IP 导出 + 薄 wrapper（可并行 T057/T058）→ T059 BD/综合 → T060 SDT/machine → T061 镜像 → T062/T063 上板 → T064 CI/Release。
