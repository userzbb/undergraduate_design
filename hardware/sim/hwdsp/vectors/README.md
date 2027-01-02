# `audio_dsp_top` golden vectors (`hwdsp-vector` v1)

Deterministic fixed-point vectors for the AXI4-Stream + AXI DMA DSP
accelerator. Expected outputs are **bit-exact** for the fixed-point reference
model in `tools/hwdspmodel`; the PL implementation (Vitis HLS C++ generated IP)
must match frame-for-frame and spectrum-word-for-spectrum-word (no tolerance is
applied to the fixed path). The float64 model
(`tools/hwdspmodel/floatref.go`) is only a fidelity reference: fixed-vs-float
SNR is ≥ 70 dB on all paths (bypass 89.5, vocal 78.4, co-located 70.5, biquad
chain 73.8, denoise 71.4 dB); S16 output differences are ≤ 5 LSB.

Contract: `specs/001-audio-studio/contracts/hw-dsp.md`.
Design/fixed-point details: `docs/hw-dsp.md`.

## Files

| File | Bytes | What it covers |
|---|---|---|
| `silence.vec` | ~7.5 KB | all blocks enabled on zeros: exact zero output, no divide-by-zero |
| `bypass.vec` | ~22.5 KB | enable only: STFT/OLA unity path (input vs output SNR 90 dB, ≤1 LSB) |
| `vocal_mix.vec` | ~22.5 KB | vocal: center 1 kHz passes, center 110 Hz low-cut, side 2 kHz removed |
| `vocal_colocated.vec` | ~22.5 KB | vocal mask floor: 500 Hz co-located → 0.70·M; 6 kHz co-located → suppressed |
| `biquad_chain.vec` | ~22.5 KB | 6-stage biquad chain with loud input (includes S16 clipping) |
| `spectrum.vec` | ~33 KB | 1024-pt spectrum snapshot (seq 1) at output frame 2400 + 512 output frames |
| `noise_learn_denoise.vec` | ~10 KB | 375-frame noise learn (completed at input 48000) then denoise strength 0.5; compact LCG input |
| `stream_chunks.vec` | ~22.5 KB | vocal + 3-stage EQ fed with an irregular chunk pattern |

Total ~163 KB. `tools/hwdspmodel/vectors_test.go` enforces the 200 KB budget and
fails if files deviate from the model.

## Format

UTF-8 text, line oriented. Header lines `key: value`, then optional sections
`[INPUT]`, `[OUTPUT]`, `[SPECTRUM]`.

Header keys (in this order):

| Key | Meaning |
|---|---|
| `name` | vector name (matches file name) |
| `ctrl` | 32-bit value written to `CTRL` (`0x0008`) after reset (hex); bit5 set starts noise learning |
| `strength` | `DENOISE_STRENGTH` (`0x0010`), 0..32768 |
| `coefs` | 30 hex words: 6 stages × `b0 b1 b2 a1 a2`, each signed 28-bit Q5.23 in the low 28 bits of the 32-bit register (`0x0020 + (stage*5+coef)*4`) |
| `input` | one of `file`, `zeros N`, `lcg SEED AMP N` |
| `output_start` | index of the first output frame stored in `[OUTPUT]` (0-based, counted from the first emitted frame after reset) |
| `output_frames` | number of output frames stored in `[OUTPUT]` |
| `spectrum_seq` | expected `SPECTRUM_SEQ` after the run; `0` = spectrum not checked (no `[SPECTRUM]` section) |
| `chunks` | optional list of input chunk sizes the model was fed (sum = input frames); purely a streaming/backpressure recipe, output is chunk-independent |
| `notes` | free text |

Sections:

- `[INPUT]` — present when `input: file`. Input frames as 32-bit packed beat
  words in hex, 8 per line:
  `word = uint32(uint16(L)) | uint32(uint16(R)) << 16` — i.e. exactly
  `s_axis_tdata` with `L` in bits [15:0], `R` in bits [31:16].
- `[OUTPUT]` — expected output frames in the same packed hex format (8 per
  line), `output_frames` words: output frame indices
  `[output_start, output_start + output_frames)`.
- `[SPECTRUM]` — present when `spectrum_seq > 0`: 512 hex words (16-bit,
  `0x0000..0xffff`) in order `SPECTRUM[0..511]`, 16 per line, matching the
  low 16 bits of the `SPECTRUM` register words at `0x3000 + 4k` after the run
  (last completed snapshot).

`input: lcg SEED AMP N` generator (identical in Go `hwdspmodel.LCGInput` and the
PL implementation/testbench):

