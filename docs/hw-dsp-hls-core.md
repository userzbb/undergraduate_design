# Hardware DSP accelerator — Vitis HLS C++ core (`audio_dsp_core`)

Normative contract: [`specs/001-audio-studio/contracts/hw-dsp.md`](../specs/001-audio-studio/contracts/hw-dsp.md)
(v1.0); fixed-point reference: [`tools/hwdspmodel`](../tools/hwdspmodel);
golden vectors: [`hardware/sim/hwdsp/vectors/`](../hardware/sim/hwdsp/vectors/).

This document covers the **HLS C++ algorithm core** (owner `hw-dsp-hls`):
sources, port/interface contract for the wrapper/IP owner (`hw-dsp-hls-ip`),
numeric/scheduling semantics, G1 timing/area evidence and the integration
notes for the block design. The AXI4-Lite register file, stream adapters,
`audio_dsp_top` external ports and IP export flow live in
`hardware/rtl/hw_dsp/` (`docs/hw-dsp-hls-ip.md`). No old hand-written SV
algorithm or old SV fixed-point formats are reused.

## Files

| Path | Contents |
|---|---|
| `hardware/hls/audio_dsp_core.h` | Public interface: ports, packing, invocation/status contract |
| `hardware/hls/audio_dsp_core.cpp` | Synthesizable HLS C++ implementation of the full DSP chain |
| `hardware/hls/hwdsp_tables.h` | Generated ROM tables (Hann 512/1024, twiddle half-circle, vocal weight/floor) |
| `hardware/hls/scripts/gen_tables.py` | Regenerates `hwdsp_tables.h` from `tools/hwdspmodel/tables.go` |
| `hardware/hls/tb/tb_hwdsp_csim.cpp` | C-simulation testbench: 8 golden vectors + 4 control-path tests |
| `hardware/hls/hls_config.cfg` | Standalone HLS config (`part=xc7z020clg400-2`, `clock=10`, top `audio_dsp_core`, `syn.compile.pipeline_loops=0`) |
| `hardware/hls/scripts/run_csim.ps1` | Core csim runner (`vitis-run --mode hls ... --csim`) |
| `hardware/hls/scripts/run_csynth.ps1` | Core csynth runner (`v++ --compile --mode hls ...`) |
| `hardware/hls/OPTIMIZED.md` | G1 optimization attempt log (baseline → final) |

Build/IP flow (owned by `hardware/rtl/hw_dsp/build_hls.ps1`, uses the same
core sources and `syn.compile.pipeline_loops=0` in
`hardware/rtl/hw_dsp/hls_config.cfg`):

```powershell
# from the repository root; runs csynth + IP export, then csim
pwsh -NoProfile -File hardware/rtl/hw_dsp/build_hls.ps1 -Flow all
```

Outputs (gitignored, under `build/hls/audio_dsp_core/`):
- `hls/syn/report/csynth.rpt`, `csynth.xml` — loop table/resources/timing
- `hls/impl/ip/component.xml`, `hls/impl/ip/hdl/verilog/*.v` — exported HLS IP
  (VLNV `xilinx.com:hls:audio_dsp_core:1.0`)
- `audio_dsp_core.zip` — IP archive (same tree)
- `logs/csynth.log`, `logs/csim.log`

## Interface of `audio_dsp_core` (unchanged, used by `audio_dsp_top`)

Top function: `audio_dsp_core`, `ap_ctrl_hs` (`ap_start/ap_done/ap_ready/ap_idle`),
`ap_clk` (100 MHz), `ap_rst_n` (active low, synchronous per HLS-generated IP).
HLS interfaces: `axis` on `s_axis`/`m_axis`/`m_spec`; `ap_none` on all
config/status ports.

