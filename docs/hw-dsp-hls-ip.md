# HLS IP wrapper (`audio_dsp_top`) — top-level contract, HLS flow, BD integration

Vitis HLS implementation of the hardware DSP accelerator defined by
`specs/001-audio-studio/contracts/hw-dsp.md` (v1.0, final) and
`docs/hw-dsp.md`. The contract (registers, stream semantics, fixed-point
results) is unchanged.

The PL block is a **Vitis HLS C++ DSP core** (`audio_dsp_core`, sources in
`hardware/hls/`) wrapped by a **thin SystemVerilog contract wrapper**
(`audio_dsp_top`, `hardware/rtl/hw_dsp/audio_dsp_top.sv`). The wrapper owns the
exact AXI4-Lite register map, the double-buffered SPECTRUM read window, stream
gating / `tlast` framing, soft-reset/learning control sequencing and core
invocation scheduling. All DSP arithmetic (STFT/Hann, FFT, vocal, noise learn /
denoise, biquad, ISTFT/OLA, S16 clamp, 1024-pt spectrum) is in the HLS C++ core.

## 1. Files

| Path | Purpose |
|---|---|
| `hardware/rtl/hw_dsp/audio_dsp_top.sv` | Contract wrapper (top module `audio_dsp_top`) |
| `hardware/rtl/hw_dsp/hls_config.cfg` | Vitis HLS config for `audio_dsp_core` + csim TB + IP export |
| `hardware/rtl/hw_dsp/build_hls.ps1` | Reproducible csim / csynth / export-IP runner |
| `hardware/rtl/hw_dsp/audio_dsp_ip.tcl` | Vivado integration procs (`audio_dsp_add_sources`, ...) |
| `hardware/hls/audio_dsp_core.cpp/.h` | HLS C++ DSP core (owner: `hw-dsp-hls`) |
| `hardware/hls/tb/tb_hwdsp_csim.cpp` | Golden-vector C simulation test bench |
| `hardware/sim/tb_audio_dsp_wrap.sv` | Wrapper protocol test bench (behavioural core model) |
| `scripts/sim-hw-dsp-wrap.ps1` | XSim runner for the wrapper protocol gate |

## 2. Top-level ports and interfaces

`audio_dsp_top` (single clock `s_axi_aclk` = FCLK0 100 MHz, active-low reset
`s_axi_aresetn`):

- AXI4-Lite slave `s_axi_*` (32-bit data, 16-bit byte address, 64 KB decode):
  `awaddr/awprot/awvalid/awready`, `wdata/wstrb/wvalid/wready`,
  `bresp/bvalid/bready`, `araddr/arprot/arvalid/arready`,
  `rdata/rresp/rvalid/rready`. Base `0x4001_0000` (assigned in BD).
- AXI4-Stream slave `s_axis_*`: `tdata[31:0]`, `tvalid`, `tready`, `tlast`
  (`s_axis_tlast` ignored). Packing `{R[15:0], L[15:0]}` S16.
- AXI4-Stream master `m_axis_*`: `tdata[31:0]`, `tvalid`, `tready`, `tlast`
  (`m_axis_tlast` = 1 on every 128th emitted frame, i.e. the last frame of each
  output hop).
- No optional ASR tap (`CAPABILITIES[0]=0`, `STATUS[5]=0`, `CTRL[6]` ignored /
  reads 0). Optional IRQ is not implemented (driver polls).

Vivado interface metadata is carried by `X_INTERFACE_INFO` /
`X_INTERFACE_PARAMETER` port attributes on `audio_dsp_top`:

- `s_axi_aclk`: clock, `ASSOCIATED_BUSIF s_axi:s_axis:m_axis`,
  `ASSOCIATED_RESET s_axi_aresetn`, `FREQ_HZ 100000000`.
- `s_axi_aresetn`: reset, `POLARITY ACTIVE_LOW`.
- `s_axi`: `xilinx.com:interface:aximm:1.0`, `PROTOCOL AXI4LITE`, `DATA_WIDTH 32`,
  `ADDR_WIDTH 16`, `HAS_WSTRB 1`, `HAS_BRESP 1`, `HAS_RRESP 1`.
