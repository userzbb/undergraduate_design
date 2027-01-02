# Board Hardware DSP Backend — Linux / Go Side

Board-side (Zynq-7000 AX7Z020) implementation of the hardware-accelerated DSP
path from `hw-dsp-contract.md` (draft v0.3): **AXI4-Stream + Xilinx AXI DMA**
data path, **AXI4-Lite** control/status/config/spectrum, kernel coherent DMA
buffer module `audio_dma`, and the Go daemon backend with transparent CPU
fallback. The existing CPU Go DSP chain (`internal/dsp`) is untouched and
remains the default/fallback.

> Scope: this document covers the Linux kernel module, Yocto recipe, Go
> backend (`internal/hwdsp`), daemon wiring (`internal/board`,
> `cmd/audio-noded`) and protocol flags. PL implementation (Vitis HLS C++
> core + generated IP + thin wrapper), BD integration, fixed-point reference
> model and golden vectors are owned by `hw-dsp-spec` / `hw-dsp-hls` /
> `hw-dsp-hls-ip` / `hw-dsp-hls-bd`.

## 1. Protocol

`internal/protocol`:

| Field | Meaning |
|---|---|
| CONFIG flag `FlagHWAccel = 1<<4` (`Config.HWAccel`) | Client requests board hardware acceleration. Backward compatible: old boards ignore/never see the bit (old clients send 0), new board accepts it. |
| STATUS `FlagHWReady = 1<<8` | Hardware probe OK (`audio_dsp` ID/VERSION, AXI DMA + coherent buffer mapped) and not faulted. |
| STATUS `FlagHWActive = 1<<9` | Current stream is being processed by the hardware path; cleared on CPU fallback or when `HWAccel` is off. |

Hardware is only used when **both** `Config.HWAccel` is set and the probe is OK.
If the probe fails or `HWAccel` is not requested, CONFIG is still ACKed OK and
the CPU chain runs; `FlagHWActive` stays clear.

## 2. Kernel module `audio_dma`

Recipe: `linux/image/meta-audio/recipes-kernel/audio-dma/audio-dma_0.1.bb`
(`inherit module`, `KERNEL_MODULE_AUTOLOAD += "audio_dma"`). The
`audio-noded` recipe `RRECOMMENDS` it, so installing `audio-noded` in the image
pulls the module package in; `audio_dma` is loaded at boot.

Source (`files/audio_dma.c`) registers a simple platform device whose
probe/remove allocate and free:

- one physically contiguous, cache-coherent 64 KB DMA buffer
  (`dma_alloc_coherent`, 32-bit DMA mask): 16 slots × 4 KB
  (`SLOT_SIZE=4096`, `SLOTS=16`);
- char device `/dev/audio_dma` (dynamic major, `class_create` + `device_create`;
  device node created by devtmpfs/udev);
- `mmap` maps the coherent (non-cached) CPU mapping at offset 0
  (`dma_mmap_coherent`, size ≤ 64 KB);
- `ioctl(AUDIO_DMA_IOC_GET_INFO)` (`_IOR('a', 1, struct audio_dma_info)`)
  returns:

```c
struct audio_dma_info {
    __u64 phys;       /* physical base address for AXI DMA */
    __u32 size;       /* 65536 */
    __u32 slot_size;  /* 4096 */
    __u32 slots;      /* 16 */
    __u32 reserved;
};
```

No device tree node is needed (platform device registered by the module).
Kernel compatibility: `class_create()` one-arg form on Linux ≥ 6.4;
`platform_driver.remove` returns `void` on Linux ≥ 6.11. EDF 2026.2 ships
Linux 6.18.40 (Xilinx) ARMv7.

### Module build status

- **Compiled successfully** against the real EDF 2026.2 kernel build tree on
  the Ubuntu build VM (`6.18.40-xilinx-g85261a88dc95`, `ARCH=arm`,
  `CROSS_COMPILE=arm-amd-linux-gnueabi-`, toolchain GCC 15.3.0 from
  `tmp/sysroots-components`, full kernel artifacts from
  `tmp/work-shared/<common-machine>/kernel-build-artifacts`): `audio_dma.ko`
  produced with no warnings/errors
  (`ELF 32-bit LSB relocatable, ARM, EABI5`).