| Port | Dir | Width | Meaning |
|---|---|---|---|
| `s_axis` | in | AXIS 32 | Stereo frames: `tdata[15:0]=L S16`, `tdata[31:16]=R S16`; `tlast` ignored (`tkeep/tstrb` tied `0xF`) |
| `m_axis` | out | AXIS 32 | Stereo frames, same packing; `tlast=1` on the 128th frame of every emitted hop |
| `m_spec` | out | AXIS 16 | Spectrum snapshot: 512 beats (`k=0..511`), `tlast=1` on beat 511; only when a snapshot completes |
| `cfg_ctrl[4:0]` | in | 5 | `[0]` enable, `[1]` vocal, `[2]` denoise, `[3]` spectrum, `[4]` biquad |
| `cfg_noise_learn` | in | 1 | CTRL[5] level; edge-detected inside core |
| `cfg_strength[15:0]` | in | 16 | DENOISE_STRENGTH Q15 (clamped to 0..32768 in core) |
| `cfg_coef_s0..s5[159:0]` | in | 6×160 | Per-stage BIQUAD_COEF: `[31:0]=b0`, `[63:32]=b1`, `[95:64]=b2`, `[127:96]=a1`, `[159:128]=a2`; low 28 bits of each word = signed Q5.23 |
| `cfg_soft_reset` | in | 1 | Soft reset (CTRL[7] W1P); sampled at invocation start |
| `cfg_hop_valid` | in | 1 | 1 = wrapper has 128 input frames ready: consume one hop; 0 = control/config-only call (no stream I/O) |
| `stat_noise_ready` | out | 1 | STATUS[1] |
| `stat_noise_learning` | out | 1 | STATUS[2]; effective CTRL[5] state |
| `stat_learn_progress[8:0]` | out | 9 | NOISE_LEARN_PROGRESS (0..375) |
| `stat_spectrum_seq[31:0]` | out | 32 | SPECTRUM_SEQ; increments after all 512 `m_spec` beats of a snapshot are accepted |
| `stat_error_sticky` | out | 1 | STATUS[3] sticky saturation flag (OR of internal `sat24/sat26/sat32` clamps); cleared by soft reset; all golden vectors run with 0 |

### Invocation model (`ap_ctrl_hs`, one call per hop)

Each call snapshots `cfg_ctrl`, `cfg_noise_learn`, `cfg_strength`,
`cfg_soft_reset`, `cfg_hop_valid` and all six `cfg_coef_s*` ports at function
entry; inside the call only the snapshot is used.

1. `cfg_soft_reset=1`: `reset_state()`, apply CTRL[5] edge with old learning
   bit 0, publish status, return **without** stream I/O.
2. `cfg_hop_valid=0` or `cfg_ctrl[0]=0`: apply config/CTRL[5] edge, publish
   status, return without stream I/O (lets the wrapper latch CTRL[5]
   start/abort and expose STATUS before data arrives).
3. `cfg_hop_valid=1 && cfg_ctrl[0]=1`: read exactly 128 frames from `s_axis`
   (blocking AXIS reads), run one STFT hop, write 0 frames (hops 1..3 after
   reset) or exactly 128 frames to `m_axis` (tlast on frame 127); if the
   2400-output-frame spectrum tick fired during this hop with `cfg_ctrl[3]=1`,
   run the 1024-point snapshot FFT after the output loop, write 512 bins to
   `m_spec` (tlast on beat 511), then increment `stat_spectrum_seq`.

The wrapper drives an `ap_ctrl_hs` handshake per call, buffers input/output
per contract §3.5 (128-frame input hop buffer, output framing) and drains
`m_spec` into its double-buffered spectrum banks. Core stream writes/reads
block on AXIS backpressure; `s_axis_tready` is asserted only while reading the
128 input frames of a hop.

## Contract semantics implemented by core + wrapper

### Config sampling is atomic per STFT hop

All configuration (mode bits, strength, all 30 biquad coefficients, CTRL[5]
level) is sampled once per hop invocation (core entry snapshot). Writes while
a hop executes become visible at the next hop; a frame cannot mix
coefficients from two snapshots, and biquad state updates within a hop are
atomic/sequential. Software programs the full coefficient set before enabling
streaming (driver recipe §6.2); multi-word write sequences are atomic at the
hop boundary.

### CTRL[5] noise-learning edge semantics

Implemented by the core's `g_prevLearn` edge detector:

- **0→1**: clear accumulators/PSD/smoothing; `progress=0`; `noise_ready=0`;
  learning=1.