- `s_axis` / `m_axis`: `xilinx.com:interface:axis:1.0`, 4 bytes, `HAS_TLAST 1`,
  `HAS_TREADY 1`, no TKEEP/TSTRB.

Verified: a Vivado BD `create_bd_cell -type module -reference audio_dsp_top`
infers exactly three bus interfaces `s_axi`, `s_axis`, `m_axis`
(`aximm_rtl` / `axis_rtl`), and XSim `xelab audio_dsp_top` with the exported
core RTL elaborates cleanly.

`audio_dsp_top` instantiates the HLS-generated module `audio_dsp_core`
(`ap_ctrl_hs`, one call per STFT hop or control-only call). Core interface
(`hardware/hls/audio_dsp_core.h`): streams `s_axis`/`m_axis`/`m_spec` (m_spec
is 16-bit AXIS, 512 bins per snapshot), config `cfg_ctrl[4:0]`,
`cfg_noise_learn`, `cfg_strength[15:0]`, `cfg_coef_s0..s5[159:0]`,
`cfg_soft_reset`, `cfg_hop_valid`, status `stat_noise_ready`,
`stat_noise_learning`, `stat_learn_progress[8:0]`, `stat_spectrum_seq[31:0]`,
`stat_error_sticky`.

## 3. AXI4-Lite register map (exact contract §4)

32-bit registers at byte offsets. Unmapped reads return 0, writes are ignored,
responses are always OKAY. Writes commit atomically once both AW and W have been
accepted (either order), with WSTRB merged byte-wise; reads have no side effects.

| Offset | Name | Access | Reset | Notes |
|---|---|---|---|---|
| `0x0000` | ID | RO | `0x48574453` | "HWDS" |
| `0x0004` | VERSION | RO | `0x00010000` | v1.0 |
| `0x0008` | CTRL | RW | `0x00000000` | bits below; bit6 ignored/reads 0; bit7 W1P reads 0 |
| `0x000C` | STATUS | RO | `0x00000000` | bit0 stream_active, bit1 noise_ready, bit2 noise_learning, bit3 error_sticky, bit4 input_ready (= live `s_axis_tready`), bit5 asr_tap_ready=0, [15:6]=0, [31:16] debug=0 |
| `0x0010` | DENOISE_STRENGTH | RW | `0` | unsigned Q15; merged value clamped to `0..32768` |
| `0x0014` | BLOCK_FRAMES | RW | `240` | informational; merged value clamped to `1..240` |
| `0x0018` | NOISE_LEARN_PROGRESS | RO | `0` | 0..375; holds 375 after completion; frozen on abort; cleared by new learning start / soft reset |
| `0x001C` | SPECTRUM_SEQ | RO | `0` | increments atomically with spectrum bank swap; cleared by soft reset |
| `0x0020..0x0097` | BIQUAD_COEF | RW | identity | 6 stages x 5 coefs `b0,b1,b2,a1,a2`, word `s*5+c` at `0x0020+(s*5+c)*4`; signed 28-bit Q5.23 in bits `[27:0]`, read sign-extended to 32 bits |
| `0x0098` | CAPABILITIES | RO | `0` | ASR tap not implemented |
| `0x009C` | reserved | RO | `0` | reads 0 |
| `0x3000..0x37FF` | SPECTRUM | RO | `0` | 512 x `{16'b0, magnitude[k]}`, double-buffered coherent window |

CTRL bits: `[0]` enable, `[1]` vocal_enable, `[2]` denoise_enable,
`[3]` spectrum_enable, `[4]` biquad_enable, `[5]` noise_learn_enable,
`[6]` asr_tap_enable (ignored), `[7]` soft_reset (W1P).

### CTRL semantics implemented by the wrapper

- **CTRL[5] noise learning**: level-driven to the core; the core detects
  0->1 (start: clears profile/accumulators, progress=0, `noise_learning=1`) and
  1->0 (abort: profile cleared, `noise_ready=0`, progress frozen at accumulated
  count). A 1->1 rewrite changes nothing (no pulse, no new edge, progress
  continues). Hardware auto-clears CTRL[5] after completion (375 frames, core
  reports progress=375 and `noise_learning=0`), before the next core call.
