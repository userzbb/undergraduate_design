# Hardware DSP Accelerator (`audio_dsp_top`) — Design, Fixed-Point Reference and PL Implementation Notes

Spec/documentation for the FPGA audio DSP accelerator. The normative contract
is [`specs/001-audio-studio/contracts/hw-dsp.md`](../specs/001-audio-studio/contracts/hw-dsp.md);
this file documents the fixed-point reference implementation, PL
implementation (Vitis HLS C++ generated IP + thin wrapper) microarchitecture
and resource budget, golden vectors, and the handoff requirements for the HLS
(`hw-dsp-hls` / `hw-dsp-hls-ip`), software (`hw-dsp-sw`), client
(`hw-dsp-client`) and block-design (`hw-dsp-hls-bd` / `hw-dsp-bd`) workers.

Board: **AX7Z020 non-B** (AC7Z020 core, `xc7z020clg400-2`), PS FCLK_CLK0 =
100 MHz, PL budget 53k LUT / 140 BRAM36 / 220 DSP48. See `docs/pl.md` for the
existing `audio_ctrl` block and BD, and `skill://ax7z020` for board facts.

## 1. Architecture summary

```
PS DDR (coherent /dev/audio_dma buffers)
   |  AXI DMA @ 0x40020000 (simple mode, 32-bit, no SG)
   |      MM2S -> s_axis (32-bit packed stereo frames) -> audio_dsp_top
   |      S2MM <- m_axis (32-bit packed stereo frames) <- audio_dsp_top
PS M_AXI_GP0 -> AXI4-Lite 0x40010000 -> audio_dsp_top registers + SPECTRUM
```

- Control/config/status/spectrum: AXI4-Lite slave, base `0x40010000`.
- Data: AXI4-Stream 32-bit beats, one stereo frame per beat,
  `tdata[15:0] = L S16`, `tdata[31:16] = R S16`.
- Processing chain per STFT frame: analysis (512 Hann, hop 128) -> vocal
  extraction (optional) -> noise learning / denoise (optional) -> synthesis
  (ISTFT, OLA) -> biquad EQ (optional) -> S16 clamp -> spectrum snapshot
  (optional, 1024-pt FFT of the final mono mix every 2400 output frames).
- Output content is index-aligned with input (`y[n] = P(x)[n]`); latency is
  512 frames (4 hops). After `N` input frames: `O(N) = 128*max(0, floor(N/128)-3)`
  output frames.
- CPU reference (`internal/dsp`) stays untouched as runtime fallback.
- Protocol additions (already on `main`): CONFIG `FlagHWAccel = 1<<4`; STATUS
  `FlagHWReady = 1<<8`, `FlagHWActive = 1<<9`.

The shift from draft v0.3 (AXI4-Lite PCM window) to AXI4-Stream + AXI DMA is
the final data plane; there are no AXI-Lite PCM data registers.

## 2. Fixed-point reference model (`tools/hwdspmodel`)

Package `github.com/userzbb/undergraduate_design/tools/hwdspmodel` (stdlib only,
plus `internal/dsp` only in a test cross-check). It is the executable
specification for the PL implementation (Vitis HLS C++ core): every arithmetic operation below is emulated exactly.

Files:

| File | Contents |
|---|---|
| `fixed.go` | formats, rounding/saturation helpers, power, vocal mask, denoise gain, smoothing |
| `tables.go` | generated constants: `hann512`, `hann1024`, `twRe1024`/`twIm1024`, `vocalWeightQ16`, `vocalFloorQ16` |
| `fft.go` | shared fixed radix-2 DIT FFT (forward N=512/1024, inverse N=512) |
| `vocal.go`, `denoise.go`, `biquad.go`, `spectrum.go` | per-stage state machines |
| `model.go` | `Model`: register semantics (`WriteCtrl`, `SoftReset`, status, spectrum), streaming `ProcessFrames` |
| `floatref.go` | `FloatRef`: float64 pipeline with identical control semantics |
| `compare.go` | `CompareSNR`, `MaxAbsDiff` |
| `vectors.go` | vector file format read/write, LCG input generator, `Vector.Run` |
| `model_test.go`, `vectors_test.go`, `tables_test.go` | tests |

### 2.1 Data formats and rounding

`round(x, s) = (x + 2^(s-1)) >> s` (arithmetic shift; ties round toward +inf),
followed by the stated saturation.

| Quantity | Format | Notes |
|---|---|---|
| STFT/spectral samples | signed 24-bit **Q2.21** (1.0 = 2^21) | `sat24` to [-2^23, 2^23-1] |
| FFT twiddles | signed 18-bit **Q2.16** (1.0 = 65536) | 1024-entry table; 512-FFT uses stride 2 |
| Hann windows | signed 16-bit **Q1.15** | `min(32767, round((0.5-0.5cos(2πi/N))*32768))` |
| Spectral power | unsigned 32-bit **UQ4.28** | `round((re²+im²)/2^14)`, saturate u32 |
| Vocal mask / gains | unsigned 17-bit **UQ1.16** (1.0 = 65536) | |
| DENOISE_STRENGTH | unsigned Q15 0..32768 | `alpha = strength/32768` |
| Noise accumulators | unsigned 48-bit **UQ20.28** | 375 x UQ4.28 sums (48-bit in PL implementation) |
| OLA accumulator | signed 26-bit **Q4.21** | `sat26` |
| Biquad data | signed 32-bit **Q8.24** (1.0 = 2^24) | `satI32` |
| Biquad coefficients | signed 28-bit **Q5.23** (1.0 = 2^23) | stored in bits [27:0] of the 32-bit `BIQUAD_COEF` register, sign-extended |
| Biquad state | signed 64-bit, units 2^-47 (**Q23.47**) | products ≤ 2^58, states < 2^60, no overflow |
| PCM output | S16 | `clamp16(round(...))` |