- **1→1 rewrite**: no effect; accumulators/progress/profile untouched.
- **1→0 during learning**: abort; `progress` frozen at accumulated count;
  accumulators/PSD/profile/smoothing cleared; `noise_ready=0`; learning=0.
  Repeated 1→0 / 0→0 writes are idempotent.
- **Completion at 375 frames**: the hop that accumulates frame 375 averages
  the PSD, clears accumulators, sets `noise_ready=1`, learning=0, clears
  smoothing, sets `progress=375` and auto-clears the effective CTRL[5] bit
  (`g_prevLearn=0`); that frame is not denoised, the next frame is.

Wrapper rule: drive `cfg_noise_learn` from the CTRL[5] register bit, read
CTRL[5] back as `stat_noise_learning`, and clear the register bit to 0 once
`stat_learn_progress==375 && !stat_noise_learning` is observed, before the
next core call (so the core does not see a fresh 0→1 edge).

### Soft reset (`cfg_soft_reset`, CTRL[7] W1P)

`reset_state()` synchronously clears input window, spectra, OLA, vocal
smoothing, denoise accumulators/PSD/smoothing/progress/ready/learning, biquad
states (coefficients are wrapper config and preserved), spectrum ring/FFT
workspace/bins/`SPECTRUM_SEQ`, counters and `stat_error_sticky`. Idempotent;
post-reset run is bit-identical to a fresh-reset run (csim
`control_soft_reset_idempotent`). The wrapper preserves CTRL[0..4,6],
DENOISE_STRENGTH, BLOCK_FRAMES, BIQUAD_COEF; clears CTRL[5]; gates
`s_axis_tready=0`/`m_axis_tvalid=0`; clears its buffers; issues a control-only
core call with `cfg_soft_reset=1` after the core is idle. Core `stat_*` read 0
after that call.

### Spectrum snapshot / double buffer / SPECTRUM_SEQ

Core: the 1024-point Hann FFT runs on the 2400th emitted output frame (the
tick always advances while streaming; snapshots only when `cfg_ctrl[3]=1` and
not deferred). The ring is 1024+128 deep so the snapshot window is preserved
while the remaining frames of the hop are emitted; the snapshot FFT runs once
after the fixed 128-frame output loop. A completed snapshot is emitted as
exactly 512 `m_spec` beats with `tlast` on beat 511; `stat_spectrum_seq`
increments only after that last beat is accepted. No partial snapshot ever
increments the sequence.

Wrapper: two 512×16 banks; write `m_spec` into the inactive bank; on the beat
with `tlast=1`, atomically swap active/shadow and increment the wrapper's
`SPECTRUM_SEQ` in the same clock cycle (deferred while a 512-word AXI scan is
active, so a scan sees one coherent snapshot). `SPECTRUM` reads always select
the active bank (no bank-select register); software reads `SPECTRUM_SEQ`
before/after the scan and discards on change (contract §6.4). `CTRL[7]` clears
both banks and the sequence. The wrapper's own counter is authoritative for
`SPECTRUM_SEQ`; `stat_spectrum_seq` is a consistency aid.

### Status reads are side-effect free

`stat_*` are registered outputs published at the end of each call; reading
them, or repeating control-only calls, never changes accumulators, progress,
sequence or DSP state (csim control tests repeat status reads). The wrapper
implements AXI4-Lite STATUS / NOISE_LEARN_PROGRESS / SPECTRUM_SEQ / SPECTRUM
reads as pure reads.

### Streaming framing and latency

Fixed-point model exact: input buffer prefilled 384 zeros; one 512-point
STFT frame per 128 input frames; frames 1..3 emit nothing; from frame 4 each
hop emits 128 output frames; after `N` inputs total outputs =
`128*max(0, floor(N/128)-3)` (512-frame latency). Output is content-aligned;
`s_axis_tlast` ignored; chunk boundaries are invisible.

## Microarchitecture (final G1 design)

- **Storage**: all large arrays are file-scope `static` with explicit
  `#pragma HLS BIND_STORAGE` to BRAM (`ram_s2p` for 1R+1W buffers,
  `ram_t2p` for ping-pong FFT buffers, `rom_1p` for the six constant tables).
  Small biquad state/coefficients live in registers.