```
state = SEED (uint32)
for each frame: L then R:
    state = state * 1664525 + 1013904223     (mod 2^32)
    s16   = int16(state >> 16)               (top 16 bits, signed)
    sample= int16((int32(s16) * AMP) >> 15)  (arithmetic shift right)
```

`input: zeros N` = N frames of `{L:0, R:0}`.

## Timing model used by the vectors

- Reset state (`SoftReset`/power-on): pipeline empty (input buffer pre-filled
  with 384 zeros), `CTRL=0`, identity biquad, no noise profile.
- After the vector's `ctrl`/config write, each input frame fed through
  `s_axis` (respecting `tready`) produces output according to
  `O(N) = 128 * max(0, floor(N/128) - 3)` frames after N inputs.
- Output is content-aligned (`out[k]` is the processed `x[k]`); hop `c` is
  emitted once input hop `c+3` has been accepted (512-frame latency).
- For hardware: after feeding the vector input, wait until
  `output_start + output_frames` frames have been emitted on `m_axis`;
  compare each captured frame from index `output_start` with `[OUTPUT]`.
  Frame counter starts at the first emitted frame after reset.
- DMA release schedule: `OutputFramesAvailable(N) = 128*max(0, floor(N/128)-3)`.
  With 240-frame protocol chunks the first two chunks (480 frames) produce no
  output (MM2S only); afterwards each 240-frame input chunk releases 128 or
  256 output frames (7x256 + 1x128 per 8 chunks), so the driver's S2MM length
  alternates 128/256 (see contract §6.3). This does not affect the vector
  output itself.
- For `spectrum.vec`: the model's `SPECTRUM_SEQ` reaches 1 on the 2400th
  output frame (input 2816 frames are needed for 2432 outputs); wait for
  `SPECTRUM_SEQ == 1` then read the 512 `SPECTRUM` words and compare with
  `[SPECTRUM]`.
- For `noise_learn_denoise.vec`: learning completes on STFT frame 375 (input
  frame 47999); the first denoised output content is output hop 372, i.e.
  output frames 47616..48639 (the stored window). At the end of the run
  `STATUS[1]` (`noise_ready`) must be 1, `STATUS[2]` 0, `NOISE_LEARN_PROGRESS`
  must read 375 and `CTRL[5]` must have auto-cleared.
- `stream_chunks.vec` lists the chunk boundaries the model was fed; in the PL
  implementation the same input stream with any `tvalid`/`tready` pattern
  (including backpressure) must produce the same output. `s_axis_tlast` is
  ignored by the core.

## Per-vector configuration notes

| Vector | `ctrl` | Active blocks | Input | Expected window |
|---|---|---|---|---|
| `silence` | `0x1F` | enable, vocal, denoise (no profile), spectrum, biquad (identity) | zeros × 1152 | frames 0..767 (all zero; 768 outputs) |
| `bypass` | `0x01` | enable | file × 1408 | frames 0..1023 |
| `vocal_mix` | `0x03` | enable, vocal | file × 1408 | frames 0..1023 |
| `vocal_colocated` | `0x03` | enable, vocal | file × 1408 | frames 0..1023 |
| `biquad_chain` | `0x11` | enable, biquad | file × 1408 | frames 0..1023 |
| `spectrum` | `0x09` | enable, spectrum | file × 2816 | frames 1920..2431 + spectrum (seq 1) |
| `noise_learn_denoise` | `0x25` | enable, denoise, noise learn (strength 16384) | lcg seed 2027 amp 6000 × 49152 | frames 47616..48639 |
| `stream_chunks` | `0x13` | enable, vocal, biquad (3 stages) | file × 1408 | frames 0..1023 |

Input tones are generated in Go with integer-centred S16 `round(A*sin(2π f n/48000 + φ))`;
the exact samples are stored in `[INPUT]`, so the testbench does not need a
sine generator.

## Regenerate / verify

```pwsh
# verify: bit-exact model output vs committed vectors, semantic properties,
# fixed-vs-float SNR, streaming/chunk equivalence
go test ./tools/hwdspmodel

# regenerate (only for an intended model/contract change; review git diff)
go test ./tools/hwdspmodel -run TestVectors -update
```

The model uses only integer arithmetic and checked-in lookup tables
(`tools/hwdspmodel/tables.go`), so vectors are reproducible across platforms.
`TestTablesMatchFormulas` verifies the tables against the formulas in
`docs/hw-dsp.md`; PL implementation ROMs/lookup tables (HLS C++ arrays/const
tables) must use the same values.