Why Q5.23 coefficients: RBJ +24 dB shelving coefficients reach `A² = 15.85`
(requires ±16 range); Q4.20/Q4.24 cannot represent that or lose precision.
Why Q8.24 data with 64-bit state: direct-form-II-transposed feedback amplifies
output rounding by the pole Q; at Q8.16 the 6-stage chain only reached ~43 dB
SNR vs float; Q8.24 gives ~74 dB.

### 2.2 STFT / OLA (exact)

- Input: `x_q = int32(s16) << 6` (Q2.21). Buffer is prefilled with 384 zeros;
  every time 512 samples are present one STFT frame runs; after the frame the
  buffer shifts left by 128.
- Analysis: `re[i] = sat24(round(x_q[i] * hann512[i], 15))`, `im=0`;
  forward 512-pt FFT.
- Synthesis: inverse 512-pt FFT; `yw = sat24(round(y * hann512[i], 15))`;
  `ola[i] = sat26(ola[i] + yw)`.
- Frames 1..3 discard their OLA output (build-up); from frame 4 on, frames
  `ola[0..127]` are emitted, then OLA shifts left by 128 (zero padded).
- Output: `v = round(ola[j] * 699051, 16)`; bypass `s16 = clamp16(round(v, 6))`;
  with biquad: `q = satI32(v << 3)` then biquad, `s16 = clamp16(round(y, 9))`.

### 2.3 FFT (shared engine)

Radix-2 DIT, bit-reversed input order (permutation done at load time in the PL implementation),
in-place. Butterfly for twiddle `(wr, wi)` in Q2.16:

```
tr = sat24(round(br*wr - bi*wi, 16))
ti = sat24(round(br*wi + bi*wr, 16))
forward (all stages):  a' = sat24(round(a + t, 1));  b' = sat24(round(a - t, 1))
inverse (512 only):    conjugate twiddles (+sin);
                       stages 1,2,4,6,8: a' = sat24(a + t); b' = sat24(a - t)
                       stages 3,5,7,9:   a' = sat24(round(a + t, 1)); b' = sat24(round(a - t, 1))
```

Forward scaling 1/512 (`X/512`); inverse scaling 1/16. With F = X/512 the
inverse yields `xw/16`; the OLA gain `699051/65536 = 32/3 = 16·(2/3)` restores
unity (Hann hop 128 COLA sum of `w²` = 1.5). Intermediate magnitude stays
≤ ~2 for valid spectra with the 24-bit Q2.21 range ±4.

Twiddle ROM: 1024 entries (one full circle, `twRe1024[k]=round(cos(2πk/1024)·65536)`,
`twIm1024[k]=round(sin(2πk/1024)·65536)`). The 512-pt FFT uses index `2k`
(stride 2), so no separate 512 ROM is needed.

### 2.4 Vocal extraction

Matches `internal/dsp/vocal.go` on branch `userzbb/dsp-vocal-extraction`
(the merged/latest tuning):

```
M = round((L+R)/2), S = round((L-R)/2)            (Q2.21, per bin k=0..256)
pm = Pwr(M), ps = Pwr(S)                          (UQ4.28)
raw     = pm <= ps ? 0 : min(floor((pm-ps)<<16 / (pm+ps+1)), 65536)
floored = max(raw, vocalFloorQ16[k])
target  = weight == 65536 ? floored : round(floored * vocalWeightQ16[k] / 2^16)
sm      = clamp(round((39322*prev + 26214*target)/2^16), 0, 65536)
out     = round(M * sm / 2^16)                    (Q2.21, sat24)
```

- `freq(k) = k * 93.75 Hz`.
- `vocalWeightQ16[k] = round(smoothstep((freq-70)/110) * 65536)` — low-cut fade
  70..180 Hz. Persisted constants: bin 0 -> 0, bin 1 (93.75 Hz) -> 7846, bins
  ≥ 2 -> 65536.
- `vocalFloorQ16[k] = round(0.70 * band(freq) * 65536)`, `band` ramps smoothly
  100..200 Hz (`smoothstep((f-100)/100)`), is 1 in 200..4000 Hz, and fades
  4000..4800 Hz (`1 - smoothstep((f-4000)/800)`). Max = 45875 at bins 3..42;
  bin 2 (187.5 Hz) -> ~43907; bin 43 (4031 Hz) fades slightly; bins ≥ 52
  (≥ 4875 Hz) -> 0.
