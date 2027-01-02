# Contract: HW DSP Accelerator `audio_dsp_top` (AXI4-Stream + AXI DMA, v1.0)

**Feature**: `001-audio-studio` | **Date**: 2027-01-02 | **Status**: final (supersedes draft v0.3)
**Owner**: `hw-dsp-spec` | **Consumers**: `hw-dsp-hls`, `hw-dsp-hls-ip`, `hw-dsp-sw`, `hw-dsp-client`, `hw-dsp-bd`

Normative contract for the PL audio DSP accelerator. The reference model
`tools/hwdspmodel` and the golden vectors `hardware/sim/hwdsp/vectors/*.vec` are
part of this contract: the PL implementation (Vitis HLS generated IP + thin
wrapper) must reproduce the vector outputs bit-exactly.
Board facts: AX7Z020 non-B (AC7Z020, `xc7z020clg400-2`), FCLK0 100 MHz (§ax7z020).

## 1. Architecture

Data plane = AXI4-Stream frames + Xilinx AXI DMA (direct register mode, no SG).
Control/config/spectrum = AXI4-Lite. No AXI-Lite PCM windows. The existing CPU
Go DSP (`internal/dsp`) stays untouched as runtime fallback.

```
s_axis (32-bit frames) -> audio_dsp_top -> m_axis (32-bit frames)
                              |  ^
                              v  |
                   AXI4-Lite  s_axi (0x4001_0000, 64 KB)  <- PS M_AXI_GP0
                   AXI DMA @0x4002_0000 (MM2S->s_axis, S2MM<-m_axis), ctrl via AXI4-Lite
                   AXI DMA master -> PS S_AXI_HP0 -> DDR
```

Top `audio_dsp_top` is a Vitis HLS C++ generated IP (algorithm core) plus a thin
SystemVerilog wrapper that adapts the AXI4-Lite/AXI4-Stream contract; one clock
`s_axi_aclk` = FCLK_CLK0 100 MHz (same clock for all AXI/AXIS interfaces; AXI
DMA data/stream clocks also 100 MHz), active-low reset `s_axi_aresetn` from
the shared `proc_sys_reset`.

Ports:

| Group | Ports | Notes |
|---|---|---|
| AXI4-Lite slave | `s_axi_*` (32-bit data, 12-bit or wider byte address; 64 KB decode) | control/status/spectrum; base `0x40010000` |
| AXI4-Stream slave | `s_axis_tdata[31:0]`, `s_axis_tvalid`, `s_axis_tready`, `s_axis_tlast` | from AXI DMA MM2S; `tlast` ignored by the core |
| AXI4-Stream master | `m_axis_tdata[31:0]`, `m_axis_tvalid`, `m_axis_tready`, `m_axis_tlast` | to AXI DMA S2MM; `tlast` = last frame of each 128-frame hop |
| Optional ASR tap stream | `m_axis_asr_*` | present only if `CAPABILITIES[0]=1` (§11) |
| Optional IRQ | `irq_out` | unused by the driver (polling); BD may leave unconnected |

No PL external pins and no XDC changes beyond the existing `audio_ctrl.xdc`.

## 2. AXI4-Stream frame semantics

