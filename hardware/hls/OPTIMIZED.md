# G1 optimization log — `audio_dsp_core`

Component: `hardware/hls/audio_dsp_core.cpp` (top `audio_dsp_core`),
Vitis HLS 2026.2, xc7z020clg400-2, 10 ns clock. Criteria: hop latency
≤ 60k average / ≤ 100k worst snapshot hop, LUT/FF ≤ 25k, DSP ≤ 96,
BRAM ≤ 128 BRAM18, Fmax ≥ 110 MHz, bit-exact csim, unchanged ports.

| Attempt | csynth top latency (cycles) | LUT | FF | DSP | BRAM18 | Est. Fmax | Comments |
|---|---|---|---|---|---|---|---|
| 0 (baseline `d10f157`) | 12,179,296,354 (loop-bound overestimate; FFT 24.77M/instance) | 48,891 | 40,960 | 68 | 42 | 137 MHz | Auto-pipelined 48-step divider, in-place FFT with dynamic bounds, spectrum inside output loop |
| 1 | 7,303,455 overestimate; hop ≈ 153k | 19,690 | 16,112 | 68 | 42 | 139 MHz | Constant-trip flattened FFT loops, sequential divider/isqrt, control tests + docs; kept |
| 2 | 84,700 | 25,023 | 16,300 | 90 | 61 | 139.6 MHz | Ping-pong BRAM FFT, BIND_STORAGE, pipeline_loops=0 + explicit II=1 phase loops, phase-split vocal/denoise/spectrum, 1152 spectrum ring + snapshot after output loop, radix-4 shared units, unpipelined output loop (16-DSP biquad); kept |
| 3 (final) | 84,442 | 24,949 | 16,265 | 90 | 61 | 139.6 MHz | Removed unreachable denoise saturation clamps (an ≤ UQ4.28 max; isqrt result ≤ 65536); kept |

Key lessons:

- Vitis HLS 2026.2 ignores `#pragma HLS PIPELINE off` (reported as ignored /
  not implemented). Use `syn.compile.pipeline_loops=0` in the config and mark
  wanted loops explicitly. Without it the output loop auto-pipelined and
  biquad was replicated to 36 DSP / 6.9k LUT.
- `#pragma HLS PIPELINE II=1` inside inlined template functions is ignored;
  keep pipelines in non-inlined functions (`INLINE off`) or the top body.
- Ping-pong FFT needs two reads and two writes per butterfly per bank; the
  24-bit × 1024 true-dual-port BRAM mapping gives II=2 (`HLS 200-2199`
  resource conflict between the two stores). 9 stages × 256 × 2 ≈ 4.5k
  cycles per 512-pt FFT is within budget.
- Narrowing radix-4 divider/sqrt operands reduces LUT/FF; latency is linear in
  iteration count (2 cycles per radix-4 step at 10 ns), so phase splitting
  (pipelined mults/BRAM passes around sequential shared units) is what keeps
  the hop under the real-time budget.
- Spectrum snapshot must stay bit-exact with the ring contents at the exact
  2400th output frame; a 1024+128 ring lets the snapshot run after the fixed
  128-frame loop without any conditional heavy call inside the loop.

Verification per kept attempt: `hardware/rtl/hw_dsp/build_hls.ps1 -Flow all`
(csynth + IP export + csim) — final: csim `PASS (12/12)`, IP exported.