- Output is written identically to L and R; bins 512-k (k=1..255) get the
  conjugate mirror (`-out_im`). Bins 0 and 256 self-conjugate are written as
  computed.
- Smoothing `prev` is initialised 0 on reset/soft reset.

Perceptual effect (verified by tests/vectors): center 1 kHz passes (~1.0),
pure side 2 kHz is removed (M=0; residual ~-31 dB is Hann leakage of the
center tone through the floor), center 110 Hz bass is attenuated (weights
below 110 Hz small), co-located center+side 500 Hz is limited to 0.70·M, and
co-located content at 6 kHz is suppressed.

### 2.5 Denoise

State per channel × bin (bins 0..256): accumulators (UQ20.28), PSD (UQ4.28),
smoothed power (UQ4.28). `haveP` is shared by both channels (primed together,
like `DenoiseProcessor`).

Learning (when `CTRL[5]` active; started by 0->1 write):
- `accum[ch][k] += Pwr(X[ch][k])`; `accumN++`; progress = accumN.
- On `accumN == 375`: `psd = satU32((accum + 187) / 375)`; clear accumulators
  and `accumN`; `ready=1`, `learning=0`, clear smoothing, auto-clear CTRL[5].
- While learning: denoise is **not** applied (even if an old profile existed —
  starting learning clears it). The completing frame is not denoised.

Apply (when `CTRL[2]` and `ready` and not learning), per channel, k=0..256:
```
p = Pwr(re,im)
if haveP: p = satU32(round((39322*pow + 26214*p)/2^16))
pow = p
an = satU32(round(strength * psd / 2^15))
den = p + 1
frac = an >= den ? 0 : min(floor((den-an)<<16 / den), 65536)
g = min(isqrt(frac << 16), 65536); if g < 6554: g = 6554
bins k and 512-k: re = sat24(round(re*g/2^16)), im likewise
```
`isqrt` = floor square root. After both channels `haveP=1`. Learning timing:
375 frames = 48000 input frames; first denoised output content is output hop
372 (frames 47616..47743).

### 2.6 Biquad EQ

6 stages, each `B0,B1,B2,A1,A2` (Q5.23) normalized `a0=1`, DF2T state per
channel (64-bit):

```
acc = x*B0 + s1;   y = satI32(round(acc, 23));   // Q8.24
n1 = x*B1 - A1*y + s2;   n2 = x*B2 - A2*y;   s1,s2 = n1,n2
```

`x` enters as Q8.24 (`v << 3`), stage output `y` feeds the next stage.
`biquad_enable=0` bypasses the whole chain and freezes its states.
Reset coefficients are identity (`b0 = 1<<23`, rest 0), which reproduces the
bypass path bit-exactly (tested). `hwdspmodel.DesignCoefs(kind, fc, q, gainDB)`
implements the same RBJ formulas as `internal/dsp.DesignBiquad` and quantizes
to Q5.23 (cross-checked in `TestDesignCoefsMatchesCPUDSP`). The hardware
supports the full protocol range: gain ±24 dB, fc 20..20000 Hz, Q 0.1..20,
all six types. Peak |coefficient| ≤ ~15.85 fits Q5.23 (±16).

### 2.7 Spectrum

Ring buffer 1024 entries of mono `(L_s16 + R_s16) << 5` (Q2.21; = average
`(L+R)/2 / 32768` in Q2.21). A tick counter advances with every emitted output
frame; on every 2400th frame (50 ms, 20 Hz) and if `CTRL[3]=1`:

- linearize ring oldest..newest starting at the next-write index (matching
  `SpectrumAnalyzer.Magnitudes` ordering), multiply by `hann1024[i]`
  (`sat24(round(mono*hann, 15))`);
- forward 1024-pt FFT (10 stages, 1/2 per stage -> `X/1024`);
- for `k=0..511`: `h = isqrt(re² + im²)`; `mag = clamp(round(h*131070/2^21), 0, 65535)`;
  `131070 = 2*65535` converts `X/1024` scaling to the CPU normalization
  `|X|/(1024/2)*65535`;
- bins copied to the read bank (double-buffered), `SPECTRUM_SEQ++`.

The ring and tick always advance while streaming; disabling the spectrum only
skips snapshots. Bin center frequency: `k * 46.875 Hz` (0..23953 Hz).
First snapshot at the 2400th output frame (needs 2816 input frames from a
clean reset).

### 2.8 Registers and control semantics in the model

`Model` mirrors the contract register semantics:

- `NewModel()`: CTRL=0, DENOISE_STRENGTH=0, BLOCK_FRAMES=240, identity coefs,
  all streaming state zero, `CAPABILITIES=0` (ASR tap not implemented in the
  reference).
- `WriteCtrl(v)`: applies `CTRL[7]` soft reset first, then stores bits
  `[6:0]`; bit6 is masked out (capabilities 0); bit5 transitions start/abort
  learning (see §2.5); bit5 completion auto-clears.
