# Zynq Audio Studio Constitution

## Core Principles

### I. Scope Honesty (NON-NEGOTIABLE)
Every user-facing feature must state its real capability and limitations. "语音识别" means fixed-vocabulary 10-keyword spotting (KWS) plus VAD, not open-vocabulary speech-to-text. "提取人声" means stereo center-channel STFT masking, not AI stem separation. "降噪" means stationary spectral subtraction with a learned 1 s noise profile, not AI denoising. The UI and documentation must label these limits; no claim may exceed the evidence recorded on the board.

### II. Evidence-First Gates
A feature is only "done" when its required evidence exists: offline Go/Python tests, RTL simulation with bit-exact vectors, Vivado timing/resource reports, and real-board measurements, each labelled as static / simulation / synthesis / board measurement. A synthetic JSON result cannot stand in for a board test. Missing evidence blocks the milestone; a failed check is reported, not hidden.

### III. Protocol Compatibility and Determinism
The UDP `ZAS1` protocol is the contract between the Windows client and the board daemon. Packet layouts, error codes, sample format (48 kHz stereo S16LE, 5 ms / 240-frame blocks), and KWS label order are versioned and covered by golden byte tests. No silent fallback is allowed: an unsupported config, missing noise profile, or unavailable NPU returns an explicit ACK error and preserves the previous valid configuration.

### IV. Hardware/Efficient Boundary
The board's PS (Go on Linux/ARM) owns control, networking, streaming, and 48 kHz DSP where the Cortex-A9 has ample headroom. The PL owns the compute-heavy KWS CNN NPU behind a fixed AXI4-Lite register map; no DMA or PL external pins are required for v1. Any movement of DSP into PL must be justified by measured throughput/latency benefit before adding complexity.

### V. Bit-Exact Model and Reproducible Factory Path
The KWS model is defined by committed `model.json`, quantized weight/bias memory files, and generated RTL parameter package. RTL simulation must match the Go int8 reference and Python export bit-for-bit on committed test vectors. The board image must be reproducible from a fresh XSA through SDT, machine config, Yocto layer, `.wic.xz` and `BOOT.BIN`; generated binaries, images, and local paths never enter Git.

### VI. Fresh Project Isolation
`audio-link` replaces the previous repository project. It starts as an orphan branch with no old source, specs, drivers, Vivado files, or thesis content. The old `main` remains archived until the new project passes acceptance; public keys are the only credential material allowed in the repository.

## Additional Constraints

- Transport: UDP 9100 (board) / 9101 (PC); no TCP in the real-time audio path; SSH is deployment/diagnostics only.
- Audio format: 48 kHz, stereo, S16LE, 5 ms blocks (960 B payload); source MP3/WAV non-48k is resampled by the PC client.
- KWS input: 16 kHz mono log-mel 40×49; 10 keywords + unknown; int8 model; target test-set top-1 ≥ 85%.
- PL: AXI4-Lite only at `0x4000_0000`; 100 MHz; 8 MAC lanes; inference ≤ 20 ms; resource limits LUT ≤ 45k, FF ≤ 90k, BRAM ≤ 100/140, DSP ≤ 40/220; WNS ≥ 0.
- Board network: static `192.168.7.2/24` on `eth0`; PC direct `192.168.7.1/24`; `BOOT.BIN` uppercase on SD FAT root; SW1 = OFF/OFF.
- No private keys, passwords, tokens, or personal paths in repository files.
- Python ML dependencies are optional for hosted light CI; model artifacts and Go/RTL vectors are committed.

## Development Workflow

1. Spec Kit gates: `/speckit.constitution` → `/speckit.specify` → `/speckit.clarify` → `/speckit.plan` → `/speckit.tasks` → `/speckit.implement` → `/speckit.converge`.
2. `specs/001-audio-studio/tasks.md` is the progress ledger; every completed task cites its evidence path under `artifacts/`.
3. Tests are written beside the implementation; protocol/DSP/model golden tests must fail before the corresponding behavior exists. RTL vectors are generated from the Python/Go reference and checked in.
4. Milestones M0–M4 in `plan.md` are sequential gates; a later milestone does not start on a failed earlier gate.
5. Changes to protocol, labels, model shape, or register map require updating contracts and all consumers in the same change.
6. Commits are scoped and leave `go test ./...` passing; CI workflows must not hardcode runner-specific absolute paths.

## Governance

This constitution supersedes ad-hoc preferences for this project. Amendments require a written note in the same change, a version bump, and re-checking affected spec, plan, contracts, and tasks. All reviews verify compliance with the gates above; complexity added without measurement must be removed.

**Version**: 1.0.0 | **Ratified**: 2027-01-02 | **Last Amended**: 2027-01-02
