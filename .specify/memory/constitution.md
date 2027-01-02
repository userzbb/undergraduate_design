# Zynq Audio Studio Constitution

## Core Principles

### I. Scope Honesty (NON-NEGOTIABLE)
Every feature must state its real capability and limits. "语音识别/歌词字幕" is **PC 本地 `faster-whisper` ASR 服务**（中文/英文，模型可切换，默认 `large-v3`），不是板端全量 ASR；板子只负责音频/DSP，并通过 HTTP 调用本地服务。 "人声提取" 是立体声中置声道 STFT 掩蔽，不是 AI 源分离； "降噪" 是平稳谱减； "本地模式" 是不经过板子的 PC 处理链； "板卡模式" 才驱动板载 LED。UI 与文档不能宣称超出已验证能力的结果。

### II. Evidence-First Gates
A feature is only "done" with evidence: offline Go/Python tests, frontend build, XSim simulation, Vivado timing, and real-board runs where hardware is claimed. Label evidence as static / simulation / synthesis / board measurement. Synthetic results never stand in for a board test. A failed check is reported, not hidden. Real song/lyrics accuracy and board audio quality require actual measurement.

### III. Protocol Compatibility and Determinism
The `ZAS1` UDP protocol is the contract between Windows client and board daemon. Header layout, packet types, ACK/error codes, 48 kHz stereo S16LE 5 ms blocks (240 frames), ASR result payload, and spectrum format are versioned and covered by golden/unit tests. Unsupported config or unavailable features return explicit errors or non-blocking warnings; ASR unavailability must never break non-ASR DSP/playback.

### IV. Hardware/Efficient Boundary
The board PS (Go on Linux/ARM) owns streaming, networking, DSP and the ASR HTTP client. The PL is deliberately minimal: AXI4-Lite `audio_ctrl` at `0x40000000` for ID/VERSION/LEDS; no NPU/KWS/DMA. The Windows client owns UI, file decode, local mode, ASR service management, settings persistence and ASR subtitle merging. Heavy models run on the PC (CUDA when available), never on the Zynq-7020.

### V. Reproducible Builds and Images
Client builds are reproducible via `ci.yml` (hosted Linux + Windows): Go tests, frontend build, ASR pytest, Wails exe + NSIS installer. Hardware/image workflows are self-hosted and parameterized by repository variables; no runner-specific absolute paths in code. Board image must be reproducible from fresh XSA → SDT → machine config → `meta-audio` layer → `.wic.xz` + uppercase `BOOT.BIN`. Generated binaries, models, images and local paths never enter Git.

### VI. Fresh Project & Archive Isolation
`main` contains the new Zynq Audio Studio (orphan history). The previous project is preserved on branch/tag `archive/zynq-triggered-capture`. No old source, specs, drivers, Vivado files or thesis content enters `main`. Public SSH keys are the only credential material allowed in the repository.

## Additional Constraints

- Transport: UDP 9100 (board) / 9101 (PC), 48 kHz stereo S16LE, 5 ms blocks; no TCP in real-time audio; SSH is deployment/diagnostics only.
- ASR service: local PC HTTP `0.0.0.0:8765` (`GET /health`, `POST /v1/transcribe`); 48 kHz stereo/mono → 16 kHz mono; Chinese/English (`auto|zh|en`); default `large-v3` GPU `float16` `beam_size=5`; model selectable and persisted; 10 s window / 2 s hop; 30 s timeout.
- ASR is optional: service/path/model failure is shown inline and never blocks EQ/filter, vocal extraction, denoise, spectrum, playback, or config application.
- Persistence: backend `settings.json` in `os.UserConfigDir()/audio-link/` for durable settings; `localStorage` for theme/sidebar/page; no transient state; no hardcoded `asrDir` path.
- Board network: static `192.168.7.2/24` on `eth0`; PC direct `192.168.7.1/24`; `BOOT.BIN` uppercase on SD FAT root; SW1=OFF/OFF; PHY MDIO address 3 (measured).
- LED: `audio_ctrl` `LEDS@0x000C`, bits 0..3; active-low pins J14/K14/J18/H18 (Bank35 3.3 V); bit0 STREAM, bit1 DSP, bit2 ASR, bit3 ATTN; only board mode drives LEDs.
- No private keys, passwords, tokens or personal absolute paths in repository files; CI docs use dynamic run IDs.

## Development Workflow

1. Spec Kit gates: `/speckit.constitution` → `/speckit.specify` → `/speckit.clarify` → `/speckit.plan` → `/speckit.tasks` → `/speckit.implement` → `/speckit.converge`.
2. `specs/001-audio-studio/tasks.md` is the progress ledger; evidence goes under `artifacts/acceptance/`.
3. Tests accompany implementation; protocol/DSP/ASR tests must cover new behavior. Real hardware claims require board runs and recorded evidence.
4. Protocol/contracts changes update all consumers and tests in the same change.
5. Commits are scoped and leave `go test ./...`, frontend build and ASR pytest passing; hosted CI stays green. ASR real-model/GPU tests are local/self-hosted, not hosted CI.

## Governance

This constitution supersedes ad-hoc preferences. Amendments require a written note in the same change, a version bump, and re-checking affected spec, plan, contracts and tasks. Complexity without measured benefit is removed.

**Version**: 1.1.0 | **Ratified**: 2027-01-02 | **Last Amended**: 2027-01-02