- `SoftReset()`: clears streaming state (input buffer re-primed with 384
  zeros, OLA, STFT frame index, vocal smoothing, denoise profile/accum/PSD/
  smoothing, biquad states, spectrum ring/bins/seq/tick, progress, error
  sticky) and clears CTRL[5]; keeps CTRL[0..4,6], DENOISE_STRENGTH,
  BLOCK_FRAMES, BIQUAD_COEF.
- `ProcessFrames(in []Frame) []Frame`: returns frames produced, independent of
  chunking (1-frame chunks == arbitrary chunks == single block, bit-exact).
  With `CTRL[0]=0` it consumes nothing and returns nil.
- `ReadStatus()`, `NoiseReady()`, `NoiseLearning()`, `NoiseLearnProgress()`
  (375 held after completion, accumulated count frozen on abort),
  `SpectrumSeq()`, `SpectrumBins()`, `DenoiseStrength()`, `BlockFrames()`,
  `Stages()`.
- `SetDenoiseStrength(v)` clamps to 0..32768; `SetBlockFrames(v)` clamps to
  1..240; `SetBiquadStage(s)`/`SetBiquadStages` mask coefficients to signed
  28-bit.

Example:

```go
m := hwdspmodel.NewModel()
m.SetBiquadStages(hwdspmodel.IdentityStages())
m.SetDenoiseStrength(16384) // 0.5
m.WriteCtrl(hwdspmodel.CtrlEnable | hwdspmodel.CtrlVocal | hwdspmodel.CtrlDenoise | hwdspmodel.CtrlNoiseLearn)
out := m.ProcessFrames(inFrames) // frames as []hwdspmodel.Frame{L,R int16}
```

## 3. PL implementation notes (Vitis HLS generated IP)

Implementation route: the DSP algorithm core is written in Vitis HLS C++
(`ap_fixed` / `hls::stream` / `hls::task`), built with
`vitis-run --mode hls` / `v++ --mode hls` (csim/csynth/export IP, reproducible
Tcl scripts checked in), and integrated in the Vivado BD as a generated IP. A
thin SystemVerilog wrapper may adapt the AXI4-Lite/AXI4-Stream contract
registers and streams to the IP; the algorithm body is HLS C++, not hand-written
algorithm RTL. `hw-dsp-hls` owns the C++ core + csim, `hw-dsp-hls-ip` owns the
contract wrapper + HLS project/Tcl + IP export, and `hw-dsp-hls-bd` owns the BD.

Target `xc7z020clg400-2`, single 100 MHz clock. All numbers below are the
original **static estimates** for the microarchitecture/resource budget, not
synthesis results; actual HLS csynth and Vivado implementation reports
supersede them.

### 3.1 Timing budget

One hop = 128 stereo frames at 48 kHz = 2.667 ms = **266,667 cycles @ 100 MHz**.
Per hop the core must run:
- 2 forward + 2 inverse 512-pt FFTs,
- vocal + denoise over 257 bins x 2 channels (with iterative divide/sqrt),
- OLA and biquad over 128 output frames,
- amortized 1024-pt spectrum FFT every 18.75 hops (2400 output frames).

Estimated cycles with a single shared butterfly engine and sequential
arithmetic units:

| Work item | Cycles (estimate) |
|---|---|
| 512-pt FFT (2304 butterflies x ~6 cycles incl. pipeline/address) | ~14k |
| 4 x 512-pt FFT per hop | ~56k |
| 1024-pt spectrum FFT (5120 butterflies x ~6), per hop amortized (/18.75) | ~1.7k |
| Vocal per hop: 257 bins x (~divider 50 + mult/round 10) | ~15k |
| Denoise per hop: 2x257 bins x (divider 50 + sqrt 25 + mults) | ~45k |
| Biquad: 128 frames x 60 mults (single shared 32x28 engine, ~2 cycles) | ~15k |
| OLA/window/FIFO/control | ~8k |
| **Total** | **~140k of 266k (~52%)** |

Comfortable margin; even with a fully sequential single multiplier the
pipeline meets real-time with ~2x headroom. The streaming interfaces decouple
bursts: input ring buffer and output FIFO absorb the bursty per-hop compute.

### 3.2 Shared time-multiplexed FFT engine

One radix-2 DIT butterfly unit serves forward L/R, inverse L/R (512) and the
spectrum FFT (1024):

- **Storage**: 512 x 48-bit dual-port BRAM per channel for the STFT spectra
  (re,im in Q2.21): "L RAM" and "R RAM". For the spectrum FFT a separate
  1024 x 48-bit working RAM (or reuse a dual-bank arrangement of the same
  memory; needs 1024 deep). The spectrum runs infrequently (~1 per 18.75
  hops), so it can time-share the FFT butterfly with a separate buffer.
- **Load path**: window multiply (`24x16`), bit-reverse address permutation
  applied when writing the initial buffer (address bit-reversal counter) so no
  separate permutation pass is needed. For 512 the twiddle index is `2k`
  (stride), for 1024 `k`; ROM is a single 1024x36-bit (re,im) table.
- **Butterfly**: read a and b (2 cycles from BRAMs), twiddle ROM read
  pipelined; complex multiply = 4 real `24x18` multiplies (can use 4 DSP48 in
  parallel or 1 DSP over 4 cycles), round/shift 16 with saturation to 24-bit;
  then `a±t`, optional right shift 1 with rounding (forward all stages,
  inverse stages 3/5/7/9 — a small stage counter drives the shift enable),
  saturate 24-bit, write back.