- **Auto-pipelining disabled**: `syn.compile.pipeline_loops=0` is set in both
  HLS configs. Vitis HLS 2026.2 ignores `#pragma HLS PIPELINE off`, so without
  this setting HLS auto-pipelines loops (which bloated the biquad output loop
  to 36 DSP/6.9k LUT). Pipelines are now explicit `#pragma HLS PIPELINE II=1`
  on the top-level data-movement loops and on the phase loops of the
  non-inlined functions (`vocal_process`, `denoise_apply_frame`,
  `denoise_accumulate_frame`, `spectrum_compute`, `fft_stages`).
- **STFT**: windowed samples are written directly at bit-reversed addresses
  (`bitrev9`, pure wiring). Radix-2 DIT FFT runs ping-pong between two
  BRAM work buffers (`g_wReA/ImA` and `g_wReB/ImB`, 1024 deep; the 512-point
  FFT uses the first 512 entries), two stages per outer iteration. Butterfly
  index mapping is branch-free from the butterfly counter `k` (no division/
  modulo, no O(N) bit-reversal loop): `j = k & (half-1)`, `group = k >> (stage-1)`,
  `a = (group << stage) | j`, `b = a + half`, twiddle `j << (10-stage)`.
  Forward L/R and inverse L/R each call `fft_stages<512>` (9 stages, 2304
  butterflies); the 1024 spectrum FFT calls `fft_stages<1024>` (10 stages,
  5120 butterflies). The two templates share the same source; the 512-point
  stage loop achieves II=2 (memory dependency: two stores to the same 24-bit
  work bank per butterfly; see II diagnosis below) and the 1024 point II=2.
- **Vocal** (3 phases): 1) pipelined II=1 M/S powers + raw numerator/
  denominator; 2) sequential shared radix-4 divider over 257 bins; 3)
  pipelined II=1 floor/weight, 0.6/0.4 smoothing and M·sm write-back, plus the
  pipelined conjugate mirror loop.
- **Denoise**: state split per channel (`*L`/`*R` arrays). Learning accumulates
  powers in a pipelined II=1 loop; completion averages with a radix-4 32-bit
  quotient divider. Apply is 4 phases: 1) pipelined II=1 power/smoothing/an/
  numerator/denominator for both channels; 2) sequential shared radix-4
  divider + radix-4 sqrt (36-bit radicand) per channel; 3) pipelined II=1 gain
  apply to bins 0..256; 4) pipelined II=1 gain apply to mirror bins 512-k.
- **Radix-4 iterative units**: `div_clamp_q16` (8 steps), `div_q32` (16),
  `isqrt36` (9), `isqrt48` (12). Digits are selected with three parallel
  comparisons, mux and one subtract; operands are narrowed to the exact range
  (49/42/24/32 bits). These units are `INLINE off` shared functions (one
  instance per phase), sequential (no cross-bin duplication).
- **Biquad**: 6 DF2T stages, both channels processed per stage iteration with
  `#pragma HLS PIPELINE` (25 cycles/sample, 16 DSP); coefficients unpacked
  from the 160-bit stage words at hop start. Output loop (128 frames) is
  intentionally not pipelined (keeps biquad at 16 DSP instead of 36).
- **Spectrum**: ring of 1152 Q2.21 mono samples; the 2400-tick computes the
  snapshot start index; after the fixed 128-frame output loop the snapshot
  runs: pipelined II=1 Hann window/bit-reversal load, 1024-point ping-pong
  FFT, pipelined II=1 squared magnitude, sequential shared `isqrt48` over 512
  bins, pipelined II=1 magnitude scale/clamp into `g_specBins`.

## Verification — csim against golden vectors

```powershell
pwsh -NoProfile -File hardware/hls/scripts/run_csim.ps1
# or (wrapper IP flow, same core + tb):
pwsh -NoProfile -File hardware/rtl/hw_dsp/build_hls.ps1 -Flow all
```

