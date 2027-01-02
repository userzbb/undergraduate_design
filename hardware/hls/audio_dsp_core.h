// audio_dsp_core.h — Vitis HLS C++ core for the audio_dsp_top DSP chain.
//
// Contract: specs/001-audio-studio/contracts/hw-dsp.md (v1.0) and the
// bit-exact fixed-point reference tools/hwdspmodel. The core implements the
// complete per-hop DSP chain (STFT/FFT, vocal extraction, noise learning /
// denoise, inverse FFT + OLA, 6-stage biquad, S16 clamp, 1024-pt spectrum,
// sticky saturation flag). The AXI4-Lite register file, AXI4-Stream adapters
// and stream tlast/framing live in the surrounding wrapper (hw-dsp-hls-ip);
// this core is the synthesizable algorithm block.
//
// Invocation model (ap_ctrl_hs, one call per hop):
//   * Each call snapshots cfg_ctrl/cfg_strength/cfg_coef_s*/cfg_noise_learn.
//   * cfg_soft_reset=1: clear all streaming/DSP state and return (no stream
//     I/O). The wrapper keeps config registers; CTRL[5] must be cleared by
//     the wrapper on soft reset.
//   * cfg_hop_valid=0: apply config/learn-edge/soft-reset only and return
//     (lets the wrapper latch CTRL[5] 0->1 / 1->0 without a full hop).
//   * cfg_hop_valid=1 and cfg_ctrl[0]=1: consume exactly 128 input frames
//     from s_axis (blocking reads), run one STFT hop, emit 0 frames (first
//     3 hops after reset) or exactly 128 frames on m_axis with tlast on the
//     128th frame, and emit 512 spectrum bins on m_spec when a 2400-output-
//     frame snapshot completed during this hop.
//
// AXI4-Stream frame packing (both s_axis and m_axis, 32-bit):
//   tdata[15:0]  = L S16,  tdata[31:16] = R S16.
//   s_axis tlast is ignored. m_axis tlast is 1 on the last frame of each
//   128-frame output hop. tkeep/tstrb are unused (tie 0xF on input, 0xF on
//   output).
//
// m_spec (16-bit AXI4-Stream): emitted only when a spectrum snapshot is
//   taken (CTRL[3]=1 and the 2400-output-frame tick wraps). Exactly 512
//   beats in bin order k=0..511, tlast=1 on beat 511. The wrapper must
//   drain it into a shadow buffer and atomically swap banks + increment its
//   SPECTRUM_SEQ view on tlast (or use stat_spectrum_seq).
//
// Config port packing:
//   cfg_ctrl[0]=enable, [1]=vocal, [2]=denoise, [3]=spectrum, [4]=biquad
//   cfg_noise_learn = CTRL[5] level (edge-detected inside the core)
//   cfg_strength[15:0] = DENOISE_STRENGTH (Q15, clamped to 0..32768)
//   cfg_coef_s{0..5}[159:0] = 5 x 32-bit BIQUAD_COEF registers for stage s:
//       bits [31:0]=b0, [63:32]=b1, [95:64]=b2, [127:96]=a1, [159:128]=a2.
//     The core keeps the low 28 bits of each 32-bit word as signed Q5.23.
//
// Status outputs (registered, hold value between calls):
//   stat_noise_ready      STATUS[1]
//   stat_noise_learning   STATUS[2] (also CTRL[5] effective state; auto-clears
//                         with stat_learn_progress==375 at completion)
//   stat_learn_progress   NOISE_LEARN_PROGRESS (0..375)
//   stat_spectrum_seq     SPECTRUM_SEQ (increments per snapshot)
//   stat_error_sticky     STATUS[3] (OR of internal sat24/sat26/satI32 clamps;
//                         cleared by soft reset; model keeps 0)
//
// Wrapper integration note for CTRL[5]: the wrapper should drive
// cfg_noise_learn from its CTRL[5] register bit, read CTRL[5] back as
// stat_noise_learning, and clear its register bit to 0 after observing
// stat_learn_progress==375 && stat_noise_learning==0 (auto-clear), before
// the next core invocation. Writing CTRL[5] while it reads 0 is a 0->1 edge
// (new learning session); writing 0 while it reads 1 is an abort.

#ifndef HWDSP_AUDIO_DSP_CORE_H
#define HWDSP_AUDIO_DSP_CORE_H

#include "ap_int.h"
#include "ap_axi_sdata.h"
#include "hls_stream.h"

typedef ap_axis<32, 0, 0, 0> hwdsp_axis32_t;
typedef ap_axis<16, 0, 0, 0> hwdsp_axis16_t;

void audio_dsp_core(
    hls::stream<hwdsp_axis32_t> &s_axis,
    hls::stream<hwdsp_axis32_t> &m_axis,
    hls::stream<hwdsp_axis16_t> &m_spec,
    ap_uint<5> cfg_ctrl,
    ap_uint<1> cfg_noise_learn,
    ap_uint<16> cfg_strength,
    ap_uint<160> cfg_coef_s0,
    ap_uint<160> cfg_coef_s1,
    ap_uint<160> cfg_coef_s2,
    ap_uint<160> cfg_coef_s3,
    ap_uint<160> cfg_coef_s4,
    ap_uint<160> cfg_coef_s5,
    ap_uint<1> cfg_soft_reset,
    ap_uint<1> cfg_hop_valid,
    ap_uint<1> &stat_noise_ready,
    ap_uint<1> &stat_noise_learning,
    ap_uint<9> &stat_learn_progress,
    ap_uint<32> &stat_spectrum_seq,
    ap_uint<1> &stat_error_sticky);

#endif // HWDSP_AUDIO_DSP_CORE_H