- **Scheduling**: per hop order: forward L -> forward R -> vocal (in-place on
  L/R RAMs) -> denoise/learning (in-place) -> inverse L -> inverse R ->
  OLA/window/emit. A simple FSM sequences these phases with a `busy` flag;
  the input ring buffer collects samples while the FSM works and `s_axis_tready`
  deasserts if it fills.
- **Twiddle/window ROMs**: `twRe/twIm` 1024 entries x 18 bits = 36.9 kbit (1
  BRAM36); Hann windows 512 + 1024 (store N/2+1 half-wave entries, mirror on
  read, or full tables 1536 x 15 bits = 23 kbit, 1 BRAM36). Values must be
  copied from `tools/hwdspmodel/tables.go` (verified by `TestTablesMatchFormulas`).

### 3.3 Other arithmetic blocks

- **Vocal**: per bin, convert M/S, squares (24x24 -> 48-bit), `Pwr` round
  shift 14, 32-bit unsigned divider (43-bit numerator / 33-bit denominator,
  bit-serial ~48 cycles) for the raw mask; floor/weight multiply (17x17) with
  round; smoothing (2 multiplies by constants 39322/26214 + add + shift 16);
  output multiply 24x17 with round. `prev[k]` in 257x17 bits (LUTRAM or
  BRAM18). Tables `vocalFloorQ16/vocalWeightQ16` 257x17 bits each (ROM/LUT).
- **Denoise**:
  - accumulator RAM: 2 x 257 x 48-bit (1 BRAM36: 512x72 can hold one channel;
    use 1024x48? 514x48 = 24.7 kbit fits 512x72 not enough depth (514 > 512);
    use 1024x36? 48-bit needs 2x 1024x18/36 -> 1 BRAM36 as two 512x48 blocks
    using 2 BRAM18? Simplest: 2 x (256+1) x 48 across 2 BRAM36 or pack 48-bit
    into 3 18-bit; budget 1-2 BRAM36). The implementation can also store accumulator in
    2 x 1024x36 (channel+bin address) = 2 BRAM36 if simpler.
  - PSD RAM 2 x 257 x 32-bit (~16.4 kbit, 1 BRAM36); pow RAM likewise (1
    BRAM36). Both are 514 x 32; use 1024 x 32 = 32.8 kbit = 1 BRAM36 each
    when addressed as `{ch, k}`.
  - divider (33-bit numerator x 33-bit denominator for alpha*psd/(p+1), or
    49/33) and integer sqrt (33-bit radicand, restoring, 17 cycles + rounding)
    as sequential units shared across bins.
  - Gain multiply 24x17 with round, apply to bin k and 512-k.
- **Biquad**: 6 stages x 2 channels DF2T, 64-bit state registers (12 x 2 x 64
  = 1536 FF). A single time-multiplexed `32x28` multiplier (3-4 DSP48 or
  LUT) runs 5 mults per stage per channel = 60 mults/sample; at ~2 cycles per
  mult this is ~120 cycles/sample, 128 samples per hop = ~15k cycles, well
  inside budget. (Or 12 parallel 2-multiply engines if preferred: 24 DSP.)
  Product shift by 23 with round, saturate 32-bit for `y`, 64-bit accumulate
  for `n1,n2`.
- **OLA/window**: two OLA RAMs/shift registers 512 x 26-bit per channel; the
  Hann multiply is 24x16. OLA add saturating 26-bit. Output gain multiply by
  `699051` (20-bit) then round shifts.
- **Spectrum**: ring 1024 x 24-bit; bins double buffer 2 x 512 x 16-bit;
  magnitude: 48-bit squares/sum, isqrt (48-bit -> 24-bit), multiply by 131070
  and round shift 21, clamp to 65535.
- **Counters**: 48-bit accumulators exact widths as in the table above.

### 3.4 Memory / DSP / logic budget (estimate, xc7z020)

| Resource | Estimate | Share of 140 BRAM36 / 220 DSP / 53k LUT |
|---|---|---|
| Twiddle ROM (1024 x 36b) | 1 BRAM36 | |
| Hann ROM (512 + 1024, half-wave or full) | 1 BRAM36 | |
| STFT spectral RAM L + R (2 x 512 x 48b) | 2 BRAM36 | |
| Spectrum FFT working RAM (1024 x 48b) | 1 BRAM36 (or share with spectrum ring) | |
| Input ring buffer (1024 x 32b packed) | 1 BRAM36 | |
| OLA buffers (2 x 512 x 26b; 512x72 config = 1 BRAM36) | 1 BRAM36 | |
| Spectrum ring (1024 x 24b) | 1 BRAM36 | |
| Spectrum bins double buffer (2 x 512 x 16b) | 1 BRAM36 | |
| Noise accumulators (2 x 257 x 48b) | 2 BRAM36 | |
| Noise PSD (2 x 257 x 32b) + pow (2 x 257 x 32b) | 2 BRAM36 | |
| Output FIFO (512 x 32b; min 256 frames) | 1 BRAM36 | |
| Vocal prev / small tables (LUTRAM or BRAM18) | 0-1 BRAM36 | |
| **Total BRAM36** | **~14-16** | **~11%** |
| FFT butterfly complex mult (4 x 24x18) | 4 DSP48 | |
| Window / OLA / vocal / denoise / spectrum multipliers (shared) | 6-10 DSP48 | |
| Biquad shared 32x28 multiplier | 3-4 DSP48 | |
| **Total DSP48** | **~15-20** (≤ 30 with parallel biquad) | **~7-14%** |
| Control FSMs, address generators, dividers, sqrt, FIFOs control, registers | ~6k-12k LUT, ~6k-10k FF | **~12-23% LUT** |