Result: **`HWDSP_CSIM_RESULT PASS (12/12 passed)`** — bit-exact, zero
tolerance:

| Test | Input | Output | Status | Result |
|---|---|---|---|---|
| `silence` | 1152 | 768 (cmp 768) | seq 0 | PASS, 0 errors |
| `bypass` | 1408 | 1024 (cmp 1024) | — | PASS, 0 errors |
| `vocal_mix` | 1408 | 1024 (cmp 1024) | — | PASS, 0 errors |
| `vocal_colocated` | 1408 | 1024 (cmp 1024) | — | PASS, 0 errors |
| `biquad_chain` | 1408 | 1024 (cmp 1024) | — | PASS, 0 errors |
| `spectrum` | 2816 | 2432 (cmp 512 from 1920) + 512 bins | seq 1 | PASS, 0 frame/spectrum errors |
| `noise_learn_denoise` | 49152 | 48768 (cmp 1024 from 47616) | prog 375, ready 1, learning 0 | PASS, 0 errors |
| `stream_chunks` | 1408 | 1024 (cmp 1024) | — | PASS, 0 errors |

Control-path tests (all PASS): `control_reset_enable0` (reset status zero,
repeated control-only calls side-effect free, enable=0 does not consume/emit);
`control_learn_edge_abort` (0→1 start, 1→1 rewrite leaves progress/state
unchanged, 1→0 abort freezes progress and clears profile/ready, restart clears
progress); `control_soft_reset_idempotent` (dirty state, double reset, status
zero, re-primed 4 hops bit-identical to fresh reset); `control_spectrum_snapshot`
(512-beat snapshot with tlast on beat 511 at the 2400th output frame, seq 0
until complete then 1, soft reset clears seq, disabled spectrum emits nothing).
All golden vectors also run with `stat_error_sticky=0`.

## Verification — csynth (Vitis HLS 2026.2, xc7z020clg400-2, 10 ns)

Report: `build/hls/audio_dsp_core/hls/syn/report/csynth.rpt`
(`-Flow all` run; standalone `run_csynth.ps1` writes the same under
`build/hls/core_syn/`). IP archive:
`build/hls/audio_dsp_core/audio_dsp_core.zip`.

### Measured results (final commit)

| Metric | Measured | Gate | Result |
|---|---|---|---|
| Top latency (csynth, worst path = all features + snapshot hop) | **84,442 cycles** | ≤ 100,000 (worst hop incl. snapshot) | PASS |
| Non-snapshot worst hop (vocal+denoise+biquad) | **51,039 cycles** (84,442 − 32,889 spectrum − 514 `m_spec`) | — | — |
| Average per hop (non-snapshot + spectrum/18.75) | **52,821 cycles** (51,039 + 1,782) | ≤ 60,000 | PASS |
| Spectrum snapshot call | **32,889 cycles** | ≤ 200,000 | PASS |
| Spectrum amortized | **1,754 cycles/hop** (32,889 / 18.75) | ≤ 15,000/hop | PASS |
| LUT | **24,949** (46%) | ≤ 25,000 | PASS |
| FF | **16,265** (15%) | ≤ 25,000 | PASS |
| DSP48 | **90** (40%) | ≤ 96 | PASS |
| BRAM | **61 BRAM18** (30.5 BRAM36) | ≤ 128 BRAM18 (64 BRAM36) | PASS |
| Fmax (HLS estimate, csynth log `HLS 200-789`) | **139.57 MHz** | ≥ 110 MHz | PASS |
| Estimated clock slack @ 10 ns | **+0.13 ns** | ≥ 0 | PASS |
| csynth / IP export / csim via `build_hls.ps1 -Flow all` | rc=0, 12/12 PASS, IP zip + component.xml produced | must pass | PASS |

### Per-hop cycle budget (from csynth loop table)

