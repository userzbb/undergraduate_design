# Hardware DSP accelerator — Vitis HLS C++ core (`audio_dsp_core`)

Normative contract: [`specs/001-audio-studio/contracts/hw-dsp.md`](../specs/001-audio-studio/contracts/hw-dsp.md)
(v1.0); fixed-point reference: [`tools/hwdspmodel`](../tools/hwdspmodel);
golden vectors: [`hardware/sim/hwdsp/vectors/`](../hardware/sim/hwdsp/vectors/).

This document covers the **HLS C++ algorithm core** (owner `hw-dsp-hls`):
source, port/interface contract for the wrapper/IP owner (`hw-dsp-hls-ip`),
numeric/scheduling semantics, csim evidence and csynth results. The AXI4-Lite
register file, AXI4-Stream adapters/FIFOs, `audio_dsp_top` top-level ports and
the exported IP packaging belong to `hw-dsp-hls-ip`; the block design and
Vivado gates belong to `hw-dsp-hls-bd`. No old hand-written SV implementation
or old SV data formats are reused.

## Files

| Path | Contents |
|---|---|
| `hardware/hls/audio_dsp_core.h` | Public interface header: port list, packing, invocation/status contract |
| `hardware/hls/audio_dsp_core.cpp` | Synthesizable HLS C++ implementation of the full DSP chain |
| `hardware/hls/hwdsp_tables.h` | Generated ROM tables (Hann 512/1024, twiddle half-circle, vocal weight/floor) |
| `hardware/hls/scripts/gen_tables.py` | Regenerates `hwdsp_tables.h` from `tools/hwdspmodel/tables.go` |
| `hardware/hls/tb/tb_hwdsp_csim.cpp` | C-simulation testbench: 8 golden vectors + control-path tests |
| `hardware/hls/hls_config.cfg` | Vitis HLS config (`part=xc7z020clg400-2`, `clock=10`, top `audio_dsp_core`) |
| `hardware/hls/scripts/run_csim.ps1` | Reproducible csim entry (`vitis-run --mode hls ... --csim`) |
| `hardware/hls/scripts/run_csynth.ps1` | Reproducible csynth entry (`v++ --compile --mode hls ...`) |

Build outputs go under `build/hls/` (gitignored):
`core_work/hls/csim/build/csim.exe`, `core_syn/hls/syn/report/csynth.rpt`,
`core_syn/audio_dsp_core.zip` (HLS-generated IP catalog archive).

## Interface of `audio_dsp_core` (for `hw-dsp-hls-ip`)

Top function: `audio_dsp_core`, `ap_ctrl_hs` (`ap_start/ap_done/ap_ready/ap_idle`),
`ap_clk` (100 MHz), `ap_rst_n` (active low, synchronous per HLS-generated IP).
HLS interface attributes emitted by csynth: `axis` on `s_axis`, `m_axis`,
`m_spec`; `ap_none` on all config/status ports.

| Port | Dir | Width | Meaning |
|---|---|---|---|
| `s_axis` | in | AXIS 32 | Stereo frames: `tdata[15:0]=L S16`, `tdata[31:16]=R S16`; `tlast` ignored; `tkeep/tstrb` ignored (tie `0xF`) |
| `m_axis` | out | AXIS 32 | Stereo frames, same packing; `tlast=1` on the 128th frame of every emitted hop; `tkeep/tstrb=0xF` |
| `m_spec` | out | AXIS 16 | Spectrum snapshot: 512 beats (`k=0..511`), `tlast=1` on beat 511; emitted only when a snapshot completes |
| `cfg_ctrl[4:0]` | in | 5 | `[0]` enable, `[1]` vocal, `[2]` denoise, `[3]` spectrum, `[4]` biquad |
| `cfg_noise_learn` | in | 1 | CTRL[5] level; edge-detected inside core (see below) |
| `cfg_strength[15:0]` | in | 16 | DENOISE_STRENGTH Q15 (clamped to 0..32768 inside core) |
| `cfg_coef_s0..s5[159:0]` | in | 6×160 | Per-stage BIQUAD_COEF: `bits[31:0]=b0`, `[63:32]=b1`, `[95:64]=b2`, `[127:96]=a1`, `[159:128]=a2`; low 28 bits of each 32-bit word are interpreted as signed Q5.23 |
| `cfg_soft_reset` | in | 1 | Soft reset (CTRL[7] W1P); sampled at invocation start |
| `cfg_hop_valid` | in | 1 | 1 = wrapper has a full 128-frame hop ready: consume 128 frames from `s_axis` and process one STFT hop; 0 = control/config-only invocation (no stream I/O) |
| `stat_noise_ready` | out | 1 | STATUS[1] |
| `stat_noise_learning` | out | 1 | STATUS[2]; effective CTRL[5] state (1 while learning) |
| `stat_learn_progress[8:0]` | out | 9 | NOISE_LEARN_PROGRESS (0..375) |
| `stat_spectrum_seq[31:0]` | out | 32 | SPECTRUM_SEQ; increments only after all 512 `m_spec` beats of a snapshot are accepted |
| `stat_error_sticky` | out | 1 | STATUS[3] sticky saturation flag (OR of internal `sat24/sat26/satI32` clamps); cleared by soft reset; all golden vectors run with 0 |