- **CTRL[7] soft reset**: W1P, reads 0. Clears streaming state, input hop
  buffer, output framing counter, spectrum banks/`SPECTRUM_SEQ`, noise
  profile/learning/progress, biquad states (coefficients kept), error sticky,
  and clears CTRL[5]. Preserves CTRL[0..4,6] (bit6 ignored), DENOISE_STRENGTH,
  BLOCK_FRAMES, BIQUAD_COEF. Other bits in the same write are applied after
  the reset (e.g. `CTRL = 0x80 | 0x1F` leaves CTRL=0x1F).
- **Reset identity coefficient**: `b0 = 1.0 = 1<<23`, i.e. 28-bit payload
  `28'h0800000`, read back sign-extended as `32'h00800000` (all other coefs 0).
  This matches `tools/hwdspmodel.IdentityStages()` and the software driver
  (`FloatToCoef(1)`). Note: the contract table's reset cell prints
  `b0=0x00080000`, which is 2^19 (a typo for Q5.23 1.0 = 2^23); the model and
  vectors use 2^23.

## 4. AXI4-Stream and core scheduling

- One beat = one stereo frame, `{R[15:0], L[15:0]}`; standard
  `tvalid`/`tready` handshake; no `tkeep`; `s_axis_tlast` ignored.
- **Input hop buffer** (128 x 32-bit) in the wrapper: `s_axis_tready` is high
  while `CTRL[0]=1`, not in soft-reset drain, and the buffer is not full
  (128-frame backpressure). A core hop call is launched only when a full
  128-frame hop is buffered, then fed from the buffer. This keeps AXI-Lite
  control/config responsive (a call never blocks waiting on a partial hop)
  and makes config changes take effect at the next hop boundary.
- **Output**: `m_axis_tlast` is generated by the wrapper from a 128-frame
  output beat counter (`m_axis_tlast = (out_beat_cnt == 127)`), independent of
  the core's own `tlast`. `m_axis_tvalid`/`tdata`/`tlast` stay stable until
  handshake. Output latency / release matches contract:
  `O(N) = 128 * max(0, floor(N/128) - 3)` (first output hop after 512 input
  frames; 512-frame latency, content-aligned).
- **`CTRL[0]=0` (disable)**: `s_axis_tready=0`, `m_axis_tvalid=0`, state
  retained; an in-flight hop completes/holds until re-enabled (output is gated
  until enabled).
- **Core calls**: `ap_ctrl_hs` one call per hop (`cfg_hop_valid=1` with
  `cfg_ctrl[0]=1`) or control-only calls (`cfg_hop_valid=0`) after CTRL writes
  and soft resets. Config inputs are captured by the core at call start
  (hop boundary); the wrapper defers a launch by one cycle on any register
  write so the sampled config is stable.
- **Core input regslice (`s_axis` skid buffer)**: the exported HLS core's
  AXI-Stream input regslice raises `s_axis_TREADY` even while the kernel is
  idle (its 2-deep skid buffer is not full). The wrapper therefore drives
  `s_axis_TVALID` only while a hop call is in `CS_RUN`
  (`core_state == CS_RUN && launch_hop && hop_in_fill && (discard || !fifo_empty)`),
  caps each hop call at exactly 128 boundary beats (`hop_beat_cnt`), and never
  launches a hop call while `CTRL[0]=0`. Otherwise beats (or zero frames from
  a soft-reset drain) would be swallowed into the core's skid buffer without a
  matching FIFO pop, duplicating/misaligning the first frame of a hop.
- **Soft reset during a call / disabled state**: `soft_reset_req` gates
  `s_axis_tready=0` and `m_axis_tvalid=0` immediately, clears the input hop
  buffer, and drains any in-flight core call (feeds zero frames to `s_axis`
  only up to the 128-beat cap so nothing stays in the core skid buffer;
  accepts/discards `m_axis`/`m_spec`) before issuing the core reset call.
  When no hop call is in flight (idle/control call/reset call) `s_axis_TVALID`
  is 0, so a soft reset never prefetches zeros into the core. Two consecutive
  soft resets are equivalent to one.

