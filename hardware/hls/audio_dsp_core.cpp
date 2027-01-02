// audio_dsp_core.cpp — Vitis HLS C++ implementation of the audio_dsp_top
// fixed-point DSP chain. Bit-exact against tools/hwdspmodel (contract
// specs/001-audio-studio/contracts/hw-dsp.md v1.0).
//
// See audio_dsp_core.h for the port contract and invocation model, and
// docs/hw-dsp-hls-core.md for the design notes, latency and csim evidence.

#include "audio_dsp_core.h"
#include "hwdsp_tables.h"

#include "ap_int.h"
#include "hls_stream.h"
#include <stdint.h>

// ---------------------------------------------------------------------------
// Constants (contract §3/§5)
// ---------------------------------------------------------------------------
static const int FRAME_SIZE   = 512;
static const int HOP          = 128;
static const int BINS         = FRAME_SIZE / 2 + 1; // 257
static const int SPEC_SIZE    = 1024;
static const int SPEC_BINS    = SPEC_SIZE / 2;      // 512
static const int SPEC_PERIOD  = 2400;               // output frames per snapshot
static const int BIQUAD_STAGES = 6;
static const int LEARN_FRAMES = 375;

static const int SAT24_MAX   = (1 << 23) - 1;
static const int SAT24_MIN   = -(1 << 23);
static const int SAT26_MAX   = (1 << 25) - 1;
static const int SAT26_MIN   = -(1 << 25);
static const long long SAT32_MAX = (1LL << 31) - 1;
static const long long SAT32_MIN = -(1LL << 31);
static const unsigned long long SATU32_MAX = 0xFFFFFFFFULL;

// ---------------------------------------------------------------------------
// Persistent state (cleared by reset_state / CTRL[7] soft reset)
// ---------------------------------------------------------------------------
static ap_int<24> g_inL[FRAME_SIZE];
static ap_int<24> g_inR[FRAME_SIZE];

static ap_int<24> g_lRe[FRAME_SIZE];
static ap_int<24> g_lIm[FRAME_SIZE];
static ap_int<24> g_rRe[FRAME_SIZE];
static ap_int<24> g_rIm[FRAME_SIZE];

static ap_int<26> g_olaL[FRAME_SIZE];
static ap_int<26> g_olaR[FRAME_SIZE];

static ap_uint<17> g_vocalPrev[BINS];

static ap_uint<48> g_dnAccum[2][BINS];
static ap_uint<32> g_dnPsd[2][BINS];
static ap_uint<32> g_dnPow[2][BINS];

static ap_int<64> g_bqS1[BIQUAD_STAGES][2];
static ap_int<64> g_bqS2[BIQUAD_STAGES][2];
static ap_int<28> g_bqCoef[BIQUAD_STAGES][5];

static ap_int<24> g_specRing[SPEC_SIZE];
static ap_int<24> g_specRe[SPEC_SIZE];
static ap_int<24> g_specIm[SPEC_SIZE];
static ap_uint<16> g_specBins[SPEC_BINS];

static int g_frameIdx;
static int g_specPos;
static int g_specTick;
static int g_accumN;
static ap_uint<1> g_dnReady;
static ap_uint<1> g_dnLearning;
static ap_uint<1> g_dnHaveP;
static ap_uint<9> g_learnProgress;
static ap_uint<32> g_specSeq;
static ap_uint<1> g_prevLearn;
static ap_uint<1> g_errSticky;

// ---------------------------------------------------------------------------
// Fixed-point helpers (match tools/hwdspmodel/fixed.go bit-exactly)
// ---------------------------------------------------------------------------

// round-half-up arithmetic right shift: (v + 2^(s-1)) >> s
static inline ap_int<64> rshift_round_s(ap_int<64> v, int s) {
#pragma HLS INLINE
    return (v + (ap_int<64>(1) << (s - 1))) >> s;
}

static inline ap_uint<64> rshift_round_u(ap_uint<64> v, int s) {
#pragma HLS INLINE
    return (v + (ap_uint<64>(1) << (s - 1))) >> s;
}

static inline ap_int<24> sat24(ap_int<64> v) {
#pragma HLS INLINE
    if (v > ap_int<64>(SAT24_MAX)) {
        g_errSticky = 1;
        return (ap_int<24>)SAT24_MAX;
    }
    if (v < ap_int<64>(SAT24_MIN)) {
        g_errSticky = 1;
        return (ap_int<24>)SAT24_MIN;
    }
    return (ap_int<24>)v;
}