| Phase | Cycles | Notes |
|---|---|---|
| Input shift (384) + 128-frame AXIS read | 386 + 130 = 516 | top loops 980/985, II=1 |
| Analysis window L + copy to L spectra | 517 + 514 = 1,031 | II=1 |
| Analysis window R + copy to R spectra | 517 + 514 = 1,031 | II=1 |
| 512-pt forward FFT ×2 (L, R) | 2 × 4,449 = 8,898 | `fft_stages<512>`, 9 stages, II=2 |
| Vocal extraction (if enabled) | 6,192 | 3 pipelined phases (263+269+258) + 257-bin divider loop |
| Denoise apply (if enabled+ready) | 17,244 | phase1 266 + phase3/4 261/263 + 514 div/sqrt (shared units) |
| 512-pt inverse FFT ×2 (L, R) | 2 × 4,449 = 8,898 | `fft_stages<512>`, 9 stages, II=2 |
| Inverse load + synthesis window/OLA L and R | 2 × (514 + 518) = 2,064 | II=1 |
| 128-frame output loop incl. 6-stage biquad | 4,224 | 33 cycles/frame (biquad 25); not pipelined |
| OLA shift (384) + zero (128) | 386 + 130 = 516 | II=1 |
| **Non-snapshot hop total** | **51,039** | all features enabled |
| Spectrum snapshot 1024-pt: Hann load 1,030 + FFT 10,341 + sq 516 + sqrt 14,336 (`isqrt48`×512) + mag 515 + `m_spec` emit 514 | 32,889 + 514 | snapshot hop only, once per 18.75 hops |
| **Snapshot hop total** | **84,442** | matches csynth top latency (84,442) |
| Learning completion hop (vocal+biquad, finish-learning instead of denoise apply) | ≈ 43,300 | 514 `div_q32` (2 per bin, 33 cycles each, run in parallel) + accumulate 263 |

Wait states and loop overheads account for the remainder (~420 cycles).

### II diagnosis (from csynth loop table / `hls-ii-diagnose` reasoning)

- `fft_stages<512>`/`<1024>` butterfly loop: **target II=1, final II=2**
  (`HLS 200-2199` potential resource conflict between the two stores to the
  same work array, e.g. `g_wImB_addr_3_write_ln...` and
  `g_wImB_addr_4_write_ln...`; each butterfly needs two reads on the source
  bank and two writes on the destination bank, and the 24-bit-wide, 1024-deep
  true-dual-port BRAM configuration does not give two write ports in one
  cycle). Accepted: 9×256×2 = 4,608 cycles per 512-point FFT (4,449 with
  pipeline fill) keeps the hop within budget. 512 forward/inverse and 1024
  forward share the same source template; each is a small 12/8-DSP kernel.
- All phase loops in vocal/denoise/spectrum and all top data-movement loops:
  **II=1** (`Pipelined yes`, `Interval 1`), including the 257/512-element loops
  (list in csynth.rpt: loops 475/497/528, 616/684/694, 737/761/775, 980/985/
  997/1005/1010/1018/1045/1052/1058/1065/1136/1149/1154).
- `biquad_process` stage loop: `Pipelined yes`, latency 25 cycles for 6 stages
  × 2 channels, 16 DSP; output loop is unpipelined by design (its 33
  cycles/frame includes the 25-cycle biquad call).
- Divider/sqrt functions are sequential shared units (no cross-bin pipeline):
  `div_clamp_q16` 19 cycles (8 radix-4 steps), `div_q32` 33 cycles (16 steps),
  `isqrt36` 20 cycles (9 steps), `isqrt48` 37 cycles (12 steps). Radix-4
  narrowed widths keep these operations exact and bounded; their latency is
  covered by the budget above.
- No `%`/division/variable-bound loops in hot paths; all index generation is
  incremental/shift/mask. `reset_state` and control-only calls are not part of
  the hop path.
- `hls-flattenable` check: no nested loop nests are left unflattened in hot
  paths (each phase is a single flat constant-trip loop; the FFT pair loop is
  a flat outer loop with flat inner loops and constant bounds, no
  cross-bound controls besides the stage-dependent constants).

## Optimization history (G1, see `hardware/hls/OPTIMIZED.md`)

1. Baseline `d10f157`: in-place FFT with O(N) bitrev and dynamic stage loops,
   auto-pipelined 48-bit divider released 48.9k LUT/40.9k FF and
   24.8M cycles per FFT.