## 5. SPECTRUM double buffer and scan coherence

- The core emits 512 x 16-bit bins on `m_spec` when a snapshot completes; the
  wrapper writes them into the bank opposite the published read bank.
- A **512-word scan** (word 0 read starts a scan; word 511 ends it; an idle
  timeout of 65535 cycles ends an abandoned scan) latches `scan_bank` and
  `scan_valid`; every word read during the scan comes from that bank.
- If a snapshot completes during an active scan, its last beat completes the
  write bank, then the swap is **deferred** (`swap_pending`; further `m_spec`
  beats are backpressured) until the scan ends (word 511 or timeout). At that
  instant the read bank flips and `SPECTRUM_SEQ` increments in the same clock
  edge (atomic publish). Thus a scan that overlaps a swap still returns one
  coherent snapshot and `SPECTRUM_SEQ` changes only after the scan completes.
- If no scan is active, completion publishes immediately (bank flip +
  `SPECTRUM_SEQ+1` same edge). `SPECTRUM` reads are pure reads (no side
  effects); before the first snapshot all bins read 0; after soft reset banks
  and `SPECTRUM_SEQ` are cleared.

## 6. HLS build flow (reproducible)

Environment: Vitis 2026.2 (`F:\AMDDesignTools\2026.2\Vitis`); the script sets
`XILINX_VITIS`, `XILINX_HLS`, `RDI_PLATFORM=win64` and PATH itself.

```powershell
# from the repository root
pwsh -NoProfile -File hardware/rtl/hw_dsp/build_hls.ps1 -Flow csim    # C simulation (golden vectors)
pwsh -NoProfile -File hardware/rtl/hw_dsp/build_hls.ps1 -Flow csynth  # C synthesis + export IP
pwsh -NoProfile -File hardware/rtl/hw_dsp/build_hls.ps1 -Flow all
```

- csim runs `vitis-run --mode hls --config hls_config.cfg --work_dir <abs> --csim`
  from a temporary `subst` drive mapping of the repo root (works around a
  Vitis 2026.2 Windows csim make failure on deep drive paths:
  `/dev/null:1: missing separator`). Drive letter is released afterwards.
- csynth runs `v++ --compile --mode hls --config hls_config.cfg --work_dir <abs>`;
  `hls_config.cfg` sets `package.output.format=ip`, so the export is produced
  by the same command.
- Outputs (gitignored, under `build/hls/audio_dsp_core/`):
  - `hls/syn/report/csynth.rpt`, `csynth.xml` — estimates/loops
  - `hls/impl/ip/component.xml`, `hls/impl/ip/hdl/verilog/*.v` — exported HLS IP
    (VLNV `xilinx.com:hls:audio_dsp_core:1.0`, interfaces `s_axis`, `m_axis`,
    `m_spec`, `ap_clk`, `ap_rst_n`, `ap_ctrl`)
  - `audio_dsp_core.zip` — IP archive (same tree)
  - `logs/csim.log`, `logs/csynth.log`
- Overrides: `-VitisDir <path>`, `-WorkDir <dir>`.

## 7. Measured results (Vitis HLS 2026.2, xc7z020clg400-2, 10 ns clock)

### 7.1 C simulation (`-Flow csim`)

`HWDSP_CSIM_RESULT PASS (9/9 passed)` — all 8 golden vectors bit-exact
(`silence`, `bypass`, `vocal_mix`, `vocal_colocated`, `biquad_chain`,
`spectrum`, `noise_learn_denoise`, `stream_chunks`) plus
`control_reset_enable0`. Log: `build/hls/audio_dsp_core/logs/csim.log`.

### 7.2 C synthesis + export IP (`-Flow csynth`)

Exported IP: `build/hls/audio_dsp_core/hls/impl/ip` (VLNV
`xilinx.com:hls:audio_dsp_core:1.0`) and
`build/hls/audio_dsp_core/audio_dsp_core.zip`.