static inline ap_int<26> sat26(ap_int<64> v) {
#pragma HLS INLINE
    if (v > ap_int<64>(SAT26_MAX)) {
        g_errSticky = 1;
        return (ap_int<26>)SAT26_MAX;
    }
    if (v < ap_int<64>(SAT26_MIN)) {
        g_errSticky = 1;
        return (ap_int<26>)SAT26_MIN;
    }
    return (ap_int<26>)v;
}

static inline ap_int<32> sat32(ap_int<64> v) {
#pragma HLS INLINE
    if (v > ap_int<64>(SAT32_MAX)) {
        g_errSticky = 1;
        return (ap_int<32>)(SAT32_MAX);
    }
    if (v < ap_int<64>(SAT32_MIN)) {
        g_errSticky = 1;
        return (ap_int<32>)(SAT32_MIN);
    }
    return (ap_int<32>)v;
}

static inline ap_uint<32> sat_u32(ap_uint<64> v) {
#pragma HLS INLINE
    if (v > ap_uint<64>(SATU32_MAX)) {
        return (ap_uint<32>)SATU32_MAX;
    }
    return (ap_uint<32>)v;
}

// clamp16: round-shifted value is already an ap_int<64>; saturate to S16.
static inline ap_int<16> clamp16(ap_int<64> v) {
#pragma HLS INLINE
    if (v > ap_int<64>(32767)) {
        return (ap_int<16>)32767;
    }
    if (v < ap_int<64>(-32768)) {
        return (ap_int<16>)(-32768);
    }
    return (ap_int<16>)v;
}

// Unsigned restoring division: quotient = floor(num / den), N = number of
// numerator bits (num < 2^N, den > 0). Sequential N-cycle shift/subtract.
template <int N>
static ap_uint<64> div_u_bits(ap_uint<64> num, ap_uint<64> den) {
#pragma HLS INLINE off
    ap_uint<64> q = 0;
    ap_uint<64> r = 0;
    ap_uint<64> ns = num << (64 - N);
    for (int i = 0; i < N; i++) {
#pragma HLS PIPELINE off
        r = (r << 1) | (ns >> 63);
        ns = ns << 1;
        if (r >= den) {
            r = r - den;
            q = (q << 1) | 1;
        } else {
            q = q << 1;
        }
    }
    return q;
}

// floor(num/den) clamped to 65536 (vocal raw mask and denoise frac).
// Assumes den > 0 and num < 2^48. Returns u17 (0..65536).
static ap_uint<17> div_clamp_q16(ap_uint<64> num, ap_uint<64> den) {
#pragma HLS INLINE off
    if (num >= (den << 16)) {
        return (ap_uint<17>)65536;
    }
    ap_uint<64> q = div_u_bits<48>(num, den);
    if (q > 65536) {
        q = 65536;
    }
    return (ap_uint<17>)q;
}

// floor(sqrt(x)) for 48-bit x; 24 iterative stages.
static ap_uint<24> isqrt48(ap_uint<48> x) {
#pragma HLS INLINE off
    ap_uint<64> rem = 0;
    ap_uint<64> res = 0;
    ap_uint<48> xs = x;
    for (int i = 0; i < 24; i++) {
#pragma HLS PIPELINE off
        rem = (rem << 2) | (ap_uint<64>)((xs >> 46) & 3);
        xs = xs << 2;
        ap_uint<64> trial = (res << 2) | 1;
        if (rem >= trial) {
            rem = rem - trial;
            res = (res << 1) | 1;
        } else {
            res = res << 1;
        }
    }
    return (ap_uint<24>)res;
}

// Pwr(re, im) = satU32(round((re^2 + im^2) / 2^14)), UQ4.28.
static ap_uint<32> power_q28(ap_int<24> re, ap_int<24> im) {
#pragma HLS INLINE
    ap_int<48> rr = re * re;
    ap_int<48> ii = im * im;
    ap_uint<64> sq = (ap_uint<64>)rr + (ap_uint<64>)ii;
    ap_uint<64> p = rshift_round_u(sq, 14);
    return sat_u32(p);
}

static ap_uint<17> smooth_mask(ap_uint<17> prev, ap_uint<17> cur) {
#pragma HLS INLINE
    ap_uint<16> kp = 39322;
    ap_uint<16> kc = 26214;
    ap_uint<34> p1 = kp * prev;
    ap_uint<34> p2 = kc * cur;
    ap_uint<64> v = (ap_uint<64>)p1 + (ap_uint<64>)p2 + (ap_uint<64>)32768;
    v = v >> 16;
    if (v > 65536) {
        v = 65536;
    }
    return (ap_uint<17>)v;
}