The design is small relative to xc7z020; `audio_ctrl` and the existing BD use
almost nothing, so no floorplanning/pblock concerns at 100 MHz. Timing risk is
low: all multipliers registered, BRAM read latency pipelined; the 48/33
divider and isqrt are bit-serial.

### 3.5 AXI4-Stream backpressure and buffering

- **Input**: `s_axis_tready` = `CTRL[0] && (input ring buffer occupancy < 1024
  frames)`. While a hop's compute burst runs (~140k cycles worst case <
  266k budget), incoming frames accumulate in the ring buffer; tready stays 1
  unless the FSM overruns. When tready=0 the AXI DMA MM2S stalls the stream
  (AXI backpressure), no data loss. `s_axis_tlast` ignored.
- **Output**: OLA emits a burst of 128 frames per hop. Output FIFO depth ≥ 256
  frames (recommend 512 frames = 2 KB, 512 x 32-bit in one BRAM36). Before
  emitting a hop the FSM waits until FIFO free space ≥ 128; if not, it delays
  the OLA frame completion, which eventually fills the input ring and
  deasserts `s_axis_tready`. This guarantees zero overflow with arbitrary
  downstream stalls (AXI DMA S2MM backpressure via `m_axis_tready`).
- `m_axis_tvalid` stays asserted with stable `tdata`/`tlast` until handshake.
  `m_axis_tlast` = 1 on the 128th, 256th, ... emitted frame (hop boundary).
- Output FIFO read and biquad/spectrum run on the consumer side: a captured
  OLA hop is pushed through biquad + S16 clamp + spectrum ring before entering
  the output FIFO (or biquad on the FIFO read side, one sample per accepted
  beat; either way must keep the same order/state). Recommended: process the
  128-frame hop (biquad + clamp + spectrum) and push into the output FIFO in
  one pass; then output FIFO only holds final S16 frames.
- **Soft reset**: synchronous clear of all pointers/FSMs/state; `tvalid`
  deasserts, FIFO emptied, input ring reset; `s_axis_tready=0` while reset.
- **CTRL changes**: mode bits sampled per STFT frame; enable=0 forces
  `s_axis_tready=0` and stops new frames (in-flight hop completes/emits or is
  held; state retained).

### 3.6 AXI4-Lite slave

- 32-bit data, 12+ bit address (64 KB decode), independent AW/W channels with
  WSTRB merged, write commit when both present, OKAY responses.
- `CTRL[7]` W1P self-clears; `STATUS` bits combinational/registered per
  contract; `SPECTRUM` reads select the read bank; `SPECTRUM_SEQ` updates
  atomically with the bank swap.
- Reads/writes to unmapped offsets: read 0, ignore writes.
- `CAPABILITIES[0]` = 1 only if the optional ASR tap stream is implemented.

### 3.7 Optional ASR tap

Implementing `m_axis_asr` doubles the STFT/OLA/vocal/denoise state for a
second context (estimated +6-8 BRAM36, +~50k cycles/hop worst case; still
fits) and requires wiring a second AXI DMA (or shared stream routing) in BD.
Given the cost, **v1 reference sets `CAPABILITIES[0]=0` and software keeps the
CPU DSP for the ASR vocal source**. If the PL implementation implements it,
follow contract §10 and set `CAPABILITIES[0]=1`. Do not implement partially.

### 3.8 Verification plan for HLS / Vivado

The original RTL/XSim-only plan is replaced by HLS csim/csynth gates plus
Vivado PL verification:

- HLS csim (`hw-dsp-hls`) reads each `.vec` file
  (`hardware/sim/hwdsp/vectors/`), writes config registers (`coefs`,
  `strength`, `ctrl`), feeds input frames with the chunking per `chunks` when
  present, and compares the output window
  `[output_start, output_start+output_frames)` bit-exactly against `[OUTPUT]`.
  For `spectrum.vec`, check `SPECTRUM_SEQ==1` then compare 512 `SPECTRUM`
  words against `[SPECTRUM]`. For `noise_learn_denoise.vec`, check
  `STATUS.noise_ready=1` and `NOISE_LEARN_PROGRESS=375` at the end.