### Invocation model (`ap_ctrl_hs`, one call per hop)

Each call of `audio_dsp_core` snapshots `cfg_ctrl`, `cfg_noise_learn`,
`cfg_strength`, `cfg_soft_reset`, `cfg_hop_valid` and all six `cfg_coef_s*`
ports at function entry; inside the call only the snapshot is used.

1. `cfg_soft_reset=1`: clear all state (`reset_state()`), apply CTRL[5] edge
   with old learning bit 0, publish status, return **without** stream I/O.
2. `cfg_hop_valid=0` (or `cfg_ctrl[0]=0`): apply config/CTRL[5] edge, publish
   status, return without stream I/O. Used by the wrapper to latch CTRL[5]
   start/abort and make `STATUS`/`CTRL[5]` visible before data arrives.
3. `cfg_hop_valid=1 && cfg_ctrl[0]=1`: read exactly 128 frames from `s_axis`
   (blocking AXI4-Stream reads), run one STFT hop, write 0 frames (hops 1..3
   after reset) or exactly 128 frames to `m_axis` (tlast on frame 127), and if
   the 2400-output-frame spectrum tick fired with `cfg_ctrl[3]=1`, write 512
   spectrum bins to `m_spec` (tlast on beat 511) and increment
   `stat_spectrum_seq` after the last beat is accepted.

The wrapper should drive an `ap_ctrl_hs` handshake per call: assert
`ap_start` when `ap_ready` is high (hold until `ap_ready`/start accepted),
wait for `ap_done`, then re-arm. The core's `s_axis_tready` is only asserted
while it is reading the 128 input frames of a hop; `m_axis_tvalid`/`m_spec_tvalid`
are held until accepted. Because the core blocks on stream backpressure, the
wrapper should decouple both streams with FIFOs (contract §3.5 recommends an
input ring buffer of ≥128 frames — 1024 in the reference — and an output FIFO
≥256 frames) and must always drain `m_spec`; that also keeps each hop call
bounded so a synchronous soft reset can be applied between calls.

## Semantics required from the contract (implemented in core + wrapper split)

### Config sampling is atomic per STFT hop

All configuration (mode bits, strength, all 30 biquad coefficients, CTRL[5]
level) is sampled **once per hop invocation** (core entry snapshot). Any AXI
write while a hop is executing becomes visible only at the next hop
invocation; a frame can never mix coefficients from two different snapshots,
and biquad state updates within a hop are sequential/atomic. The wrapper must
pass the 30 `BIQUAD_COEF` registers through coherently; software programs the
full coefficient set before enabling streaming (driver recipe §6.2) or pauses
streaming. Multi-word AXI write sequences are spanning-hop atomic at the hop
boundary, not transaction-atomic across hops.

### CTRL[5] noise-learning edge semantics

Implemented in the core (`g_prevLearn` edge detector):

- **0→1** (write CTRL[5]=1 while effective bit is 0): clear accumulators,
  PSD, smoothing; `progress=0`; `noise_ready=0`; learning=1.