static ap_uint<32> smooth_power(ap_uint<32> prev, ap_uint<32> cur) {
#pragma HLS INLINE
    ap_uint<16> kp = 39322;
    ap_uint<16> kc = 26214;
    ap_uint<48> p1 = kp * prev;
    ap_uint<48> p2 = kc * cur;
    ap_uint<64> v = (ap_uint<64>)p1 + (ap_uint<64>)p2 + (ap_uint<64>)32768;
    v = v >> 16;
    return sat_u32(v);
}

static ap_uint<17> vocal_mask_q16(ap_uint<32> pm, ap_uint<32> ps, int k) {
#pragma HLS INLINE off
    ap_uint<17> raw = 0;
    if (pm > ps) {
        ap_uint<64> num = ((ap_uint<64>)(pm - ps)) << 16;
        ap_uint<64> den = (ap_uint<64>)pm + (ap_uint<64>)ps + 1;
        raw = div_clamp_q16(num, den);
    }
    ap_uint<17> m = raw;
    ap_uint<17> fl = (ap_uint<17>)HWDSP_VOCAL_FLOOR_Q16[k];
    if (m < fl) {
        m = fl;
    }
    ap_uint<17> w = (ap_uint<17>)HWDSP_VOCAL_WEIGHT_Q16[k];
    if (w >= 65536) {
        return m;
    }
    ap_uint<34> prod = m * w;
    ap_uint<64> r = rshift_round_u((ap_uint<64>)prod, 16);
    return (ap_uint<17>)r;
}

// ---------------------------------------------------------------------------
// FFT (shared radix-2 DIT, in-place, bit-reversed input order)
// ---------------------------------------------------------------------------
static inline int bitrev_idx(int x, int bits) {
#pragma HLS INLINE
    int r = 0;
    for (int b = 0; b < bits; b++) {
        r = (r << 1) | (x & 1);
        x = x >> 1;
    }
    return r;
}

template <int N>
static void fft_fixed(ap_int<24> re[N], ap_int<24> im[N], bool inverse) {
#pragma HLS INLINE off
    const int BITS = (N == 512) ? 9 : 10;
    // Bit-reversed input permutation (identical to the Go model).
    for (int i = 0; i < N; i++) {
        int j = bitrev_idx(i, BITS);
        if (j > i) {
            ap_int<24> tr = re[i];
            ap_int<24> ti = im[i];
            re[i] = re[j];
            im[i] = im[j];
            re[j] = tr;
            im[j] = ti;
        }
    }
    const int stride = 512 / (N / 2); // 512 -> 2, 1024 -> 1
    // Each stage has exactly N/2 butterflies; the flattened loop keeps a
    // constant trip count so HLS can schedule it with a known latency.
    const int NB = N / 2;
    int size = 2;
    for (int stage = 1; stage <= BITS; stage++) {
        int half = size >> 1;
        int step = N / size;
        bool shift = (!inverse) || (stage >= 3 && ((stage & 1) == 1));
        int start = 0;
        int j = 0;
        for (int bf = 0; bf < NB; bf++) {
            int idx = j * step * stride;
            ap_int<18> wr = (ap_int<18>)HWDSP_TWRE[idx];
            ap_int<18> wi = (ap_int<18>)HWDSP_TWIM[idx];
            if (!inverse) {
                wi = -wi;
            }
            int a = start + j;
            int b = a + half;
            ap_int<24> ar = re[a];
            ap_int<24> ai = im[a];
            ap_int<24> br = re[b];
            ap_int<24> bi = im[b];

            ap_int<64> tr = br * wr - bi * wi;
            ap_int<64> ti = br * wi + bi * wr;
            ap_int<24> trs = sat24(rshift_round_s(tr, 16));
            ap_int<24> tis = sat24(rshift_round_s(ti, 16));

            ap_int<64> ar64 = (ap_int<64>)ar;
            ap_int<64> ai64 = (ap_int<64>)ai;
            ap_int<64> tr64 = (ap_int<64>)trs;
            ap_int<64> ti64 = (ap_int<64>)tis;
            if (shift) {
                re[a] = sat24(rshift_round_s(ar64 + tr64, 1));
                im[a] = sat24(rshift_round_s(ai64 + ti64, 1));
                re[b] = sat24(rshift_round_s(ar64 - tr64, 1));
                im[b] = sat24(rshift_round_s(ai64 - ti64, 1));
            } else {
                re[a] = sat24(ar64 + tr64);
                im[a] = sat24(ai64 + ti64);
                re[b] = sat24(ar64 - tr64);
                im[b] = sat24(ai64 - ti64);
            }
            if (j == half - 1) {
                j = 0;
                start = start + size;
            } else {
                j = j + 1;
            }
        }
        size = size << 1;
    }
}