- PL protocol verification (HLS IP + thin wrapper, in Vivado simulation where
  needed): drive AXI4-Lite config, stream input frames on `s_axis` (random or
  fixed `tready` backpressure, chunking per `chunks` when present), collect
  `m_axis` frames with random stalls, and compare the output window
  `[output_start, output_start+output_frames)` bit-exactly against `[OUTPUT]`;
  for `spectrum.vec` wait for `SPECTRUM_SEQ==1` then compare the 512
  `SPECTRUM` words.
- Pass criteria: zero frame mismatches, exact spectrum bins, exact seq; HLS
  csynth/IP export and Vivado synthesis/implementation timing gates must pass
  (WNS ≥ 0, no unconstrained internal endpoints).
- Additional protocol checks: AXI4-Lite unmapped read/write, WSTRB, soft
  reset clears state and preserves config, enable=0 stops tready/tvalid,
  tlast on hop boundaries, backpressure with `m_axis_tready` held low for
  > 1000 cycles without loss.

## 4. Software integration (`hw-dsp-sw`)

Contract §6 and §7 are normative. Package split: the Go hardware driver
package lives in `internal/hwdsp` (`regs.go`, `bus.go`, `mapping.go`, mmap /
`/dev/audio_dma` access, owned by `hw-dsp-sw`); the fixed-point reference model
and vector generator in this task live in `tools/hwdspmodel` (no overlap;
both agree on Q5.23 coefficients and `OutputFramesAvailable(N)`).
Implementation checklist:

1. `audio_dma` kernel module + recipe under `linux/image/meta-audio/`; coherent
   64 KB buffer, `mmap`, `ioctl` for physical base/size.
2. `audio-noded` hardware backend: `mmap` `/dev/mem` for registers, detect
   `ID`/`VERSION`, implement prime/steady/flush chunking using
   `OutputFramesAvailable(N) = 128*max(0, floor(N/128)-3)`, poll DMA status
   with bounded timeout, map CONFIG (vocal/denoise/biquad/stages/strength/
   noise learn) to registers, poll `SPECTRUM_SEQ` at the existing spectrum
   packet cadence, map `STATUS` bits to protocol flags (`FlagNoiseReady`,
   `FlagNoiseLearning`, `FlagHWReady=1<<8`, `FlagHWActive=1<<9`) and fallback
   to the existing CPU DSP on any failure. With the protocol's 240-frame
   audio chunks: first two chunks (480 frames) have no output and are MM2S
   only; afterwards each 240-frame chunk releases 128 or 256 output frames
   per `OutputFramesAvailable(N)` (7x256 + 1x128 per 8 chunks), so S2MM
   lengths alternate 128/256 as tracked by the driver.
3. Flags `--dsp-hw auto|off`, `--hw-dsp-base`, `--hw-dma-base`, `--hw-dma-dev`.
4. Unit tests against a fake register/DMA bus (no `/dev/mem`).
5. Derive biquad coefficients with the same RBJ formulas quantized to Q5.23
   (`hwdspmodel.DesignCoefs` or equivalent); `denoise_strength` u8 (0..100) ->
   `round(v*32768/100)` (clamped 32768).

`FlagHWAccel` semantics: CONFIG `flags` bit4 requests HW (`flagMask` becomes
`0..31`); old clients without the bit always get CPU DSP. STATUS bits 8/9
report readiness/active use of the HW backend.

## 5. Client (`hw-dsp-client`)

- Add a "FPGA 硬件加速（板端 DSP）" toggle (board mode only; disabled with hint
  in local mode), persist in settings/localStorage, include `FlagHWAccel` in
  CONFIG flags.
- Display HW ready/active/fallback badge from STATUS `FlagHWReady` (bit8),
  `FlagHWActive` (bit9); when HW was requested but not active, show a
  non-blocking fallback notice; keep existing controls unchanged.

## 6. Golden vectors (`hardware/sim/hwdsp/vectors/`)

Format and per-vector descriptions: `hardware/sim/hwdsp/vectors/README.md`.
Total size ~163 KB (8 `.vec` files).

| Vector | Config | Input | Expected output window |
|---|---|---|---|
| `silence` | all blocks enabled (0x1F), identity EQ, no profile | 1152 zero frames | 768 zero frames |
| `bypass` | enable only | 1408 frames, LCG seed 5 amp 20000 | 1024 frames (STFT/OLA unity) |
| `vocal_mix` | enable + vocal | 1408 frames: center 1 kHz 11000 + center 110 Hz 9000 + side 2 kHz 7000 | 1024 frames |
| `vocal_colocated` | enable + vocal | 1408 frames: 500 Hz center 3500 + side 6500; 6 kHz center 4500 + side 6500 (phase 0.3) | 1024 frames |
| `biquad_chain` | enable + biquad, 6-stage chain (HP200, LP3400, LowShelf120+12, PEQ2500+5, PEQ500-3, HP80) | 1408 frames: 2500 Hz 19000 + 200 Hz 6000 + 1 kHz 4000 (phase 0.7) + LCG seed 31 amp 600 | 1024 frames (includes S16 clipping) |
| `spectrum` | enable + spectrum | 2816 frames: 1 kHz 12000 + 3 kHz 6000 + side 250 Hz 4000 | 512 frames from 1920 + 512 spectrum bins, seq 1 |
| `noise_learn_denoise` | enable + denoise + noise learn, strength 16384 | LCG seed 2027 amp 6000, 49152 frames | 1024 frames from 47616 (first denoised hops); profile ready, progress 375 |
| `stream_chunks` | enable + vocal + biquad (HP80, PEQ2500+5, LP6000) | 1408 frames: center 600 8000 + side 900 6000 + center 2500 5000, chunks `7,37,128,1,256,240,355,128,256` | 1024 frames |