- **1→1 rewrite**: no effect; accumulators/progress/profile untouched.
- **1→0 during learning**: abort; `progress` frozen at accumulated frame
  count; accumulators/PSD/profile/smoothing cleared; `noise_ready=0`;
  learning=0. Repeated 1→0/0→0 writes are idempotent.
- **Completion at 375 frames**: in the STFT hop that accumulates the 375th
  frame: PSD averaged, accumulators cleared, `noise_ready=1`, learning=0,
  smoothing cleared, `progress=375`, effective CTRL[5] auto-cleared (the
  completing frame is not denoised; the next frame is).

Wrapper rule (documented in the header): drive `cfg_noise_learn` from the
CTRL[5] register bit, read CTRL[5] back as `stat_noise_learning`, and after
observing `stat_learn_progress==375 && stat_noise_learning==0` clear the
register bit to 0 before the next core invocation (auto-clear). If the bit is
left at 1 across calls after completion, the core would see a new 0→1 edge
because its internal effective bit was auto-cleared.

### Soft reset (`cfg_soft_reset`, CTRL[7] W1P)

`reset_state()` synchronously clears every core state element: input window,
spectral buffers, OLA, vocal smoothing, denoise accumulators/PSD/smoothing/
progress/ready/learning, biquad states (coefficients are external config and
preserved by the wrapper), spectrum ring/FFT workspace/bins/`SPECTRUM_SEQ`,
tick/position/frame counters and `stat_error_sticky`. It is idempotent
(applying it twice equals once), and a post-reset run is bit-identical to a
fresh reset run (csim `control_soft_reset_idempotent`). The wrapper keeps
CTRL[0..4,6], DENOISE_STRENGTH, BLOCK_FRAMES and BIQUAD_COEF, clears CTRL[5],
gates `s_axis_tready=0`/`m_axis_tvalid=0`, clears its input/output/spectrum
buffers, and issues a control-only core invocation with `cfg_soft_reset=1`
(and `cfg_hop_valid=0`) after the core is idle. Core `stat_*` outputs read 0
after that call.

### Spectrum snapshot / double-buffer / SPECTRUM_SEQ

Core side: the 1024-point Hann FFT runs on the 2400th emitted output frame
(tick always advances while streaming; snapshots only when `cfg_ctrl[3]=1`).
A completed snapshot is emitted as exactly 512 `m_spec` beats with `tlast` on
beat 511; `stat_spectrum_seq` increments only after that last beat has been
accepted. No partial snapshot ever increments the sequence number.