// ---------------------------------------------------------------------------
// Vocal extraction (bin 0..256 + conjugate mirror)
// ---------------------------------------------------------------------------
static void vocal_process() {
#pragma HLS INLINE off
    for (int k = 0; k < BINS; k++) {
        ap_int<24> lr = g_lRe[k];
        ap_int<24> li = g_lIm[k];
        ap_int<24> rr = g_rRe[k];
        ap_int<24> ri = g_rIm[k];
        ap_int<24> mr = sat24(rshift_round_s((ap_int<64>)lr + (ap_int<64>)rr, 1));
        ap_int<24> mi = sat24(rshift_round_s((ap_int<64>)li + (ap_int<64>)ri, 1));
        ap_int<24> sr = sat24(rshift_round_s((ap_int<64>)lr - (ap_int<64>)rr, 1));
        ap_int<24> si = sat24(rshift_round_s((ap_int<64>)li - (ap_int<64>)ri, 1));
        ap_uint<32> pm = power_q28(mr, mi);
        ap_uint<32> ps = power_q28(sr, si);
        ap_uint<17> target = vocal_mask_q16(pm, ps, k);
        ap_uint<17> sm = smooth_mask(g_vocalPrev[k], target);
        g_vocalPrev[k] = sm;
        ap_int<18> sm_s = (ap_int<18>)sm; // 0..65536 fits signed 18 bits
        ap_int<24> orv = sat24(rshift_round_s((ap_int<64>)(mr * sm_s), 16));
        ap_int<24> oiv = sat24(rshift_round_s((ap_int<64>)(mi * sm_s), 16));
        g_lRe[k] = orv;
        g_lIm[k] = oiv;
        g_rRe[k] = orv;
        g_rIm[k] = oiv;
    }
    for (int k = 1; k < FRAME_SIZE / 2; k++) {
        int j = FRAME_SIZE - k;
        ap_int<24> orv = g_lRe[k];
        ap_int<24> oiv = g_lIm[k];
        ap_int<24> noi = sat24(-(ap_int<64>)oiv);
        g_lRe[j] = orv;
        g_lIm[j] = noi;
        g_rRe[j] = orv;
        g_rIm[j] = noi;
    }
}

// ---------------------------------------------------------------------------
// Denoise / noise learning
// ---------------------------------------------------------------------------
static void denoise_reset_smoothing() {
#pragma HLS INLINE off
    for (int ch = 0; ch < 2; ch++) {
        for (int k = 0; k < BINS; k++) {
            g_dnPow[ch][k] = 0;
        }
    }
    g_dnHaveP = 0;
}

static void denoise_start_learning() {
#pragma HLS INLINE off
    for (int ch = 0; ch < 2; ch++) {
        for (int k = 0; k < BINS; k++) {
            g_dnAccum[ch][k] = 0;
            g_dnPsd[ch][k] = 0;
        }
    }
    g_accumN = 0;
    g_dnReady = 0;
    g_dnLearning = 1;
    denoise_reset_smoothing();
}

static void denoise_abort_learning() {
#pragma HLS INLINE off
    for (int ch = 0; ch < 2; ch++) {
        for (int k = 0; k < BINS; k++) {
            g_dnAccum[ch][k] = 0;
            g_dnPsd[ch][k] = 0;
        }
    }
    g_accumN = 0;
    g_dnReady = 0;
    g_dnLearning = 0;
    denoise_reset_smoothing();
}

static void denoise_accumulate_frame() {
#pragma HLS INLINE off
    for (int k = 0; k < BINS; k++) {
        ap_uint<48> pl = (ap_uint<48>)power_q28(g_lRe[k], g_lIm[k]);
        ap_uint<48> pr = (ap_uint<48>)power_q28(g_rRe[k], g_rIm[k]);
        g_dnAccum[0][k] = g_dnAccum[0][k] + pl;
        g_dnAccum[1][k] = g_dnAccum[1][k] + pr;
    }
    g_accumN = g_accumN + 1;
}

static void denoise_finish_learning() {
#pragma HLS INLINE off
    for (int ch = 0; ch < 2; ch++) {
        for (int k = 0; k < BINS; k++) {
            ap_uint<64> num = (ap_uint<64>)g_dnAccum[ch][k] + (ap_uint<64>)187;
            ap_uint<64> q = div_u_bits<42>(num, (ap_uint<64>)LEARN_FRAMES);
            if (q > (ap_uint<64>)SATU32_MAX) {
                q = (ap_uint<64>)SATU32_MAX;
            }
            g_dnPsd[ch][k] = (ap_uint<32>)q;
            g_dnAccum[ch][k] = 0;
        }
    }
    g_accumN = 0;
    g_dnReady = 1;
    g_dnLearning = 0;
    denoise_reset_smoothing();
}