Output is always content-aligned (`output[n]` corresponds to input `n`); the
512-frame pipeline latency is the number of input frames needed to release
output hop `c` (input hop `c+3`).

### Regeneration

```pwsh
# verify (bit-exact against committed vectors + all model tests)
go test ./tools/hwdspmodel

# regenerate all hardware/sim/hwdsp/vectors/*.vec (only after an intended,
# contract-approved model change; review the diff and the vector notes)
go test ./tools/hwdspmodel -run TestVectors -update
```

`TestVectors` fails if committed files deviate from the model output, differ
from the vector definitions, or exceed 200 KB total. `TestVectorProperties`
checks semantic expectations (silence zeros, vocal floor/removal, biquad
clipping, spectrum peak bin 21, noise reduction RMS ratio ~0.79, chunking
invariance). `TestFixedVsFloatSNR` reports fixed-vs-float SNR; `CompareSNR`
in `compare.go` is reusable by software tests.

## 7. Verification evidence (this task)

Run on the worktree (`go 1.26.4`):

```
go test ./tools/hwdspmodel        -> ok (all tests pass)
go test ./internal/... (scoped) -> existing packages unaffected (no existing files modified)
```

Fixed-vs-float SNR (`TestFixedVsFloatSNR`):

| Path | SNR | max abs error |
|---|---|---|
| bypass (STFT/OLA) | 89.5 dB | 1 LSB |
| vocal (mix) | 78.4 dB | 3 LSB |
| vocal co-located | 70.5 dB | 1 LSB |
| biquad 6-stage chain (ideal float coefficients) | 73.8 dB | 5 LSB |
| denoise after 375-frame learn | 71.4 dB | 2 LSB |

Direct biquad chain vs float64: max diff ~0.93 LSB; identity biquad vs
bypass: 0 LSB (bit-exact). Denoise RMS ratio after learning at strength 0.5:
0.794. Spectrum fixed vs float: max bin difference 1. The 24-bit STFT fixed
path is itself accurate to < 1 LSB S16 for bypass; human-audible differences
between CPU float and HW fixed are at or below -70 dBFS.

Gates and what was **not** run here (static spec/model scope):

- *Static check*: contract/register/format consistency with draft and with
  `hw-dsp-bd`'s `audio_bd.tcl` addresses; `go test ./tools/hwdspmodel`; Go
  build of `internal/...`.
- *Simulation*: **not run** (no HLS toolchain or Vivado/PL simulation in this
  task; the HLS/Vivado workers own HLS csim and PL verification against these
  vectors).
- *Synthesis/implementation/timing*: **not run** (no Vivado MCP session
  available in this task; resource numbers are static estimates).
- *Board bring-up*: **not run**.
- Skills read for this step: `skill://ax7z020` (board/clock facts: non-B,
  FCLK0 100 MHz, xc7z020 resources), `skill://zynq-edf-board-flow` (stage
  matrix: PL changes -> rebuild XSA/SDT/machine/image; parameterization;
  gates), `skill://vivado-spec-generator` (functional contracts, source
  separation; no Vivado MCP was available, so no `design_spec.json`/audit was
  produced here — the BD worker owns the block design). No MCP tools were
  invoked by this task.

## 8. Handoff summary

- **hw-dsp-hls / hw-dsp-hls-ip**: implement `audio_dsp_top` as a Vitis HLS C++
  core + exported IP per contract §1-§5 and §3 PL implementation notes; a thin
  SystemVerilog wrapper adapts the AXI4-Lite/AXI4-Stream contract; bit-exact
  against `hardware/sim/hwdsp/vectors/*.vec`; keep top ports `s_axi_*`,
  `s_axis_*`, `m_axis_*` (and interfaces) as in `audio_bd.tcl`;
  `CAPABILITIES[0]=0` unless the optional ASR tap context is fully implemented.
- **hw-dsp-hls-bd / hw-dsp-bd**: `audio_dsp_top` @ `0x40010000` (64 KB), AXI
  DMA @ `0x40020000` (simple mode, 32-bit, no SG), `MM2S->s_axis`,
  `m_axis->S2MM`, PS7 `S_AXI_HP0`, all clocks FCLK0 100 MHz, shared reset;
  rebuild XSA/SDT/machine/image afterwards.
- **hw-dsp-sw**: `/dev/audio_dma` + `audio-noded` hardware backend with the
  chunking/prime/flush recipe (§4), flags and fallback; protocol bits are on
  `main`. Package ownership: `internal/hwdsp` (driver: regs/bus/mmap/
  `/dev/audio_dma`); reference model: `tools/hwdspmodel` (this task).
- **hw-dsp-client**: toggle + HW badge (board mode only), CONFIG `FlagHWAccel`.