`audio_dsp_core` core estimates (from `hls/syn/report/csynth.rpt`; wrapper adds
~1-2k LUT, 1-2 BRAM18 for the input hop buffer and spectrum banks):

| Resource | `audio_dsp_core` | Share of xc7z020 (53,200 LUT / 106,400 FF / 220 DSP / 140 BRAM36) |
|---|---|---|
| LUT | 48,891 | ~91.9% |
| FF | 40,960 | ~38.5% |
| DSP48 | 68 | ~30.9% |
| BRAM | 42 (BRAM18 units) | 21 BRAM36 = ~15% |
| Estimated Fmax | 137.16 MHz (HLS timing model, 7.29 ns) | 100 MHz target met in HLS estimate |

Per-module (from the same report): `vocal_process` ~14.5k LUT / 12.2k FF
(inlined 48-bit divider), `denoise_apply_frame` ~14.5k LUT / 12.2k FF (same
divider + isqrt), `fft_fixed_512` 2 BRAM / 4 DSP per call, biquad 16 DSP,
`reset_state` serial loops.

**Open risk — core latency / real-time throughput**: the HLS core's current
loop structure makes `csynth.rpt` report very large latencies:
- `fft_fixed_512_s`: 24,769,648 cycles per 512-pt FFT (non-pipelined nested
  `start` loops; 4 per hop ⇒ ~99M cycles/hop),
- `vocal_process`: 579 cycles (pipeline, good),
- `denoise_apply_frame`: 1,101 cycles (pipeline, good),
- `spectrum_compute`: 94,376,615 cycles per snapshot,
- top-level static `Latency`: 12,179,296,354 cycles (dominated by the
  non-pipelined output loop that contains a conditional `spectrum_compute`
  call, and by the FFT loop nests).

The per-hop real-time budget at 100 MHz / 48 kHz is 266,667 cycles (2.667 ms).
The 4 x 512-pt FFTs alone are estimated at ~99M cycles/hop (~0.99 s/hop), so the
current core is **not real-time** and is also too large for a comfortable
zc7z020 fit (91.9% LUT before the wrapper/BD). Bit-exact csim is correct; the
core needs HLS loop restructuring/optimization (e.g. flattening/pipelining the
FFT loops, sharing/replacing the divider) before BD place & route and board
use. This is a core (`hardware/hls/`) issue; the wrapper/export flow is
complete and independent of it.

## 8. Vivado BD integration

```tcl
# in hardware/bd/rebuild.tcl after create_project (or source from your flow):
source [file join $repo hardware rtl hw_dsp audio_dsp_ip.tcl]
audio_dsp_add_sources

# ... inside the root design:
set audio_dsp [create_bd_cell -type module -reference audio_dsp_top audio_dsp]
# interfaces inferred from X_INTERFACE_* attributes:
#   audio_dsp/s_axi    -> AXI4-Lite (M_AXI_GP0 interconnect), assign 0x40010000 / 64 KB
#   audio_dsp/s_axis   -> AXI DMA M_AXIS_MM2S
#   audio_dsp/m_axis   -> AXI DMA S_AXIS_S2MM
#   audio_dsp/s_axi_aclk    <- FCLK0 100 MHz (same as DMA/interconnect)
#   audio_dsp/s_axi_aresetn <- proc_sys_reset peripheral_aresetn (active low)
```

`audio_dsp_add_sources` adds `hardware/rtl/hw_dsp/audio_dsp_top.sv` and the
HLS-exported core Verilog (`build/hls/audio_dsp_core/hls/impl/ip/hdl/verilog/*.v`
plus its `.vh` include files) to the project sources. If the BD instead wants the raw HLS core IP cell
(`xilinx.com:hls:audio_dsp_core:1.0`), call `audio_dsp_add_ip_repo` to add the
exported IP directory to `ip_repo_paths` (do not use both at once — the module
name `audio_dsp_core` would be duplicated).