Wrapper side (required for the contract's read consistency): keep two 512×16
banks; write incoming `m_spec` beats into the inactive/shadow bank; on the
beat with `tlast=1`, atomically swap active/shadow and increment the
wrapper's `SPECTRUM_SEQ` in the same clock cycle. The AXI4-Lite `SPECTRUM`
read window at `0x3000..0x37FF` must always select the currently active bank
(no software bank-select register). Software reads `SPECTRUM_SEQ` before and
after the 512-word scan and discards the scan if the sequence changed
(contract §6.4); a swap during a scan can therefore never be mistaken for a
consistent snapshot. The wrapper's own sequence counter is authoritative for
`SPECTRUM_SEQ` (use `stat_spectrum_seq` only as a consistency aid/debug), so
swap and sequence update are same-cycle atomic. `CTRL[7]` resets both banks,
the active bank pointer and the sequence to zero.

### Status reads are side-effect free

`stat_*` outputs are registered status values published at the end of each
call; reading them (or re-issuing control-only invocations) never changes
accumulators, progress, sequence or DSP state (csim
`control_reset_enable0` / `control_learn_edge_abort` repeat status reads).
The wrapper must implement AXI4-Lite STATUS / NOISE_LEARN_PROGRESS /
SPECTRUM_SEQ / SPECTRUM reads as pure reads with no side effects.

### Streaming framing and latency

The core implements the exact fixed-point model: input buffer prefilled with
384 zeros; every 128 input frames one 512-point STFT frame runs; frames 1..3
produce no output; from frame 4 each hop emits 128 output frames; after
`N` input frames total output frames = `128*max(0, floor(N/128)-3)` (512-frame
latency). Output is content-aligned with input; `m_axis_tlast` marks every
128-frame hop. `s_axis_tlast` is ignored. Chunk boundaries are invisible to
the core (it always consumes 128 frames per hop).

## Algorithm and fixed-point mapping

All arithmetic mirrors `tools/hwdspmodel` bit-exactly, using `ap_int`/`ap_uint`
with explicit wide intermediates (`rshift_round_s/u` = `(v + 2^(s-1)) >> s`,
`s24/s26/s32/sat_u32` saturation, `clamp16`).

- **STFT**: `x_q = int32(S16) << 6` (Q2.21, `ap_int<24>`); Hann 512 Q1.15
  (`round(x_q*w,15)`); forward radix-2 DIT FFT (bit-reversed permutation,
  twiddles Q2.16 from the 512-entry half-circle table `HWDSP_TWRE/TWIM`,
  stride 2 for N=512, stride 1 for N=1024; forward/conj sign and stage
  scaling exactly as the Go model: every forward stage shifts by 1, inverse
  shifts only stages 3,5,7,9).
- **Vocal**: per bin 0..256 `M/S` rounded, `Pwr` UQ4.28, raw mask
  `min(floor((pm-ps)<<16/(pm+ps+1)),65536)`, floor table max, low-cut weight
  multiply/round, `0.6/0.4` smoothing (39322/26214), `M*sm`, copy to L/R and
  conjugate mirror for bins 512-k (k=1..255).
- **Denoise**: 375-frame learning per channel/bin into 48-bit UQ20.28
  accumulators; PSD `satU32((accum+187)/375)`; apply with shared `haveP`,
  `0.6/0.4` power smoothing, `an=round(strength*psd/2^15)`, `den=p+1`,
  `frac=clamp(floor((den-an)<<16/den),0,65536)`, `g=clamp(isqrt(frac<<16),
  6554,65536)`, apply to bins k and 512-k. Bit-serial restoring divider
  (`div_u_bits<N>`) and 48-bit `isqrt48` are sequential (pipelining disabled
  to keep LUT/FF small).
- **Biquad**: 6 DF2T stages, Q8.24 `ap_int<32>` data, signed Q5.23 `ap_int<28>`
  coefficients unpacked from the 160-bit stage words, 64-bit Q23.47 state;
  `acc=x*B0+s1; y=sat32(round(acc,23)); n1=x*B1-A1*y+s2; n2=x*B2-A2*y`.
  Identity reset coefficients are the wrapper reset values (the core takes
  coefficients from ports on every call).
- **OLA/S16**: `yw=sat24(round(y*hann,15))`, `ola=sat26(ola+yw)`, emit
  `v=round(ola*699051,16)`; bypass `clamp16(round(v,6))`, biquad path
  `q=sat32(v<<3)` → chain → `clamp16(round(y,9))`.
- **Spectrum**: mono `(L+R)<<5` Q2.21 into 1024 ring; at 2400th output frame
  linearize from next-write index, Hann 1024 window, 1024 forward FFT,
  `mag=clamp(round(isqrt(re²+im²)*131070,21),0,65535)` for 512 bins.
- **Error sticky**: sat24/sat26/sat32 clamps OR into `stat_error_sticky`
  (cleared by soft reset). The Go model leaves STATUS[3]=0; all golden
  vectors also run with `err=0` in csim.

## Verification — csim against golden vectors

Command (from repo root):

```powershell
pwsh -NoProfile -File hardware/hls/scripts/run_csim.ps1
```

Vitis HLS 2026.2 (`vitis-run --mode hls --config hls_config.cfg --work_dir build/hls/core_work --csim`).
The script prepends the Vitis tool paths (`XILINX_VITIS`/`XILINX_HLS`/`RDI_PLATFORM`
and `bin`, `gnuwin/bin`, mingw, `win64/csim`) and works around a host quirk
where a stray non-empty `<drive>:\dev\null` file breaks the native GNU make
`-include /dev/null` used by the generated csim makefile (it maps the repo to
a spare drive letter via `subst` only when that file exists).

Result (bit-exact, zero tolerance; 12/12 PASS):

| Vector | Input | Output | Status | Result |
|---|---|---|---|---|
| `silence` | 1152 | 768 (cmp 768) | seq 0 | PASS, 0 frame errors |
| `bypass` | 1408 | 1024 (cmp 1024) | — | PASS, 0 frame errors |
| `vocal_mix` | 1408 | 1024 (cmp 1024) | — | PASS, 0 frame errors |
| `vocal_colocated` | 1408 | 1024 (cmp 1024) | — | PASS, 0 frame errors |
| `biquad_chain` | 1408 | 1024 (cmp 1024) | — | PASS, 0 frame errors |
| `spectrum` | 2816 | 2432 (cmp 512 from 1920) + 512 binary bins | seq 1 | PASS, 0 frame/0 spectrum errors |
| `noise_learn_denoise` | 49152 | 48768 (cmp 1024 from 47616) | progress 375, ready 1, learning 0 | PASS, 0 frame errors |
| `stream_chunks` | 1408 | 1024 (cmp 1024) | — | PASS, 0 frame errors |

Control-path tests (also PASS):

- `control_reset_enable0`: reset clears all status; repeated control-only
  calls are side-effect free; `enable=0` with `hop_valid=1` consumes no input
  and emits nothing.
- `control_learn_edge_abort`: 0→1 starts learning; 1→1 rewrite mid-learning
  leaves progress/state unchanged; 1→0 abort freezes progress at the
  accumulated count, clears profile/ready; repeat 0/0 idempotent; restart
  clears progress to 0.
- `control_soft_reset_idempotent`: dirty streaming+biquad state, two
  consecutive resets, all status zero, then re-priming 4 hops bit-identical
  to a fresh reset run.
- `control_spectrum_snapshot`: with spectrum enabled, one 512-beat snapshot
  with tlast on beat 511 at output frame 2400 (`SPECTRUM_SEQ` 0 until the hop
  that completes it, then 1); soft reset clears seq; with spectrum disabled
  the tick still advances but no snapshot/seq increment occurs.

No tolerance/SNR table is needed: all fixed-path comparisons are bit-exact
(0 mismatches). The 8 vec files are the committed contract vectors; csim does
not regenerate them.

## Verification — csynth (Vitis HLS 2026.2, xc7z020clg400-2, 10 ns)

Command:

```powershell
pwsh -NoProfile -File hardware/hls/scripts/run_csynth.ps1
```

Report: `build/hls/core_syn/hls/syn/report/csynth.rpt`; generated IP catalog
archive: `build/hls/core_syn/audio_dsp_core.zip` (and
`hls/impl/ip/xilinx_com_hls_audio_dsp_core_1_0.zip`).

Resource estimates (HLS csynth, pre-implementation):

| Resource | Estimate | Share of xc7z020 |
|---|---|---|
| LUT | 19,690 | 37% |
| FF | 16,112 | 15% |
| BRAM (36K) | 42 | 15% (of 140) |
| DSP48 | 68 | 30% (of 220) |

C-synthesis timing slack at 10 ns: **+0.12 ns** (meets 100 MHz in HLS
estimate; post-synthesis/implementation closure belongs to `hw-dsp-hls-bd`).

Reported module latencies (cycles, sequential phases sum per hop):

| Phase | Cycles (csynth) |
|---|---|
| input shift + 128-frame read | 386 + 130 = 516 |
| analysis window | 517 |
| 512-pt forward FFT ×2 (L, R) | 2 × 19,989 = 39,978 |
| vocal extraction (if enabled) | 18,507 |
| denoise apply (if enabled+ready) | 48,321 (learning accumulate: 263) |
| 512-pt inverse FFT ×2 (L, R) | 39,978 |
| synthesis window + OLA | 518 |
| 128-frame output loop incl. 6-stage biquad | ~4.5k (biquad 25 cycles/sample; 16 DSP) |
| spectrum snapshot 1024-pt FFT (every 2400 output frames ≈ 18.75 hops) | 55,840 (snapshot hop only; ≈3.0k amortized/hop) |
| OLA shift + zero | 516 |

Worst-case hop with vocal+denoise+biquad enabled ≈ **153k cycles** without a
snapshot, ≈ **209k cycles** on the snapshot hop — both below the 266,667-cycle
hop period at 100 MHz (2.667 ms for 128 frames @ 48 kHz). The top-level
`csynth.rpt` latency of 7.30M cycles is a worst-case loop-bound overestimate
of the 128-frame output loop because the spectrum snapshot branch is counted
for every iteration; it is not the real per-hop latency. No C/RTL cosim was
run here (core-only scope; wrapper/IP/BD verification owns bus-level sim).

## Integration notes for `hw-dsp-hls-ip`

1. Instantiate the HLS IP from `build/hls/core_syn/hls/impl/ip/`
   (`component.xml` / `xilinx_com_hls_audio_dsp_core_1_0.zip`) after running
   `run_csynth.ps1` (or run the same config from the IP worker's Tcl).
   Generated ports: `ap_clk`, `ap_rst_n` (active-low synchronous),
   `ap_start/ap_done/ap_ready/ap_idle`, AXI4-Stream `s_axis_*`/`m_axis_*`/
   `m_spec_*`, `cfg_*` inputs and `stat_*` outputs listed above.
2. Wrap with `audio_dsp_top` per contract §1/§4: AXI4-Lite slave at
   `0x40010000` implementing the exact register map/offsets (ID
   `0x48574453`, VERSION `0x00010000`, CTRL/STATUS/strength/block/progress/
   seq/30 BIQUAD_COEF/CAPABILITIES=0/SPECTRUM window), AXI4-Stream
   `s_axis_*`/`m_axis_*` 32-bit, and BD attributes `ASSOCIATED_BUSIF
   s_axi:s_axis:m_axis`, `ASSOCIATED_RESET s_axi_aresetn`, reset polarity
   ACTIVE_LOW.
3. Drive `cfg_*` from the register file; pack each stage's five 32-bit
   BIQUAD_COEF words into `cfg_coef_s<stage>[159:0]` (`{a2,a1,b2,b1,b0}`,
   wrapper can mask or leave upper 4 bits — core uses low 28 bits signed).
4. Buffer streams as described above (input FIFO ≥128 frames, output FIFO
   ≥256 frames, always drain `m_spec` into the double-buffered spectrum
   banks); handle the `ap_ctrl_hs` handshake and the CTRL[5] auto-clear rule;
   implement the atomic spectrum swap + own `SPECTRUM_SEQ`; consume
   `stat_learn_progress`/`stat_noise_*`/`stat_error_sticky` for the status
   registers.
5. No changes needed to the core for wrapper-level protocol: core is
   core-only and has no AXI4-Lite ports.

## Deviations / notes

- **Table size**: the contract prose describes a 1024-entry twiddle table;
  the authoritative Go table (`tools/hwdspmodel/tables.go`) has 512 entries
  covering the half circle used by radix-2 DIT (stride 2 for N=512, stride 1
  for N=1024; forward conjugates sign). `hwdsp_tables.h` is generated
  verbatim from those tables and csim is bit-exact against all vectors.
- **Sticky error**: implemented as OR of internal sat24/sat26/sat32 clamps
  per contract §4/§5; the reference model leaves STATUS[3]=0, and all golden
  vectors exercise no saturation (`stat_error_sticky=0`).
- **Spectrum snapshot transport**: core exposes the snapshot as a 512-beat
  16-bit `m_spec` sideband stream rather than a memory-mapped bank; the
  wrapper owns the contract-visible double buffer, atomic swap and
  `SPECTRUM_SEQ` (see above).
- **Invocation granularity**: one core call per 128-frame STFT hop plus
  control-only calls (`cfg_hop_valid=0`, `cfg_soft_reset=1`); this keeps
  coefficient/config sampling atomic per frame and avoids an internal
  free-running FSM in HLS. It differs from the optional `hls::task` free
  running style but preserves the contract's stream framing, latency and
  backpressure semantics.
- **Old SV implementation**: not referenced; all formats follow the v1.0
  contract (Q5.23 coefficients, Q8.24 biquad data, 512-frame latency, etc.).