static void denoise_apply_frame(ap_uint<16> strength) {
#pragma HLS INLINE off
    ap_uint<16> str = strength;
    if (str > (ap_uint<16>)32768) {
        str = (ap_uint<16>)32768;
    }
    for (int ch = 0; ch < 2; ch++) {
        for (int k = 0; k < BINS; k++) {
            ap_int<24> re = (ch == 0) ? g_lRe[k] : g_rRe[k];
            ap_int<24> im = (ch == 0) ? g_lIm[k] : g_rIm[k];
            ap_uint<32> p = power_q28(re, im);
            if (g_dnHaveP) {
                p = smooth_power(g_dnPow[ch][k], p);
            }
            g_dnPow[ch][k] = p;
            ap_uint<48> prod = str * g_dnPsd[ch][k];
            ap_uint<64> an64 = rshift_round_u((ap_uint<64>)prod, 15);
            if (an64 > (ap_uint<64>)SATU32_MAX) {
                an64 = (ap_uint<64>)SATU32_MAX;
            }
            ap_uint<64> den = (ap_uint<64>)p + 1;
            ap_uint<17> frac = 0;
            if (an64 >= den) {
                frac = 0;
            } else {
                ap_uint<64> num = (den - an64) << 16;
                frac = div_clamp_q16(num, den);
            }
            ap_uint<64> rad = ((ap_uint<64>)frac) << 16;
            ap_uint<24> g24 = isqrt48((ap_uint<48>)rad);
            ap_uint<64> g = (ap_uint<64>)g24;
            if (g > 65536) {
                g = 65536;
            }
            if (g < 6554) {
                g = 6554;
            }
            ap_int<18> gs = (ap_int<18>)g; // 6554..65536 fits signed 18 bits
            ap_int<24> re_o = sat24(rshift_round_s((ap_int<64>)(re * gs), 16));
            ap_int<24> im_o = sat24(rshift_round_s((ap_int<64>)(im * gs), 16));
            if (ch == 0) {
                g_lRe[k] = re_o;
                g_lIm[k] = im_o;
            } else {
                g_rRe[k] = re_o;
                g_rIm[k] = im_o;
            }
            if (k > 0 && k < FRAME_SIZE / 2) {
                int j = FRAME_SIZE - k;
                ap_int<24> rj = (ch == 0) ? g_lRe[j] : g_rRe[j];
                ap_int<24> ij = (ch == 0) ? g_lIm[j] : g_rIm[j];
                ap_int<24> rjo = sat24(rshift_round_s((ap_int<64>)(rj * gs), 16));
                ap_int<24> ijo = sat24(rshift_round_s((ap_int<64>)(ij * gs), 16));
                if (ch == 0) {
                    g_lRe[j] = rjo;
                    g_lIm[j] = ijo;
                } else {
                    g_rRe[j] = rjo;
                    g_rIm[j] = ijo;
                }
            }
        }
    }
    g_dnHaveP = 1;
}

// ---------------------------------------------------------------------------
// Biquad EQ (6 stages, DF2T, Q8.24 data, Q5.23 coefs, 64-bit state)
// ---------------------------------------------------------------------------
static void biquad_process(ap_int<32> ql, ap_int<32> qr,
                           ap_int<32> &yl, ap_int<32> &yr) {
#pragma HLS INLINE off
    ap_int<32> x0 = ql;
    ap_int<32> x1 = qr;
    for (int s = 0; s < BIQUAD_STAGES; s++) {
        for (int ch = 0; ch < 2; ch++) {
            ap_int<32> xin = (ch == 0) ? x0 : x1;
            ap_int<64> acc = (ap_int<64>)(xin * g_bqCoef[s][0]) + g_bqS1[s][ch];
            ap_int<32> y = sat32(rshift_round_s(acc, 23));
            ap_int<64> n1 = (ap_int<64>)(xin * g_bqCoef[s][1])
                          - (ap_int<64>)(g_bqCoef[s][3] * y) + g_bqS2[s][ch];
            ap_int<64> n2 = (ap_int<64>)(xin * g_bqCoef[s][2])
                          - (ap_int<64>)(g_bqCoef[s][4] * y);
            g_bqS1[s][ch] = n1;
            g_bqS2[s][ch] = n2;
            if (ch == 0) {
                x0 = y;
            } else {
                x1 = y;
            }
        }
    }
    yl = x0;
    yr = x1;
}