Address/clock/DMA/HP0 wiring follows contract §6 and §11 (owned by
`hw-dsp-hls-bd`). After PL changes rebuild XSA → SDT → machine config → image
(`zynq-edf-board-flow` stages 1-5).

## 9. Protocol tests (`scripts/sim-hw-dsp-wrap.ps1`)

`hardware/sim/tb_audio_dsp_wrap.sv` instantiates the real `audio_dsp_top` with a
behavioural `audio_dsp_core` protocol model and checks (XSim, `TEST_PASS`):

- reset values of ID/VERSION/CTRL/STATUS/STRENGTH/BLOCK/PROGRESS/SEQ/COEF/
  CAPABILITIES/reserved/SPECTRUM; unmapped reads 0, writes ignored, OKAY
  responses; RO write protection.
- WSTRB merge (byte-wise), clamp rules, signed 28-bit coef sign-extension.
- AW-first / W-first ordering: write only commits once both AW and W present
  (register unchanged before the second arrives); atomic commit.
- Read idempotency (no side effects on STATUS/SPECTRUM/SEQ).
- CTRL[7] W1P reads 0, same-write bits applied, config preserved; CTRL[6]
  ignored (CAPABILITIES=0).
- Streaming echo for 11 hops: `O(N)`, `tlast` on each 128-frame boundary,
  TVALID/TDATA/TLAST stability under m_axis backpressure, enable gating.
- Config write during a hop does not affect the in-flight hop (core snapshot
  at call start), next hop sees the new value.
- CTRL[5]: write-through 0->1, 1->1 rewrite produces no new core edge / no
  restart, abort freezes progress, completion auto-clears CTRL[5] (progress
  375, STATUS ready/learning bits), new session restarts at 0.
- SPECTRUM: 512-word scan remains coherent (all words from snapshot 1) while
  snapshot 2 completes mid-scan; SPECTRUM_SEQ stays 1 until scan end then
  atomically becomes 2; next scan reads snapshot 2.
- Soft reset with partial input hop buffer clears the buffer and state; two
  consecutive soft resets equal one (config preserved, state cleared);
  soft reset while a hop is blocked on output backpressure drops tvalid,
  drains/discards the held output without leaking a frame, and resumes
  cleanly.
- Core input regslice/skid semantics (2-deep skid FIFO, `s_axis_TREADY` high
  while the core is idle): idle cycles with partial FIFO data do not swallow
  or duplicate frames; soft reset in idle with partial data (and in-flight
  with full FIFO) prefetches no zeros into the core; soft reset mid-hop during
  `C_READ` feeds zeros to complete the call, discards its output, leaves the
  skid empty, and the next stream is frame-exact.
- STATUS.error_sticky sticks across control calls and clears only on soft
  reset.

Run:

```powershell
$env:AUDIO_VIVADO_BIN = 'F:\AMDDesignTools\2026.2\Vivado\bin\vivado.bat'  # or put Vivado bin on PATH
pwsh -NoProfile -File scripts/sim-hw-dsp-wrap.ps1
```

## 10. Verification scope / not run here

- Run here: HLS csim (9/9 PASS), HLS csynth + export IP, xvlog/xelab
  (`audio_dsp_top` + exported real core RTL), Vivado BD interface-inference
  probe for `create_bd_cell -type module -reference audio_dsp_top` (found
  `s_axi`/`s_axis`/`m_axis`), wrapper protocol XSim (`TEST_PASS`).
- Not run here (owned downstream): full BD build / Vivado synthesis-impl /
  timing (WNS)/bitstream / XSA (`hw-dsp-hls-bd`), RTL simulation against golden
  vectors with the real core (`hw-dsp-hls-verify`), board bring-up, and HLS
  core throughput/area optimization (see §7.2 risk).
- Skills consulted: `skill://zynq-edf-board-flow`, `skill://ax7z020`,
  `skill://hls-architect`, `skill://hls-pipeline`, `skill://hls-array-to-stream`,
  `skill://hls-synthesizable`, `skill://hls-run-flow`, `skill://hls-synth-report`,
  `skill://hls-impl-report`, `skill://hls-ii-diagnose`.