Example manual out-of-tree check (run inside the sourced EDF build environment
on the VM; paths come from the project's `AUDIO_PROJECT`):

```bash
E=<EDF project sources/build>
export PATH=<gcc-cross-arm>/usr/bin/arm-amd-linux-gnueabi:<binutils-cross-arm>/usr/bin/arm-amd-linux-gnueabi:$PATH
export ARCH=arm CROSS_COMPILE=arm-amd-linux-gnueabi-
make -C <kernel-source> O=<kernel-build-artifacts> M=<module-dir> modules
```

- **BitBake/recipe build**: recipe is syntactically reviewed against the EDF
  2026.2 Yocto classes (`module.bbclass`, `kernel-module-split.bbclass`,
  `UNPACKDIR`) but **not** built through `bitbake` in this change (no image
  rebuild / on-board load test was run).

## 3. Go backend `internal/hwdsp`

Files:

| File | Role |
|---|---|
| `regs.go` | `audio_dsp` AXI4-Lite register map, CTRL/STATUS/CAP bits, AXI DMA register offsets/masks, streaming geometry/fixed-point constants. |
| `bus.go` | `Bus`, `CoherentBuffer`, `Backend` interfaces; `Device` implementing probe, config mapping, DMA transfers, noise learn, spectrum polling, fault latch. |
| `mapping.go` | `protocol.Stage` → Go-normalized `dsp.DesignBiquad` coefficients (48 kHz RBJ, same as CPU chain). |
| `mmap_linux.go` | `/dev/mem` window mapping for `audio_dsp` (`0x40010000`) and `axi_dma` (`0x40020000`), `OpenDevice`. |
| `coherent_linux.go` | `/dev/audio_dma` open + ioctl `GET_INFO` + mmap. |
| `mmap_other.go` | Non-Linux stub returning `ErrUnsupported` (so Windows builds/tests compile). |

Register/stream behaviour:

- Probe: `ID` (`0x0000` == `0x48574453` "HWDS"), `VERSION` (`0x0004` ==
  `0x00010000`), `CAPABILITIES` (`0x0098`, bit0 = optional ASR tap).
  `Reprobe()` re-reads ID/VERSION and clears a previous fault so a later
  session can retry.
- Config mapping (`ApplyConfig`):
  - `DENOISE_STRENGTH` (`0x0010`): unsigned Q15 `round(strength*32768/100)`,
    clamp `0..32768`.
  - `BLOCK_FRAMES` (`0x0014`): `240` (informational for HW).
  - `BIQUAD_COEF` (`0x0020 + (stage*5+coef)*4`): enabled CONFIG stages packed
    in order (max 6); unused stages written as unity (`b0=1`, rest 0).
    Coefficients are signed 28-bit **Q5.23** payloads sign-extended into the
    32-bit register (`1.0 = 1<<23`, range ±16), matching the `hw-dsp-spec`
    fixed-point model (`internal/hwdsp/biquad.go`, `fixed.go`). `CoefFracBits = 23`
    and `CoefSatMin/Max = -(1<<27)..(1<<27)-1` are the only scaling constants
    on the software side.
  - `CTRL` (`0x0008`): `[0] enable=1`, `[1] vocal`, `[2] denoise`,
    `[3] spectrum=1`, `[4] biquad=1` iff at least one enabled stage,
    `[5] noise_learn`, `[6] asr_tap=0` (hardware context optional; not
    requested by the daemon), `[7] soft_reset` (W1P, written only by
    `BeginSession`).
- Session start (`BeginSession`): CTRL soft reset (bit7 then 0), DMA reset
  (both channels: CR reset → poll SR halted → CR run/stop, interrupts masked),
  apply config, clear the stream counters and seed a **512-frame zero output
  FIFO** (2048 bytes of stereo S16 in Go memory).
- Chunk transfer (`Process`): copy 240 stereo frames (960 bytes, S16LE L,R)
  into a 4 KB coherent slot; program MM2S (src phys, 960 bytes) and, when the
  streaming core has released output frames, S2MM (dst phys, exact released
  length); poll `SR` IOC bits with a bounded timeout (20 ms default) checking
  error bits; check `STATUS[3]` overflow sticky; copy the released output
  frames into the latency FIFO and pop 240 frames to the caller. Two
  input/output slot pairs alternate (double buffering, single in-flight
  transfer under the server mutex).
- **Streaming model / latency**: per the `hw-dsp-spec` fixed-point model
  (`audio_dsp_top`), the core processes its first STFT frame after 128 input
  frames, discards three priming hops and starts releasing 128-frame output
  hops once 512 input frames have been accepted:
  `OutputFramesAvailable(N) = 128 * max(0, floor(N/128) - 3)`. Chunks 0 and 1
  (240/480 input frames) are therefore **MM2S-only** (no output beats); later
  chunks arm S2MM for the exact newly released count (128 or 256 frames = 512
  or 1024 bytes) before starting MM2S. The device's 512-frame zero FIFO maps
  that hop-granular stream to exactly 240 output frames per input chunk with
  `out[f] = proc(in[f-512])`, matching the Go STFT + latency-FIFO path
  (no pre-roll is needed; the FIFO holds the initial zeros). `TestOutputFramesAvailable`
  and `TestLatencyAlignment512` verify the formula and the end-to-end
  alignment against a fake register/DMA bus.
- Noise learn: `StartNoiseLearn` sets `CTRL[5]`; hardware accumulates one
  frame per STFT frame (128 input frames) and auto-clears after 375 frames
  (48000 samples ≈ 1 s). Daemon polls `NOISE_LEARN_PROGRESS` (`0x0018`) and
  `STATUS[1]` noise_ready.
- Spectrum: `ReadSpectrum` polls `SPECTRUM_SEQ` (`0x001C`) at 20 Hz
  (daemon's existing `sendSpectrumLocked` tick) and reads the 512 × 32-bit
  bins at `0x3000..0x37FF` only when the sequence advanced; values clamp to
  `uint16` to match the ZAS1 SPECTRUM payload. The 512-word read is accepted
  only when `SPECTRUM_SEQ` is unchanged before and after it (contract §6.4):
  a snapshot swap during the read restarts the scan (up to 4 attempts) and a
  still-changing snapshot returns an error without faulting the device.
- Faults: any DMA timeout/error, DSP overflow status or status error call
  `fault()`, which clears `Ready()` (⇒ `FlagHWReady` and `FlagHWActive` drop).
  A spectrum read error is telemetry-only and never faults the device.
- Concurrency: `Device` serializes all register/DMA state with its own mutex
  in addition to the server mutex; `Device` is safe if another goroutine later
  polls status/spectrum.

## 4. Daemon integration (`internal/board`, `cmd/audio-noded`)

Flags (also accepted in `config.json` as `dsp_hw`, `hw_dsp_base`,
`hw_dma_base`, `hw_dma_dev`; CLI wins):

| Flag | Default | Meaning |
|---|---|---|
| `--dsp-hw` | `auto` | `auto`: probe once at startup (`/dev/audio_dma` mmap + `/dev/mem` maps of `audio_dsp` and `axi_dma`); `off`: never probe or use hardware. |
| `--hw-dsp-base` | `0x40010000` | `audio_dsp_top` AXI4-Lite base. |
| `--hw-dma-base` | `0x40020000` | AXI DMA register base. |
| `--hw-dma-dev` | `/dev/audio_dma` | Coherent DMA buffer char device. |

Daemon rules:

- Probe at startup (logged truthfully as `HW DSP ready` / `HW DSP unavailable`
  / `HW DSP not ready`); `FlagHWReady` reflects probe health, independent of
  the CONFIG flag.
- CONFIG with `HWAccel`: when streaming, the daemon begins/updates the
  hardware session (`BeginSession` on a fresh session or switch-on;
  `ApplyConfig` on updates). If the device was faulted it gets one `Reprobe()`.
  A retransmitted CONFIG (same session, `seq` and payload as the last request
  answered) replays the cached ACK without touching the DSP or the hardware
  registers, so a retried `noise_learn=1` request does not restart learning.
- Streaming: each accepted 240-frame input block goes through hardware when
  active; output is sent with the same sequence/timing as the CPU path.
  `inputFrames`/`outputFrames`, reorder/loss accounting, ASR tap windowing and
  LED state are shared with the CPU path. LED2 ("processing") already lights
  for enabled EQ/vocal/(denoise with profile), so it covers the hardware path.
  `audio_ctrl` at `0x40000000` (ID/VERSION/LEDS) is unchanged.
- **Fallback** (probe failure, `BeginSession`/`ApplyConfig` error, DMA timeout,
  DMA error, `STATUS[3]` overflow, status error, or the client clearing
  `HWAccel`): `fallbackToCPULocked` logs the reason, clears
  `hwActive` (and `FlagHWActive`; `FlagHWReady` clears too when the device
  faulted), resets the CPU chain (STFT/vocal/denoise smoothing/spectrum,
  512-frame latency FIFO re-prefilled), and the failing block is processed by
  the CPU path immediately — playback is never blocked and output blocks keep
  being sent. A noise profile learned on hardware is not readable by the CPU
  denoiser; if denoise was active, CPU noise learning restarts automatically
  (375 frames ≈ 1 s) and `noise_ready` re-asserts when done.
- `CmdResetDSP`: resets hardware streaming state via `BeginSession` (soft
  reset clears the hardware noise profile; denoise learning restarts if it was
  active/ready). Retransmitted RESET_DSP commands arriving before the next
  audio block is processed (same burst, new `seq`) only re-ACK; the reset is
  applied once per burst.
- Spectrum telemetry errors: when `ReadSpectrum` fails, the daemon still sends
  a SPECTRUM packet for that tick using the CPU analyzer bins (fed by the
  hardware output) and keeps audio on the hardware path.
- `CmdStop`/stream timeout: leaves the hardware session (next session soft
  resets); clears `FlagHWActive`.

### ASR tap

The hardware ASR-tap context (`CTRL[6]`, `CAPABILITIES[0]`) is optional and is
not used by the daemon:

- `ASRVocalSource && VocalEnabled`: the ASR tap is fed from the main hardware
  output (mono mix of post-EQ output; the CPU path uses pre-EQ).
- `ASRVocalSource && !VocalEnabled` (edge case): the existing **CPU**
  STFT + vocal + denoise path (`asrStft`/`asrVocal`/`asrDenoise`) still runs
  for the ASR tap without touching playback output. Denoise on this auxiliary
  path applies only when `asrDenoise` has a profile (the CPU profile exists
  when learning happened on CPU; a profile learned in hardware is not exposed).
- `ASRVocalSource == false`: the ASR tap uses the raw input as before.

## 5. Tests

Offline only (no real `/dev/mem`, `/dev/audio_dma`):

- `internal/hwdsp/device_test.go`: fake AXI4-Lite register bus + fake AXI DMA
  engine + in-memory coherent buffer emulating the `hw-dsp-spec` streaming
  model (hop-granular output availability, 512-frame latency, 375-frame
  learning). Covers probe ID/VERSION mismatch and `Reprobe`, config/CTRL/
  strength/coef mapping, `OutputFramesAvailable`, 512-frame latency alignment,
  DMA timeout / DMA error / overflow status faults and recovery, noise
  learning progress/status, spectrum sequence polling/caching, Q5.23 scaling.
- `internal/board/hw_test.go`: fake `hwdsp.Backend` in the server tests.
  Covers probe unavailable (CPU kept), HW active bypass latency + status
  flags, config mapping and noise learn, mid-session fallback on process /
  status / begin-session error, HW off/on toggle, hardware spectrum telemetry,
  and the `ASRVocalSource && !VocalEnabled` CPU vocal path with HW active.
- `internal/protocol`: HW flag round-trips, legacy config decode, unknown flag
  rejection, status HW bits.

Commands:

```bash
go test ./internal/protocol ./internal/asr ./internal/board ./internal/local ./internal/hwdsp
go test ./internal/... ./cmd/audio-noded
go build ./cmd/audio-noded
gofmt -l .
```

## 6. Assumptions needing a real-board check

1. **AXI DMA stream semantics**: the daemon follows the `hw-dsp-spec` model
   (`OutputFramesAvailable`, 128-frame hop releases starting at 512 input
   frames, 375-frame noise learn). It assumes the PL implementation (HLS IP)
   accepts input chunks while buffering/releasing output hops with the same
   accounting, and that `STATUS[3]` sticky overflow is set on any stream error.
   If the PL implementation emits at different granularity, adjust
   `OutputFramesAvailable` in `internal/hwdsp/regs.go` and verify on hardware.
2. **Connectivity**: `/dev/mem` mapping of `0x40010000` and `0x40020000` and
   `S_AXI_HP0` DMA to DDR (32-bit address space, `dma_alloc_coherent`
   physical address < 4 GB).
3. **Cache coherency**: coherent buffer is mapped non-cached via
   `dma_mmap_coherent`; no explicit cache maintenance in the daemon (correct
   for Zynq-7000 `dma_alloc_coherent`).
4. **Fixed-point Q format** of `BIQUAD_COEF` (Q5.23, 28-bit payload
   sign-extended, `1.0 = 1<<23`) and `DENOISE_STRENGTH` (Q15) matches the
   current `hw-dsp-spec` model; re-check if the spec/PL implementation changes
   them.
5. **DMA timing**: 20 ms done timeout per 240-frame (5 ms audio) chunk; TX/RX
   underrun/overflow is expected to be reported through `STATUS[3]` sticky
   (triggers fallback).
6. **Machine module/udev**: `/dev/audio_dma` node creation requires
   devtmpfs/udev (systemd image) and autoload of `audio_dma`.