2. Constant-trip flattened FFT, sequential narrow divider/sqrt, control
   tests → LUT 19.7k, FF 16.1k, Fmax 139 MHz, hop ≈153k cycles.
3. Ping-pong BRAM FFT, explicit `BIND_STORAGE`, `pipeline_loops=0`, phase
   split vocal/denoise/spectrum, radix-4 shared units, output loop
   unpipelined (16 DSP biquad), spectrum ring 1152 + snapshot after output
   loop → hop 84,443 cycles, LUT 25,023, DSP 90, Fmax 139.6 MHz.
4. Remove unreachable saturation clamps in denoise apply (an cannot exceed
   UQ4.28 max, isqrt result cannot exceed 65536) → LUT 24,949, hop 84,442.

## Integration notes for `hw-dsp-hls-bd` / `hw-dsp-hls-ip`

- Exported IP: `build/hls/audio_dsp_core/hls/impl/ip/component.xml` and
  `build/hls/audio_dsp_core/audio_dsp_core.zip` (VLNV
  `xilinx.com:hls:audio_dsp_core:1.0`); ports as listed above; generated reset
  is synchronous active-low `ap_rst_n`.
- `audio_dsp_top` (`hardware/rtl/hw_dsp/audio_dsp_top.sv`) instantiates this
  core with the existing `ap_ctrl_hs` one-call-per-hop schedule, drives
  `cfg_*` from the register file, packs the 30 BIQUAD_COEF words into
  `cfg_coef_s0..s5`, drains `m_spec` into the double-buffered spectrum banks,
  and implements the CTRL[5] auto-clear and soft-reset sequencing described
  above.
- No interface change was made in G1; the AXI4-Lite register map, AXIS
  framing, `tlast` schedule, latency and numeric behavior are unchanged.
- Config requirement: keep `syn.compile.pipeline_loops=0` in the HLS config
  used for core builds (`hardware/hls/hls_config.cfg`,
  `hardware/rtl/hw_dsp/hls_config.cfg`). The explicit `#pragma HLS PIPELINE
  II=1` pragmas in top and non-inlined phase functions then control pipelining
  deterministically.

## Deviations / notes

- **Twiddle table**: the Go reference table is 512 entries (half circle,
  stride 2 for N=512, stride 1 for N=1024; forward conjugates sign).
  `hwdsp_tables.h` is generated verbatim from `tools/hwdspmodel/tables.go`;
  csim is bit-exact against all vectors.
- **Sticky error**: OR of internal sat24/sat26/sat32 clamps per contract
  §4/§5; the reference model leaves STATUS[3]=0, and all golden vectors
  exercise no saturation (`stat_error_sticky=0`).
- **Spectrum transport**: core emits 512 16-bit beats on `m_spec`; wrapper
  owns the contract-visible double buffer, atomic swap and SPECTRUM_SEQ.
- **Invocation granularity**: one core call per 128-frame hop plus
  control-only calls; config is sampled atomically per hop; no free-running
  internal FSM.
- **`#pragma HLS PIPELINE off` is not implemented in Vitis HLS 2026.2**
  (listed under ignored pragmas); the design instead sets
  `syn.compile.pipeline_loops=0` and marks every desired pipeline explicitly.

## Skills read and applied in this work

`skill://zynq-edf-board-flow`, `skill://ax7z020` (board/clock/EDF facts),
`skill://hls-architect` (interface/top-level/csim first),
`skill://hls-pipeline` (II/rewind/style rules), `skill://hls-array-to-stream`,
`skill://hls-dataflow`, `skill://hls-synthesizable` (synthesizable subset),
`skill://hls-run-flow` (vitis-run/v++ flow), `skill://hls-synth-report`,
`skill://hls-impl-report`, `skill://hls-ii-diagnose` (FFT memory-dependency
violation analysis), `skill://hls-optimize` (iterative measure/record, see
OPTIMIZED.md), `skill://hls-pragma-scope` (pragma placement in loop/function
bodies, global variable pragmas in top), `skill://hls-component-basic-info`,
`skill://hls-flattenable` (confirmed flat constant-trip phase loops).