// ---------------------------------------------------------------------------
// Spectrum analyzer (1024-pt Hann FFT, 512 bins, 20 Hz over output frames)
// ---------------------------------------------------------------------------
static void spectrum_compute() {
#pragma HLS INLINE off
    for (int i = 0; i < SPEC_SIZE; i++) {
        int idx = g_specPos + i;
        if (idx >= SPEC_SIZE) {
            idx = idx - SPEC_SIZE;
        }
        ap_int<64> prod = g_specRing[idx] * (ap_int<16>)HWDSP_HANN1024[i];
        g_specRe[i] = sat24(rshift_round_s(prod, 15));
        g_specIm[i] = 0;
    }
    fft_fixed<SPEC_SIZE>(g_specRe, g_specIm, false);
    for (int k = 0; k < SPEC_BINS; k++) {
        ap_int<48> rr = g_specRe[k] * g_specRe[k];
        ap_int<48> ii = g_specIm[k] * g_specIm[k];
        ap_uint<64> sq = (ap_uint<64>)rr + (ap_uint<64>)ii;
        ap_uint<24> h = isqrt48((ap_uint<48>)sq);
        ap_uint<42> prod = h * (ap_uint<18>)131070;
        ap_uint<64> mag = rshift_round_u((ap_uint<64>)prod, 21);
        if (mag > 65535) {
            mag = 65535;
        }
        g_specBins[k] = (ap_uint<16>)mag;
    }
    // g_specSeq increments in the top function after the last m_spec beat is
    // accepted, so the sequence number marks a fully emitted snapshot.
}

// ---------------------------------------------------------------------------
// Reset (power-on via wrapper reset call, and CTRL[7] soft reset)
// ---------------------------------------------------------------------------
static void reset_state() {
#pragma HLS INLINE off
    for (int i = 0; i < FRAME_SIZE; i++) {
        g_inL[i] = 0;
        g_inR[i] = 0;
        g_lRe[i] = 0;
        g_lIm[i] = 0;
        g_rRe[i] = 0;
        g_rIm[i] = 0;
        g_olaL[i] = 0;
        g_olaR[i] = 0;
    }
    for (int k = 0; k < BINS; k++) {
        g_vocalPrev[k] = 0;
        for (int ch = 0; ch < 2; ch++) {
            g_dnAccum[ch][k] = 0;
            g_dnPsd[ch][k] = 0;
            g_dnPow[ch][k] = 0;
        }
    }
    for (int s = 0; s < BIQUAD_STAGES; s++) {
        for (int ch = 0; ch < 2; ch++) {
            g_bqS1[s][ch] = 0;
            g_bqS2[s][ch] = 0;
        }
    }
    for (int i = 0; i < SPEC_SIZE; i++) {
        g_specRing[i] = 0;
        g_specRe[i] = 0;
        g_specIm[i] = 0;
    }
    for (int k = 0; k < SPEC_BINS; k++) {
        g_specBins[k] = 0;
    }
    g_frameIdx = 0;
    g_specPos = 0;
    g_specTick = 0;
    g_accumN = 0;
    g_dnReady = 0;
    g_dnLearning = 0;
    g_dnHaveP = 0;
    g_learnProgress = 0;
    g_specSeq = 0;
    g_prevLearn = 0;
    g_errSticky = 0;
}

// Unpack one 160-bit stage: low 28 bits of each 32-bit word as signed Q5.23.
static void unpack_stage(ap_uint<160> p, int s) {
#pragma HLS INLINE
    ap_int<32> w0 = (ap_int<32>)(p);
    ap_int<32> w1 = (ap_int<32>)(p >> 32);
    ap_int<32> w2 = (ap_int<32>)(p >> 64);
    ap_int<32> w3 = (ap_int<32>)(p >> 96);
    ap_int<32> w4 = (ap_int<32>)(p >> 128);
    g_bqCoef[s][0] = (ap_int<28>)w0;
    g_bqCoef[s][1] = (ap_int<28>)w1;
    g_bqCoef[s][2] = (ap_int<28>)w2;
    g_bqCoef[s][3] = (ap_int<28>)w3;
    g_bqCoef[s][4] = (ap_int<28>)w4;
}