- One beat = one stereo frame, 32-bit, no `tkeep` (always 4 valid bytes).
- `tdata[15:0] = L` (S16, two's complement), `tdata[31:16] = R` (S16).
  `int16(tdata[15:0])`, `int16(tdata[31:16])`.
- Handshake is standard AXI4-Stream (`tvalid && tready`). No frames are ever
  dropped, repeated or reordered.
- `s_axis_tlast`: ignored by the core (software/source may assert it per DMA
  transfer). Frame count is the only packet framing.
- `m_axis_tlast`: asserted exactly on the last frame of every emitted 128-frame
  output hop (frame indices 127, 255, ... of the output stream since reset).
  Software DMA chunks MUST be a multiple of 128 frames (512 bytes) so that
  S2MM packet boundaries coincide with DMA lengths.
- Backpressure: the core stalls `s_axis_tready` whenever its input buffer is
  full (including while output is backpressured); it never overflows and never
  sets error on backpressure. `m_axis_tvalid` is held until accepted. The AXI
  DMA MM2S/S2MM channels propagate this naturally.

### Latency and frame accounting

- STFT frame 512, hop 128, Hann (periodic), zero-phase reconstruction. Content
  alignment: output frame `y[n]` corresponds to `P(x)[n]` (same index, zero
  phase OLA); processing lookahead uses input up to `n + 256`.
- Output hop `c` (frames `128c .. 128c+127`) is emitted only after input hop
  `c+3` has been accepted: 4-hop = **512-frame latency**.
- Total output frames after `N` input frames since reset (enable=1):
  `O(N) = 128 * max(0, floor(N/128) - 3)`. (N=512 -> 128; N=1024 -> 640;
  N=1408 -> 1024.)
- Once primed, each 128 input frames yields 128 output frames.
- Buffer state persists across enable toggles and CTRL mode changes until soft
  reset (`CTRL[7]`). Enable=0: input is not consumed (`s_axis_tready=0`), no
  output, state untouched.
- Flush: after the last real input frame, feed 512 zero frames and discard the
  trailing zeros to recover the pipeline tail (see §6.3).

## 3. Processing chain (per STFT frame, in order)

1. **Analysis**: 512-sample Hann window, 32-bit forward FFT per channel.
2. **Vocal extraction** if `CTRL[1]`: `M=(L+R)/2`, `S=(L-R)/2`,
   `raw = clamp((|M|^2-|S|^2)/(|M|^2+|S|^2), 0, 1)`,
   `target = max(raw, floor[k]) * lowCutWeight[k]`,
   `floor[k] = 0.70 * band(k)` with band smoothly ramping 100-200 Hz, 1 in
   200-4000 Hz, fading 4000-4800 Hz; `lowCutWeight[k] = smoothstep((f_k-70)/(180-70))`,
   `f_k = k*93.75 Hz`; `sm = 0.6*prev[k] + 0.4*target`; output `M*sm`
   duplicated to L and R (conjugate mirror written).
3. **Noise learning / denoise**:
   - If noise learning is active (`CTRL[5]=1`): accumulate per-channel power
     `|X|^2` of bins 0..256 (after vocal), count frames; denoise is NOT applied
     while learning. When 375 frames are accumulated: average -> PSD profile,
     `noise_ready=1`, learning stops, `CTRL[5]` auto-clears, smoothing state
     resets. The completing frame is not denoised; the next frame is.
   - Else if `CTRL[2] && noise_ready`: per channel, per bin `k=0..256`:
     smooth power `P = 0.6*Pprev + 0.4*|X|^2` (first frame after reset/profile:
     `P=|X|^2`); `g = max(sqrt(max(1 - alpha*N/(P+1LSB), 0)), 0.1)` with
     `alpha = DENOISE_STRENGTH/32768`; multiply bins `k` and `512-k` by `g`.
4. **Synthesis**: fixed inverse FFT, Hann window, overlap-add (gain 32/3).
5. **Biquad EQ** if `CTRL[4]`: 6 cascaded DF2T stereo stages (coefs from
   `BIQUAD_COEF`; reset = identity b0=1.0).
6. **Clamp to S16** (`round`, saturate -32768..32767).
7. **Spectrum** if `CTRL[3]`: final S16 output mono mix is pushed continuously;
   every 2400 output frames (20 Hz nominal) a 1024-point Hann FFT snapshot is
   computed, `SPECTRUM` double-buffer swapped and `SPECTRUM_SEQ` incremented.

`CTRL[1..4]` changes take effect starting with the next STFT frame.

## 4. AXI4-Lite register map (`audio_dsp_top` base `0x40010000`, 64 KB)

32-bit registers, byte offsets. Unmapped reads return 0, writes ignored,
responses OKAY, `WSTRB` respected on writes (byte-granular where meaningful; on
write to CTRL the merged 32-bit value is applied).

| Offset | Name | Access | Reset | Description |
|---|---|---|---|---|
| `0x0000` | ID | RO | `0x48574453` | ASCII "HWDS" |
| `0x0004` | VERSION | RO | `0x00010000` | v1.0 |
| `0x0008` | CTRL | RW | `0x00000000` | see below |
| `0x000C` | STATUS | RO | `0x00000000` | see below |
| `0x0010` | DENOISE_STRENGTH | RW | `0` | unsigned Q15 `0..32768` = alpha `0.0..1.0`; writes above 32768 clamp to 32768 |
| `0x0014` | BLOCK_FRAMES | RW | `240` | software DMA chunk hint, informational; writes clamp to `1..240`; not used by PL datapath |
| `0x0018` | NOISE_LEARN_PROGRESS | RO | `0` | frames accumulated in current/last learning session, `0..375`; holds 375 after completion; frozen on abort; cleared by new learning start or soft reset |
| `0x001C` | SPECTRUM_SEQ | RO | `0` | increments on each spectrum snapshot (mod 2^32); cleared by soft reset |
| `0x0020..0x0097` | BIQUAD_COEF | RW | identity | 6 stages x 5 coefs; stage `s` coef `c` at `0x0020 + (s*5 + c)*4`, order `b0,b1,b2,a1,a2`; signed Q5.23 in bits `[27:0]` (sign-extended; upper 4 bits ignored). Reset: `b0=0x00800000` (Q5.23 1.0 = 1<<23; earlier `0x00080000` was a typo), all others 0 |
| `0x0098` | CAPABILITIES | RO | 0 or 1 | bit0: ASR tap context (`m_axis_asr`) implemented; other bits 0 |
| `0x009C` | reserved | RO | 0 | reads 0 |
| `0x3000..0x37FF` | SPECTRUM | RO | 0 | 512 x 32-bit; word `k` = `{16'b0, magnitude[k]}` (unsigned 16-bit) of the last completed snapshot; double-buffered (never torn mid-snapshot); word k at `0x3000 + 4k` |

### CTRL (`0x0008`)

| Bit | Name | Semantics |
|---|---|---|
| 0 | enable | 1 = streaming active (accept `s_axis`, emit `m_axis`). 0 = idle: `s_axis_tready=0`, `m_axis_tvalid=0`, state retained |
| 1 | vocal_enable | apply vocal extraction (step 3.2) |
| 2 | denoise_enable | apply spectral subtraction when noise profile ready (and not learning) |
| 3 | spectrum_enable | enable spectrum snapshots at the 2400-output-frame boundary |
| 4 | biquad_enable | 0 = bypass biquad (states frozen); 1 = run 6-stage chain |
| 5 | noise_learn_enable | writing 0->1: clear profile/accumulators/smoothing, start 375-frame learning, progress=0. 1->1 no effect. 1->0 during learning: abort, clear profile/accumulators, `noise_ready=0`, progress frozen at accumulated count. Auto-cleared by hardware on completion (375 frames) |
| 6 | asr_tap_enable | optional; only effective (and readable) if `CAPABILITIES[0]=1`; ignored/reads 0 otherwise |
| 7 | soft_reset | W1P, reads 0. Clears streaming state, input/output buffers, STFT/OLA state, vocal smoothing, biquad states (coefs kept), noise profile/accumulators/learning, noise smoothing, spectrum ring/snapshot/`SPECTRUM_SEQ`, error sticky, `NOISE_LEARN_PROGRESS`, clears CTRL[5]. Preserves CTRL[0..4,6], DENOISE_STRENGTH, BLOCK_FRAMES, BIQUAD_COEF. Other bits in the same write are applied after the reset |
| 31:8 | reserved | read 0, ignored |

### STATUS (`0x000C`)

| Bit | Name | Semantics |
|---|---|---|
| 0 | stream_active | 1 when `CTRL[0]=1` |
| 1 | noise_ready | 1 when a learned noise PSD profile is installed |
| 2 | noise_learning | 1 while a 375-frame learning session is active |
| 3 | error_sticky | sticky error: internal arithmetic saturation (FFT/OLA/biquad) or internal fault; cleared only by soft reset. Advisory; the reference model does not raise it |
| 4 | input_ready | live `s_axis_tready` (0 when disabled or backpressured) |
| 5 | asr_tap_ready | optional; 1 when ASR tap stream is active, 0 if not implemented |
| 15:6 | reserved | 0 |
| 31:16 | debug | PL-defined debug state, 0 if unused; software ignores |

## 5. Fixed-point formats (normative; matches `tools/hwdspmodel` bit-exactly)

`round(x, s) = (x + 2^(s-1)) >> s` (arithmetic shift; round-half-up toward
+infinity); every stated saturation is applied after rounding.

| Quantity | Format | Range / notes |
|---|---|---|
| STFT/spectral sample | signed 24-bit Q2.21 (1.0 = 2^21) | saturate ±(2^23-1)/-2^23 |
| FFT twiddles | signed 18-bit Q2.16 (1.0 = 65536) | 1024-entry full circle; N=512 uses stride 2; forward uses `-sin`, inverse uses `+sin` |
| Hann window (512, 1024) | signed 16-bit Q1.15 | `min(32767, round((0.5-0.5cos(2*pi*i/N))*32768))` |
| Spectral power | unsigned 32-bit UQ4.28 (1.0 = 2^28) | `round((re^2+im^2)/2^14)`, saturate `0xFFFFFFFF` |
| Vocal mask / target / smoothing | unsigned 17-bit UQ1.16 (1.0 = 65536) | |
| Denoise gain | unsigned 17-bit UQ1.16 | min 6554 (=0.1) |
| DENOISE_STRENGTH | unsigned Q15 0..32768 | alpha = strength/32768 |
| Noise accumulators | unsigned 48-bit UQ20.28 | sum of up to 375 UQ4.28 powers |
| OLA accumulator | signed 26-bit Q4.21 (1.0 = 2^21) | saturate ±(2^25-1)/-2^25 |
| Biquad data | signed 32-bit Q8.24 (1.0 = 2^24) | saturate to int32 |
| Biquad coefficients | signed 28-bit Q5.23 (1.0 = 2^23) in low 28 bits of 32-bit reg | covers +24 dB shelf (max coeff ~A^2=15.85 < 16) |
| Biquad state | signed 64-bit, units 2^-47 (Q23.47) | products <= 2^58, states < 2^60, no overflow |
| S16 PCM | int16 | clamp after `round` |

### STFT windowing / OLA

- Input conversion: `x_q = int32(S16) << 6` (Q2.21; -32768 -> -2^21).
- Analysis window: `xw = sat24(round(x_q * hann512[i], 15))`.
- Overlap-add: `yw = sat24(round(y_q * hann512[i], 15))`;
  `ola[i] = sat26(ola[i] + yw)`. After emitting `ola[0..127]` (frames >= 4),
  shift both OLA arrays left by 128 and zero the last 128 entries.
- Output sample: `v = round(ola[j] * 699051, 16)` (Q4.21 normalized output;
  `699051 = round((32/3)*2^16)` compensates inverse scale 1/16 and COLA gain
  2/3).
  - Biquad bypass: `S16 = clamp16(round(v, 6))`.
  - Biquad enabled: `q = satI32(v << 3)` (Q8.24), chain, then
    `S16 = clamp16(round(y, 9))`.
- Input buffer: 384-zero prefill, then 128 input frames per STFT frame; OLA
  emits nothing for the first 3 frames, 128 frames from frame 4 onward.

### FFT (shared radix-2 DIT, in-place, bit-reversed input)

- Butterfly with twiddle `(wr, wi)`:
  `tr = sat24(round(br*wr - bi*wi, 16))`, `ti = sat24(round(br*wi + bi*wr, 16))`
  (`b` = second half operand, `a` = first half).
- Forward (N=512 STFT, N=1024 spectrum): every stage `a' = sat24(round(a + t, 1))`,
  `b' = sat24(round(a - t, 1))` (1/2 per stage => output = `X/N`).
- Inverse (N=512 only): conjugate twiddles; stages 1,2,4,6,8 unscaled
  (`sat24(a ± t)`); stages 3,5,7,9 scale by 1/2
  (`sat24(round(a ± t, 1))`); total inverse scale 1/16. Combined with the
  forward 1/512 this gives `y = xw/16` before the OLA gain.
- Spectrum FFT (N=1024): forward only, 10 stages.

### Vocal mask (UQ1.16)

- Tables `vocalWeightQ16[257]`, `vocalFloorQ16[257]` are generated from the
  formulas in §3 and checked into `tools/hwdspmodel/tables.go`:
  `vocalWeightQ16[k] = round(smoothstep((k*93.75-70)/110)*65536)`;
  `vocalFloorQ16[k] = round(0.70*band(k)*65536)`;
  `band = smoothstep((f-100)/100)` for `f<200`, 1 for `200<=f<=4000`,
  `1-smoothstep((f-4000)/800)` for `f>4000`.
- `pm, ps` UQ4.28 from `M` and `S` (24-bit Q2.21 each; `M=round((L+R)/2)`,
  `S=round((L-R)/2)` in Q2.21).
- `raw = 0` if `pm <= ps` else `min(floor((pm-ps)*2^16 / (pm+ps+1)), 65536)`.
- `floored = max(raw, vocalFloorQ16[k])`;
  `target = floored` if `vocalWeightQ16[k]==65536` else
  `round(floored * vocalWeightQ16[k] / 2^16)`.
- `sm = clamp(round((39322*prev + 26214*target)/2^16), 0, 65536)`;
  `prev[k]=sm`.
- `out_re = sat24(round(M_re*sm, 16))`, `out_im` likewise; write same to L,R
  bins k=0..256 and conjugate `-out_im` to bins 512-k (k=1..255). Bins 0 and
  256 are written as computed (no mirror).
- Weight at bin 1 (93.75 Hz) is 7846; bins >= 2 are 1.0. Full floor 45875 for
  bins 3..42; partial at bins 2 and 43..51; 0 at bin 0, bin 1 and bins >= 52.

### Denoise

- Power per bin: `Pwr(re,im) = satU32(round((re^2+im^2)/2^14))` (UQ4.28).
- Learning: `accum[ch][k] += Pwr`; `progress = accumN`; at `accumN == 375`:
  `psd[ch][k] = satU32((accum + 187) / 375)`, accumulators cleared, accumN=0,
  `ready=1`, `learning=0`, smoothing cleared (`haveP=0`, pow=0), CTRL[5]=0.
- Apply (`denoise_enable && ready && !learning`), per channel, `k=0..256`:
  - `p = Pwr(re[k], im[k])`
  - if `haveP`: `p = satU32(round((39322*pow[ch][k] + 26214*p)/2^16))`;
    `pow[ch][k] = p`
  - `an = satU32(round(strength * psd[ch][k] / 2^15))`
  - `den = p + 1`; `frac = 0` if `an >= den` else
    `min(floor((den - an)*2^16 / den), 65536)`
  - `g = min(isqrt(frac << 16), 65536)`; if `g < 6554` then `g = 6554`
    (`isqrt` = floor square root)
  - `re[k] = sat24(round(re[k]*g, 16))`; `im[k]` likewise; for `1<=k<=255`
    also apply same `g` to bins `512-k` (`re[512-k]`, `im[512-k]`).
  - After both channels: `haveP = 1`.
- `haveP` is shared by both channels (primed together), matching `internal/dsp`.

### Biquad (per sample, per channel, stages 0..5)

```
acc = x*B0 + s1
y   = satI32(round(acc, 23))          // Q8.24 output, int32
n1  = x*B1 - A1*y + s2
n2  = x*B2 - A2*y
s1, s2 = n1, n2                       // 64-bit signed, units 2^-47
x_next = y
```
Identity reset (`b0 = 1<<23`) reproduces bypass exactly (verified).

### Spectrum (UQ4.28 not used; output uint16 bins)

- Mono: `mono_q = int32(int32(L_s16) + int32(R_s16)) << 5` (Q2.21).
- Ring: 1024 entries; oldest-to-newest linearization starts at the next write
  index after the last pushed sample.
- On the 2400th output frame (and every 2400 thereafter): if `CTRL[3]=1`,
  `xw[i] = sat24(round(mono[i] * hann1024[i], 15))`, 1024-point forward FFT,
  for `k=0..511`:
  `h = isqrt(re[k]^2 + im[k]^2)` (exact 48-bit sum, floor sqrt);
  `mag = clamp(round(h*131070, 21), 0, 65535)`.
  (`131070 = 2*65535`, compensating the 1/1024 forward scaling.)
- The ring and 2400-frame tick always advance while streaming; snapshots are
  only taken when `CTRL[3]=1`.

### Reset / noise timing invariants

- Reset state = zero streaming state, zero profile, identity coefficients,
  `CTRL=0`, `DENOISE_STRENGTH=0`, `BLOCK_FRAMES=240`, spectrum zero/seq 0.
- Learning one profile consumes exactly 375 STFT frames = 375*128 = 48000
  input frames (1.0 s at 48 kHz). The 375th frame is processed when input
  frame 47999 is accepted; the first denoised STFT frame is the 376th, which
  (with 512-frame latency) produces output hop 372 (output frames
  47616..47743). Golden vector `noise_learn_denoise` stores output frames
  47616..48639.

## 6. AXI DMA (`0x40020000`, 64 KB) and Linux/Go driver interface

Integration: Xilinx AXI DMA IP, **simple (direct register) mode, no scatter
gather**, 32-bit datapath, memory-mapped registers at `0x40020000` on the
`M_AXI_GP0` control interconnect; `M_AXI_MM2S`/`M_AXI_S2MM` master through the
interconnect to PS7 `S_AXI_HP0` (DDR); stream ports: `M_AXIS_MM2S` ->
`audio_dsp.s_axis`, `audio_dsp.m_axis` -> `S_AXIS_S2MM`. All clocks =
FCLK_CLK0 100 MHz; DMA resets from the shared `proc_sys_reset`. Buffers live
in DDR and must be 32-bit aligned; transfer lengths are multiples of 4 bytes
(one frame each). `tlast`: MM2S asserts on the last beat; the core ignores it;
S2MM consumes core `m_axis_tlast` (one per 128-frame hop).

Register offsets used by the Go driver (PG021 standard layout, direct mode):

| Offset | Register | Key bits |
|---|---|---|
| `0x00` | MM2S_DMACR | bit0 `RS` (run/stop); bit2 `Reset` (soft reset, if supported by IP version); bit12 `IOC_IrqEn`, bit13 `Dly_IrqEn`, bit14 `Err_IrqEn`; `[23:16]` `IRQThreshold`, `[31:24]` `IRQDelay` (driver may leave IRQ disabled = 0) |
| `0x04` | MM2S_DMASR | bit0 `Halted`, bit1 `Idle`, bit4 `DMAIntErr`, bit5 `DMASlvErr`, bit6 `DMADecErr`, bit12 `IOC_Irq`, bit13 `Dly_Irq`, bit14 `Err_Irq` |
| `0x18` | MM2S_SA | source physical address (32-bit DDR) |
| `0x28` | MM2S_LENGTH | bytes to read; writing a non-zero length starts the transfer (0 = invalid) |
| `0x30` | S2MM_DMACR | same layout as MM2S_DMACR |
| `0x34` | S2MM_DMASR | same layout as MM2S_DMASR |
| `0x48` | S2MM_DA | destination physical address (32-bit DDR) |
| `0x58` | S2MM_LENGTH | bytes to write; writing a non-zero length arms the receive transfer |

(Reserved SG offsets `0x08..0x14`, `0x38..0x44` and MSB registers `0x1C`,
`0x4C` are unused; 32-bit addresses.)

### 6.1 Kernel buffer `/dev/audio_dma`

Module `audio_dma` (recipe `linux/image/meta-audio/recipes-kernel/audio-dma/`,
`inherit module`, autoload) allocates a contiguous DMA-coherent region (e.g.
64 KB: 4 input slots + 4 output slots of 4 KB each = 1024 frames per slot),
exposes it via `mmap` (uncached/coherent mapping; no cache maintenance needed)
and `ioctl` to query physical base addresses and sizes. Character device
`/dev/audio_dma`.

### 6.2 Driver programming sequence (per chunk)

1. One-time: `mmap` `/dev/audio_dma`, `mmap` `/dev/mem` for `0x40010000` and
   `0x40020000` (each 64 KB), verify `ID==0x48574453`, `VERSION==0x00010000`.
2. Session start: write `CTRL[7]=1` (soft reset), then write config in order:
   `BIQUAD_COEF` (30 words), `DENOISE_STRENGTH`, `CTRL` with desired mode bits
   (keep `CTRL[0]=1`). Start noise learning by writing `CTRL[5]=1` with the
   mode bits; poll `STATUS[1]` (`noise_ready`) / `NOISE_LEARN_PROGRESS`
   (expected 375 at ~1.0 s after the first input frames).
3. DMA channel setup: `MM2S_DMACR = 1` (RS=1, interrupts disabled),
   `S2MM_DMACR = 1`.
4. Per transfer: choose a chunk length `L` that is a multiple of 128 frames
   (512 bytes); recommended `L = 256` frames (1024 B) or `512` frames
   (2048 B); buffer slots are 4 KB. Write input chunk into coherent buffer
   slot; `MM2S_SA = srcPhys`; `S2MM_DA = dstPhys`; write `S2MM_LENGTH = 4*L`
   first, then `MM2S_LENGTH = 4*L`; poll `MM2S_DMASR` and `S2MM_DMASR` until
   `Idle=1` (bounded timeout, e.g. 20 ms) and no error bits (4,5,6);
   read output chunk from the coherent slot.
5. Prime/flush (§6.3), spectrum read (§6.4).
6. On any error/timeout/status inconsistency: stop channels
   (`DMACR=0`), write `CTRL[7]=1`, clear HW flags and fall back to the CPU DSP
   for the session (do not retry forever).

### 6.3 Latency alignment recipe (prime/flush)

Output content is index-aligned with input (`y[k]` = processed `x[k]`) and
appears 512 frames later in the input timeline at hop granularity (§2).

- **Prime**: before sending real audio, feed 512 zero frames (e.g. one
  512-frame chunk = 2048 B, or 2 x 256-frame chunks) through MM2S; the
  pipeline produces the 512 output frames belonging to the zero prefix (they
  are consumed/discarded by the driver, not sent to the client). This keeps
  real-time latency at 512 frames (10.67 ms) and gives a clean startup.
- **Steady state**: use chunk length `L` = multiple of 128 frames. Feed input
  chunk `k` and drain the available output; with `L=256` frames and a 512-frame
  prime, each input chunk after the first pair yields exactly one output chunk.
  The general invariant: never request an S2MM length larger than
  `O(N) - consumed` where `N` = total input frames accepted since reset
  (§2 formula).
- **Flush** (end of session / STOP): feed 512 zero frames after the last real
  input and read the remaining outputs; the last 512 output frames are the
  pipeline tail/zeros and are dropped. Then stop channels and soft reset.
- **240-frame protocol chunk schedule** (as implemented by the
  `hw-dsp-sw` driver): the first two 240-frame chunks (480 input frames)
  release no outputs (`O(480)=0`) — issue MM2S only. From the third 240-frame
  chunk on, each input chunk releases 128 or 256 output frames according to
  `OutputFramesAvailable(N)`: over every 8 chunks, seven release 256 frames
  and one releases 128 (average 240). The driver must program each S2MM
  transfer with the exact available count (S2MM lengths alternate 256/128,
  never a fixed 240) or repack into 128-aligned chunks.
- If a non-128-aligned chunk (e.g. 240 protocol frames = 960 B) is used, the
  driver must track `O(N)` and split S2MM transfers accordingly; deriving
  aligned 128/256-frame chunks internally is simpler and recommended.

### 6.4 Spectrum polling

- Read `SPECTRUM_SEQ`; when it changed, read the 512 words at `0x3000..0x37FF`
  (snapshot is double-buffered; re-read if `SPECTRUM_SEQ` changes during the
  512-word read). Emit at the existing SPECTRUM packet cadence (50 ms) using
  the latest snapshot (`seq` unchanged -> resend same bins, matching CPU
  path's 20 Hz update of the analyzer while packets go out at 50 ms).
  Note protocol packets are 50 ms while the hardware snapshot period is 50 ms
  (20 Hz); the existing server pushes at `spectrumIntervalMs = 50` ms; software
  maps each packet to the newest hardware snapshot.
- `SPECTRUM_SEQ` resets to 0 on soft reset.

### 6.5 `audio-noded` integration

- Flags: `--dsp-hw auto|off` (default `auto`; `off` forces CPU DSP),
  optional `--hw-dsp-base` (default `0x40010000`), `--hw-dma-base` (default
  `0x40020000`), `--hw-dma-dev` (default `/dev/audio_dma`).
- Hardware backend is used only when: client CONFIG has `FlagHWAccel` set,
  `--dsp-hw != off`, register ID/VERSION match, `/dev/audio_dma` and DMA are
  usable, and the hardware pipeline accepts the configuration (all features in
  the config supported; ASR tap only if `CAPABILITIES[0]=1` or software keeps
  the CPU path for that edge case). Otherwise the existing CPU DSP path runs
  unchanged and HW flags are cleared.
- Noise learning maps 1:1: CONFIG `noise_learn` start -> write `CTRL[5]=1`;
  `STATUS.noise_ready`/`NOISE_LEARN_PROGRESS` -> STATUS `FlagNoiseReady` /
  `FlagNoiseLearning`; `noise_learn` cancel -> write `CTRL[5]=0`.
- Biquad mapping: CONFIG `Stage[]` (type enum 0..5, fc_hz, q, gain_db) designed
  with the same RBJ formulas and quantized with `hwdspmodel.DesignCoefs` (Q5.23);
  stages beyond `eq_stages` are identity. `denoise_strength` u8 0..100 maps to
  Q15 `alpha*32768` (note: protocol u8 percent and hardware Q15 alpha must be
  converted consistently; fixed model uses Q15).
- Spectrum: `SPECTRUM` packet `magnitude[512]` filled from the hardware
  snapshot; clipping counters are not available from HW (software may report 0).
- All failures fall back transparently to the CPU DSP; HW status flags in the
  audio STATUS packet reflect the actually running path.

## 7. Protocol flag extension (ZAS1 v1, backward compatible)

Values are already present on `main` in `internal/protocol` (`a21cdc2`); this
contract references them, do not change bits:

- CONFIG `flags` bit4 = `FlagHWAccel` (`1 << 4`): client requests the board to
  use the FPGA DSP accelerator for this session. Valid `flags` mask becomes
  `0..31` (`bits 0..4`). Cleared/absent = CPU DSP (old clients unaffected).
- STATUS `flags` bit8 = `FlagHWReady` (`1 << 8`): hardware DSP is present and
  usable (ID/VERSION verified, DMA/buffer available). bit9 = `FlagHWActive`
  (`1 << 9`): the current session is actually processed by the hardware
  pipeline. If hardware fails after starting, both flags clear and the CPU DSP
  resumes (visible to the client).
- STATUS bit1 `noise_ready`, bit2 `noise_learning`, bit5 `denoise_active`,
  bit6 `vocal_active`, bit7 `asr_active` keep their meaning and reflect the
  active (HW or CPU) backend.
- Client: add "FPGA 硬件加速（板端 DSP）" toggle (board mode only; disabled with
  hint in local mode), persist in settings, include `FlagHWAccel` in CONFIG;
  show HW ready/active/fallback badge derived from `FlagHWReady` /
  `FlagHWActive` in STATUS; if `FlagHWAccel` is requested but `FlagHWActive=0`
  after ACK, show fallback notice without failing the session.

## 8. Golden vectors and verification gates

- Reference model: `tools/hwdspmodel` (stdlib only). API: `NewModel`, `WriteCtrl`,
  `SetDenoiseStrength`, `SetBiquadStages`, `ProcessFrames`, `ReadStatus`,
  `NoiseLearnProgress`, `SpectrumSeq`, `SpectrumBins`, `SoftReset`; float
  comparison: `FloatRef`, `CompareSNR`, `DesignCoefs`, `QuantizeCoefs`.
- Package split: `tools/hwdspmodel` = this fixed-point reference model and
  golden-vector generator (`Model`, `FloatRef`, `CompareSNR`, `DesignCoefs`);
  `internal/hwdsp` = the Go hardware driver package owned by `hw-dsp-sw`
  (register definitions, bus abstraction, `/dev/mem` + `/dev/audio_dma`
  access). Both use the Q5.23 coefficient format and
  `OutputFramesAvailable(N) = 128*max(0, floor(N/128)-3)`; do not place
  reference-model files under `internal/hwdsp`.
- Golden vectors: `hardware/sim/hwdsp/vectors/*.vec` (format and per-vector
  descriptions in `hardware/sim/hwdsp/vectors/README.md`):
  `silence`, `bypass`, `vocal_mix`, `vocal_colocated`, `biquad_chain`,
  `spectrum`, `noise_learn_denoise`, `stream_chunks`.
- PL verification (`hardware/sim/hwdsp/`): HLS csim and/or the PL testbench
  drive AXI4-Lite config, stream input frames on `s_axis` (respecting
  `tready`), capture `m_axis` (respecting `tvalid`) and compare every output
  frame of the vector window bit-exactly, plus `SPECTRUM_SEQ` and the 512
  spectrum bins after the snapshot for the `spectrum` vector. Pass criterion:
  zero frame mismatches, exact spectrum words, `STATUS` bits (`noise_ready`,
  progress 375 for the noise vector).
- Software unit tests use a fake bus/DMA (no `/dev/mem`, no `/dev/audio_dma`).
  The software driver package `internal/hwdsp` owns register/bus/DMA mapping;
  the reference package `tools/hwdspmodel` owns the fixed-point model, float
  comparison and vector generator.
- Fixed-vs-float reference SNR (measured, see `docs/hw-dsp.md` §7): bypass
  89.5 dB, vocal 78.4 dB, vocal co-located 70.5 dB, biquad chain 73.8 dB,
  denoise after learn 71.4 dB.

## 9. Deviations from draft v0.3 (final decisions)

1. **CTRL[7] soft reset** clears streaming state/profiles/spectrum/status and
   clears CTRL[5]; it keeps CTRL[0..4,6], DENOISE_STRENGTH, BLOCK_FRAMES,
   BIQUAD_COEF. (Draft ambiguity "keeps config regs" resolved.)
2. **`audio_dsp_top` AXI-Lite offsets**: `0x009C` is reserved (reads 0), the
   optional "DMA_STATUS" debug register is removed (DMA status lives at the AXI
   DMA block `0x40020000`). `CAPABILITIES` at `0x0098` is the only info register.
3. **`NOISE_LEARN_PROGRESS`**: holds 375 after completion (draft: "learned
   frames 0..375"); frozen at accumulated count on abort; 0 after start/reset.
4. **Biquad coefficient format** is **Q5.23 signed 28-bit** in the low 28 bits
   of the 32-bit register (not 24-bit and not Q4.20). RBJ coefficients for
   +24 dB shelving reach A^2 = 15.85, requiring the ±16 range; Q5.23 resolution
   (2^-23) keeps fixed-vs-float SNR ~74 dB. Coefficient order per stage:
   `b0,b1,b2,a1,a2` (normalized `a0=1`). Reset = identity.
5. **Biquad data format** is **Q8.24 signed 32-bit** with 64-bit state (Q23.47).
   Q8.16 direct-form feedback noise was insufficient (~43 dB for 6 stages).
6. **Vocal tunings** finalized to match `internal/dsp` on branch
   `dsp-vocal-extraction`: low-cut smoothstep 70-180 Hz; mask floor
   `0.70*band(k)` with band smoothstep 100-200 Hz, 1 in 200-4000 Hz, fade
   4000-4800 Hz; 0.6/0.4 smoothing; `target = max(raw, floor[k])*lowCutWeight[k]`.
   (Draft said "150-4000 Hz floor 0.70" without edge fades; the branch's smooth
   edges are final and avoid hard bin discontinuities.)
7. **Fixed-point formats / FFT scaling** are now fully specified (§5):
   Q2.21 samples, Q2.16 twiddles (18-bit), forward 1/2-shift every stage,
   inverse shifts at stages 3/5/7/9, OLA gain 32/3, spectrum multipliers as
   listed. Draft left these open.
8. **Stream `tlast`**: `s_axis_tlast` ignored; `m_axis_tlast` asserted per
   128-frame hop; DMA chunk lengths must be multiples of 128 frames (512 B).
   (Draft said "tlast ignored or marks chunk end, optional".)
9. **Noise learning priority**: while learning, denoise is not applied
   (matches the CPU pipeline `if noiseLearn { accumulate } else if denoise`).
   The completing frame is not denoised.
10. **Denoise smoothing** uses shared `haveP` across both channels (matches
    `internal/dsp.DenoiseProcessor`), reset on profile completion/soft reset.
11. **Spectrum snapshot** is double-buffered with atomic swap; the analyzer
    ring always advances; snapshots occur on every 2400th output frame when
    `CTRL[3]=1`; `SPECTRUM_SEQ` increments per snapshot.
12. **ASR tap** is optional: `CAPABILITIES[0]=1` adds `m_axis_asr` and makes
    `CTRL[6]` effective; if `CAPABILITIES[0]=0` (reference model default,
    allowed PL implementation configuration) `CTRL[6]` reads 0, `STATUS[5]=0`
    and software keeps the CPU DSP for ASR vocal source.
13. **STATUS[4] input_ready** = live `s_axis_tready`; **STATUS[3]** defined as
    sticky internal-saturation/fault flag, cleared only by soft reset.
14. **DMA chunking & prime/flush**: explicit recipe and `O(N)` formula (§6.3);
    DMA register offsets fixed to PG021 direct-register layout.

## 10. ASR tap (optional; `CAPABILITIES[0]=1` only)

When implemented, `audio_dsp_top` adds a second AXI4-Stream master
`m_axis_asr` (32-bit, same packing with `L=R=mono S16` duplicated, `tlast` on
the last frame of each 128-frame hop). It carries the ASR tap stream:
STFT -> vocal (if `CTRL[1]`) -> denoise (if `CTRL[2]` and profile ready; shares
the learned PSD profile, has its own smoothing state) -> ISTFT/OLA -> clamp
S16, latency 512 frames, enabled by `CTRL[6]`. It has its own STFT/OLA/vocal
state reset by soft reset, does not participate in noise learning (learning
accumulates from the main context only), and shares the core's backpressure:
if the tap stream is enabled and backpressured, the core stalls input
identically to main-output backpressure. Software using ASR vocal source may
only use this path when `CAPABILITIES[0]=1`; otherwise fallback to CPU.

## 11. Integration (BD, owned by `hw-dsp-bd`)

- `audio_dsp_top` module reference at `0x40010000` (64 KB) on `M_AXI_GP0`
  (alongside `audio_ctrl` at `0x40000000`).
- AXI DMA at `0x40020000` (64 KB), simple direct-register mode, 32-bit data,
  no SG; `MM2S -> audio_dsp s_axis`, `audio_dsp m_axis -> S2MM`.
- Enable PS7 `S_AXI_HP0` (or HP1) for DMA DDR access through the AXI
  interconnect; 32-bit DMA data width is sufficient (the PS HP port is 64-bit;
  the interconnect handles width conversion).
- Clocks: FCLK_CLK0 = 100 MHz on all AXI/AXIS/DMA ports; shared
  `proc_sys_reset` active-low. No PL external pins, no XDC changes.
- Because PS7 HP port and the address map change, rebuild XSA -> SDT ->
  machine configuration -> image (`zynq-edf-board-flow` stages 1-5).

## 12. Not covered by this task

No Vivado HLS synthesis/IP export, Vivado synthesis/implementation, PL
simulation, or hardware bring-up in this deliverable (static spec + reference
model + golden vectors only). HLS csim/IP export, PL simulation pass, timing
closure and board acceptance belong to the subsequent `hw-dsp-hls` /
`hw-dsp-hls-ip` / `hw-dsp-hls-bd` / `hw-dsp-sw` gates.