// ---------------------------------------------------------------------------
// Top function
// ---------------------------------------------------------------------------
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
    ap_uint<1> &stat_error_sticky)
{
#pragma HLS INTERFACE axis port=s_axis
#pragma HLS INTERFACE axis port=m_axis
#pragma HLS INTERFACE axis port=m_spec
#pragma HLS INTERFACE ap_ctrl_hs port=return
#pragma HLS INTERFACE ap_none port=cfg_ctrl
#pragma HLS INTERFACE ap_none port=cfg_noise_learn
#pragma HLS INTERFACE ap_none port=cfg_strength
#pragma HLS INTERFACE ap_none port=cfg_coef_s0
#pragma HLS INTERFACE ap_none port=cfg_coef_s1
#pragma HLS INTERFACE ap_none port=cfg_coef_s2
#pragma HLS INTERFACE ap_none port=cfg_coef_s3
#pragma HLS INTERFACE ap_none port=cfg_coef_s4
#pragma HLS INTERFACE ap_none port=cfg_coef_s5
#pragma HLS INTERFACE ap_none port=cfg_soft_reset
#pragma HLS INTERFACE ap_none port=cfg_hop_valid
#pragma HLS INTERFACE ap_none port=stat_noise_ready
#pragma HLS INTERFACE ap_none port=stat_noise_learning
#pragma HLS INTERFACE ap_none port=stat_learn_progress
#pragma HLS INTERFACE ap_none port=stat_spectrum_seq
#pragma HLS INTERFACE ap_none port=stat_error_sticky

    // Snapshot config for the whole invocation.
    ap_uint<5> ctrl = cfg_ctrl;
    ap_uint<1> soft = cfg_soft_reset;
    ap_uint<1> hop_valid = cfg_hop_valid;
    ap_uint<16> strength = cfg_strength;
    ap_uint<1> learn_req = cfg_noise_learn;

    if (soft) {
        reset_state();
    }

    // Unpack biquad coefficients (effect starts with this invocation).
    unpack_stage(cfg_coef_s0, 0);
    unpack_stage(cfg_coef_s1, 1);
    unpack_stage(cfg_coef_s2, 2);
    unpack_stage(cfg_coef_s3, 3);
    unpack_stage(cfg_coef_s4, 4);
    unpack_stage(cfg_coef_s5, 5);

    // CTRL[5] edge handling (0->1 start learning, 1->0 abort).
    ap_uint<1> old_learn = g_prevLearn;
    if (!old_learn && learn_req) {
        denoise_start_learning();
        g_learnProgress = 0;
    } else if (old_learn && !learn_req) {
        g_learnProgress = (ap_uint<9>)g_accumN;
        denoise_abort_learning();
    }
    g_prevLearn = learn_req;

    if (soft || !ctrl[0] || !hop_valid) {
        // Control-only invocation: publish status and return.
        stat_noise_ready = g_dnReady;
        stat_noise_learning = g_dnLearning;
        stat_learn_progress = g_learnProgress;
        stat_spectrum_seq = g_specSeq;
        stat_error_sticky = g_errSticky;
        return;
    }

    // ---- 1. Shift input window by one hop and accept 128 new frames ----
    for (int i = 0; i < FRAME_SIZE - HOP; i++) {
        g_inL[i] = g_inL[i + HOP];
        g_inR[i] = g_inR[i + HOP];
    }
    for (int i = 0; i < HOP; i++) {
        hwdsp_axis32_t v = s_axis.read();
        ap_uint<32> d = v.data;
        ap_int<16> ls = (ap_int<16>)(d & 0xFFFF);
        ap_int<16> rs = (ap_int<16>)(d >> 16);
        g_inL[FRAME_SIZE - HOP + i] = ((ap_int<24>)ls) << 6;
        g_inR[FRAME_SIZE - HOP + i] = ((ap_int<24>)rs) << 6;
    }

    // ---- 2. Window + forward FFT L/R ----
    for (int i = 0; i < FRAME_SIZE; i++) {
        ap_int<64> wlProd = g_inL[i] * (ap_int<16>)HWDSP_HANN512[i];
        ap_int<64> wrProd = g_inR[i] * (ap_int<16>)HWDSP_HANN512[i];
        g_lRe[i] = sat24(rshift_round_s(wlProd, 15));
        g_lIm[i] = 0;
        g_rRe[i] = sat24(rshift_round_s(wrProd, 15));
        g_rIm[i] = 0;
    }
    fft_fixed<FRAME_SIZE>(g_lRe, g_lIm, false);
    fft_fixed<FRAME_SIZE>(g_rRe, g_rIm, false);

    // ---- 3. Vocal extraction (optional) ----
    if (ctrl[1]) {
        vocal_process();
    }

    // ---- 4. Noise learning (priority) or denoise apply ----
    if (g_dnLearning) {
        denoise_accumulate_frame();
        g_learnProgress = (ap_uint<9>)g_accumN;
        if (g_accumN >= LEARN_FRAMES) {
            denoise_finish_learning();
            g_learnProgress = (ap_uint<9>)LEARN_FRAMES;
            g_prevLearn = 0; // CTRL[5] auto-clear
        }
    } else if (ctrl[2] && g_dnReady) {
        denoise_apply_frame(strength);
    }

    // ---- 5. Inverse FFT L/R ----
    fft_fixed<FRAME_SIZE>(g_lRe, g_lIm, true);
    fft_fixed<FRAME_SIZE>(g_rRe, g_rIm, true);

    // ---- 6. Synthesis window + overlap-add ----
    for (int i = 0; i < FRAME_SIZE; i++) {
        ap_int<64> wlProd = g_lRe[i] * (ap_int<16>)HWDSP_HANN512[i];
        ap_int<64> wrProd = g_rRe[i] * (ap_int<16>)HWDSP_HANN512[i];
        ap_int<24> ywl = sat24(rshift_round_s(wlProd, 15));
        ap_int<24> ywr = sat24(rshift_round_s(wrProd, 15));
        g_olaL[i] = sat26((ap_int<64>)g_olaL[i] + (ap_int<64>)ywl);
        g_olaR[i] = sat26((ap_int<64>)g_olaR[i] + (ap_int<64>)ywr);
    }

    // ---- 7. Emit 128 frames from frame 4 onward ----
    g_frameIdx = g_frameIdx + 1;
    bool emitted_snapshot = false;
    if (g_frameIdx >= (FRAME_SIZE / HOP)) {
        for (int j = 0; j < HOP; j++) {
            ap_int<64> ol = rshift_round_s((ap_int<64>)(g_olaL[j] * (ap_int<21>)699051), 16);
            ap_int<64> orr = rshift_round_s((ap_int<64>)(g_olaR[j] * (ap_int<21>)699051), 16);
            ap_int<16> sl;
            ap_int<16> sr;
            if (ctrl[4]) {
                ap_int<32> ql = sat32(ol << 3);
                ap_int<32> qr = sat32(orr << 3);
                ap_int<32> yl;
                ap_int<32> yr;
                biquad_process(ql, qr, yl, yr);
                sl = clamp16(rshift_round_s((ap_int<64>)yl, 9));
                sr = clamp16(rshift_round_s((ap_int<64>)yr, 9));
            } else {
                sl = clamp16(rshift_round_s(ol, 6));
                sr = clamp16(rshift_round_s(orr, 6));
            }

            // Spectrum ring push (always advances while streaming).
            ap_int<32> mono = ((ap_int<32>)sl + (ap_int<32>)sr) << 5;
            g_specRing[g_specPos] = (ap_int<24>)mono;
            g_specPos = g_specPos + 1;
            if (g_specPos == SPEC_SIZE) {
                g_specPos = 0;
            }
            g_specTick = g_specTick + 1;
            if (g_specTick == SPEC_PERIOD) {
                g_specTick = 0;
                if (ctrl[3]) {
                    spectrum_compute();
                    emitted_snapshot = true;
                }
            }

            hwdsp_axis32_t o;
            ap_uint<32> packed = ((ap_uint<32>)(ap_uint<16>)sl)
                               | (((ap_uint<32>)(ap_uint<16>)sr) << 16);
            o.data = packed;
            o.keep = 0xF;
            o.strb = 0xF;
            o.last = (j == (HOP - 1)) ? 1 : 0;
            m_axis.write(o);
        }
    }

    // ---- 8. Emit 512 spectrum bins when a snapshot completed ----
    if (emitted_snapshot) {
        for (int k = 0; k < SPEC_BINS; k++) {
            hwdsp_axis16_t o;
            o.data = g_specBins[k];
            o.keep = 0x3;
            o.strb = 0x3;
            o.last = (k == (SPEC_BINS - 1)) ? 1 : 0;
            m_spec.write(o);
        }
        g_specSeq = g_specSeq + 1;
    }

    // ---- 9. Advance OLA window by one hop ----
    for (int i = 0; i < FRAME_SIZE - HOP; i++) {
        g_olaL[i] = g_olaL[i + HOP];
        g_olaR[i] = g_olaR[i + HOP];
    }
    for (int i = FRAME_SIZE - HOP; i < FRAME_SIZE; i++) {
        g_olaL[i] = 0;
        g_olaR[i] = 0;
    }

    stat_noise_ready = g_dnReady;
    stat_noise_learning = g_dnLearning;
    stat_learn_progress = g_learnProgress;
    stat_spectrum_seq = g_specSeq;
    stat_error_sticky = g_errSticky;
}
