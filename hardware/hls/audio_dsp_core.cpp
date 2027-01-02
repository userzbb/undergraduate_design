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
static const int SPEC_RING    = SPEC_SIZE + HOP;    // 1152: keeps the snapshot window after later pushes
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

// Vocal state + per-hop phase intermediates (BINS = 257)
static ap_uint<17> g_vocalPrev[BINS];
static ap_uint<49> g_vNum[BINS];
static ap_uint<34> g_vDen[BINS];
static ap_uint<17> g_vRaw[BINS];

// Denoise state, split per channel (1R+1W per cycle in pipelined phases)
static ap_uint<48> g_dnAccumL[BINS];
static ap_uint<48> g_dnAccumR[BINS];
static ap_uint<32> g_dnPsdL[BINS];
static ap_uint<32> g_dnPsdR[BINS];
static ap_uint<32> g_dnPowL[BINS];
static ap_uint<32> g_dnPowR[BINS];
static ap_uint<49> g_dnNumL[BINS];
static ap_uint<49> g_dnNumR[BINS];
static ap_uint<34> g_dnDenL[BINS];
static ap_uint<34> g_dnDenR[BINS];
static ap_uint<17> g_dnGainL[BINS];
static ap_uint<17> g_dnGainR[BINS];

// Biquad state and coefficients (small: registers)
static ap_int<64> g_bqS1[BIQUAD_STAGES][2];
static ap_int<64> g_bqS2[BIQUAD_STAGES][2];
static ap_int<28> g_bqCoef[BIQUAD_STAGES][5];

// Spectrum ring (1024 + 128 history) and snapshot buffers
static ap_int<24> g_specRing[SPEC_RING];
static ap_uint<16> g_specBins[SPEC_BINS];
static ap_uint<48> g_specSq[SPEC_BINS]; // re^2+im^2, then sqrt result

// Ping-pong FFT work buffers (1024 deep; 512-point FFT uses first 512)
static ap_int<24> g_wReA[SPEC_SIZE];
static ap_int<24> g_wImA[SPEC_SIZE];
static ap_int<24> g_wReB[SPEC_SIZE];
static ap_int<24> g_wImB[SPEC_SIZE];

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

// Shared sequential iterative arithmetic units (bit-exact with the model).
//
// Radix-4 (2 quotient/root bits per step, digit selected with parallel
// comparisons). Operand widths are narrowed to the exact range so one step
// fits a single 10 ns cycle.

// div_clamp_q16: floor(num/den) clamped to 65536, for den > 0 and
// num < den*2^16 (vocal raw mask and denoise frac); 8 radix-4 steps.
static ap_uint<17> div_clamp_q16(ap_uint<64> num, ap_uint<64> den) {
#pragma HLS INLINE off
    if (num >= (den << 16)) {
        return (ap_uint<17>)65536;
    }
    ap_uint<49> rem = (ap_uint<49>)num;
    ap_uint<49> d = (ap_uint<49>)(den << 14);
    ap_uint<17> q = 0;
    for (int i = 0; i < 8; i++) {
        ap_uint<49> d1 = d;
        ap_uint<49> d2 = (ap_uint<49>)(d << 1);
        ap_uint<49> d3 = (ap_uint<49>)(d + d2);
        bool ge1 = rem >= d1;
        bool ge2 = rem >= d2;
        bool ge3 = rem >= d3;
        ap_uint<49> sub = ge3 ? d3 : (ge2 ? d2 : (ge1 ? d1 : (ap_uint<49>)0));
        ap_uint<17> dig = ge3 ? (ap_uint<17>)3 : (ge2 ? (ap_uint<17>)2 : (ge1 ? (ap_uint<17>)1 : (ap_uint<17>)0));
        rem = (ap_uint<49>)(rem - sub);
        q = (ap_uint<17>)((q << 2) | dig);
        d = (ap_uint<49>)(d >> 2);
    }
    return q;
}

// div_q32: floor(num/den) for 32-bit quotient (noise-learning PSD average),
// den > 0 and num < den*2^32; 16 radix-4 steps.
static ap_uint<32> div_q32(ap_uint<64> num, ap_uint<64> den) {
#pragma HLS INLINE off
    ap_uint<42> rem = (ap_uint<42>)num;
    ap_uint<42> d = (ap_uint<42>)(den << 30);
    ap_uint<64> q = 0;
    for (int i = 0; i < 16; i++) {
        ap_uint<42> d1 = d;
        ap_uint<42> d2 = (ap_uint<42>)(d << 1);
        ap_uint<42> d3 = (ap_uint<42>)(d + d2);
        bool ge1 = rem >= d1;
        bool ge2 = rem >= d2;
        bool ge3 = rem >= d3;
        ap_uint<42> sub = ge3 ? d3 : (ge2 ? d2 : (ge1 ? d1 : (ap_uint<42>)0));
        ap_uint<2> dig = ge3 ? (ap_uint<2>)3 : (ge2 ? (ap_uint<2>)2 : (ge1 ? (ap_uint<2>)1 : (ap_uint<2>)0));
        rem = (ap_uint<42>)(rem - sub);
        q = (q << 2) | (ap_uint<64>)dig;
        d = (ap_uint<42>)(d >> 2);
    }
    return (ap_uint<32>)q;
}

// floor(sqrt(x)) for <=48-bit x (spectrum magnitude); 12 radix-4 steps.
static ap_uint<24> isqrt48(ap_uint<48> x) {
#pragma HLS INLINE off
    ap_uint<32> rem = 0;
    ap_uint<32> res = 0;
    ap_uint<48> xs = x;
    for (int i = 0; i < 12; i++) {
        ap_uint<32> nib = (ap_uint<32>)((xs >> 44) & 0xF);
        xs = (ap_uint<48>)(xs << 4);
        ap_uint<32> rem16 = (ap_uint<32>)((rem << 4) | nib);
        ap_uint<32> R4 = (ap_uint<32>)(res << 2);
        ap_uint<32> t1 = (ap_uint<32>)((R4 << 1) + 1);
        ap_uint<32> t2 = (ap_uint<32>)((R4 << 2) + 4);
        ap_uint<32> t3 = (ap_uint<32>)((R4 << 2) + (R4 << 1) + 9);
        bool g1 = rem16 >= t1;
        bool g2 = rem16 >= t2;
        bool g3 = rem16 >= t3;
        ap_uint<32> sub = g3 ? t3 : (g2 ? t2 : (g1 ? t1 : (ap_uint<32>)0));
        ap_uint<2> dig = g3 ? (ap_uint<2>)3 : (g2 ? (ap_uint<2>)2 : (g1 ? (ap_uint<2>)1 : (ap_uint<2>)0));
        rem = (ap_uint<32>)(rem16 - sub);
        res = (ap_uint<32>)((res << 2) | (ap_uint<32>)dig);
    }
    return (ap_uint<24>)res;
}

// floor(sqrt(x)) for <=36-bit x (denoise frac<<16 <= 2^32); 9 radix-4 steps.
static ap_uint<24> isqrt36(ap_uint<36> x) {
#pragma HLS INLINE off
    ap_uint<24> rem = 0;
    ap_uint<24> res = 0;
    ap_uint<36> xs = x;
    for (int i = 0; i < 9; i++) {
        ap_uint<24> nib = (ap_uint<24>)((xs >> 32) & 0xF);
        xs = (ap_uint<36>)(xs << 4);
        ap_uint<24> rem16 = (ap_uint<24>)((rem << 4) | nib);
        ap_uint<24> R4 = (ap_uint<24>)(res << 2);
        ap_uint<24> t1 = (ap_uint<24>)((R4 << 1) + 1);
        ap_uint<24> t2 = (ap_uint<24>)((R4 << 2) + 4);
        ap_uint<24> t3 = (ap_uint<24>)((R4 << 2) + (R4 << 1) + 9);
        bool g1 = rem16 >= t1;
        bool g2 = rem16 >= t2;
        bool g3 = rem16 >= t3;
        ap_uint<24> sub = g3 ? t3 : (g2 ? t2 : (g1 ? t1 : (ap_uint<24>)0));
        ap_uint<2> dig = g3 ? (ap_uint<2>)3 : (g2 ? (ap_uint<2>)2 : (g1 ? (ap_uint<2>)1 : (ap_uint<2>)0));
        rem = (ap_uint<24>)(rem16 - sub);
        res = (ap_uint<24>)((res << 2) | (ap_uint<24>)dig);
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

// ---------------------------------------------------------------------------
// FFT (radix-2 DIT, bit-reversed input, ping-pong buffers, bit-exact)
// ---------------------------------------------------------------------------
static inline int bitrev9(int x) {
#pragma HLS INLINE
    return ((x & 0x001) << 8) | ((x & 0x002) << 6) | ((x & 0x004) << 4) |
           ((x & 0x008) << 2) | (x & 0x010) | ((x & 0x020) >> 2) |
           ((x & 0x040) >> 4) | ((x & 0x080) >> 6) | ((x & 0x100) >> 8);
}

static inline int bitrev10(int x) {
#pragma HLS INLINE
    return ((x & 0x001) << 9) | ((x & 0x002) << 7) | ((x & 0x004) << 5) |
           ((x & 0x008) << 3) | ((x & 0x010) << 1) | ((x & 0x020) >> 1) |
           ((x & 0x040) >> 3) | ((x & 0x080) >> 5) | ((x & 0x100) >> 7) |
           ((x & 0x200) >> 9);
}

template <int N>
static void fft_stages(ap_int<24> reA[N], ap_int<24> imA[N],
                       ap_int<24> reB[N], ap_int<24> imB[N],
                       bool inverse) {
#pragma HLS INLINE off
    const int BITS = (N == 512) ? 9 : 10;
    const int PAIRS = BITS / 2;
    const int NB = N / 2;
    for (int p = 0; p < PAIRS; p++) {
        int stage = 2 * p + 1;
        int half = 1 << (stage - 1);
        int mask = half - 1;
        int twshift = 10 - stage;
        bool shift = (!inverse) || (stage >= 3 && ((stage & 1) == 1));
        for (int k = 0; k < NB; k++) {
#pragma HLS PIPELINE II=1
            int j = k & mask;
            int g = k >> (stage - 1);
            int a = (g << stage) | j;
            int b = a + half;
            int tw = j << twshift;
            ap_int<18> wr = (ap_int<18>)HWDSP_TWRE[tw];
            ap_int<18> wi = (ap_int<18>)HWDSP_TWIM[tw];
            if (!inverse) {
                wi = -wi;
            }
            ap_int<24> ar = reA[a];
            ap_int<24> ai = imA[a];
            ap_int<24> br = reA[b];
            ap_int<24> bi = imA[b];
            ap_int<64> tr = br * wr - bi * wi;
            ap_int<64> ti = br * wi + bi * wr;
            ap_int<24> trs = sat24(rshift_round_s(tr, 16));
            ap_int<24> tis = sat24(rshift_round_s(ti, 16));
            ap_int<64> ar64 = (ap_int<64>)ar;
            ap_int<64> ai64 = (ap_int<64>)ai;
            ap_int<64> tr64 = (ap_int<64>)trs;
            ap_int<64> ti64 = (ap_int<64>)tis;
            if (shift) {
                reB[a] = sat24(rshift_round_s(ar64 + tr64, 1));
                imB[a] = sat24(rshift_round_s(ai64 + ti64, 1));
                reB[b] = sat24(rshift_round_s(ar64 - tr64, 1));
                imB[b] = sat24(rshift_round_s(ai64 - ti64, 1));
            } else {
                reB[a] = sat24(ar64 + tr64);
                imB[a] = sat24(ai64 + ti64);
                reB[b] = sat24(ar64 - tr64);
                imB[b] = sat24(ai64 - ti64);
            }
        }
        stage = stage + 1;
        half = 1 << (stage - 1);
        mask = half - 1;
        twshift = 10 - stage;
        shift = (!inverse) || (stage >= 3 && ((stage & 1) == 1));
        for (int k = 0; k < NB; k++) {
#pragma HLS PIPELINE II=1
            int j = k & mask;
            int g = k >> (stage - 1);
            int a = (g << stage) | j;
            int b = a + half;
            int tw = j << twshift;
            ap_int<18> wr = (ap_int<18>)HWDSP_TWRE[tw];
            ap_int<18> wi = (ap_int<18>)HWDSP_TWIM[tw];
            if (!inverse) {
                wi = -wi;
            }
            ap_int<24> ar = reB[a];
            ap_int<24> ai = imB[a];
            ap_int<24> br = reB[b];
            ap_int<24> bi = imB[b];
            ap_int<64> tr = br * wr - bi * wi;
            ap_int<64> ti = br * wi + bi * wr;
            ap_int<24> trs = sat24(rshift_round_s(tr, 16));
            ap_int<24> tis = sat24(rshift_round_s(ti, 16));
            ap_int<64> ar64 = (ap_int<64>)ar;
            ap_int<64> ai64 = (ap_int<64>)ai;
            ap_int<64> tr64 = (ap_int<64>)trs;
            ap_int<64> ti64 = (ap_int<64>)tis;
            if (shift) {
                reA[a] = sat24(rshift_round_s(ar64 + tr64, 1));
                imA[a] = sat24(rshift_round_s(ai64 + ti64, 1));
                reA[b] = sat24(rshift_round_s(ar64 - tr64, 1));
                imA[b] = sat24(rshift_round_s(ai64 - ti64, 1));
            } else {
                reA[a] = sat24(ar64 + tr64);
                imA[a] = sat24(ai64 + ti64);
                reA[b] = sat24(ar64 - tr64);
                imA[b] = sat24(ai64 - ti64);
            }
        }
    }
    if ((BITS & 1) != 0) {
        int stage = BITS;
        int half = 1 << (stage - 1);
        int mask = half - 1;
        int twshift = 10 - stage;
        bool shift = (!inverse) || (stage >= 3 && ((stage & 1) == 1));
        for (int k = 0; k < NB; k++) {
#pragma HLS PIPELINE II=1
            int j = k & mask;
            int g = k >> (stage - 1);
            int a = (g << stage) | j;
            int b = a + half;
            int tw = j << twshift;
            ap_int<18> wr = (ap_int<18>)HWDSP_TWRE[tw];
            ap_int<18> wi = (ap_int<18>)HWDSP_TWIM[tw];
            if (!inverse) {
                wi = -wi;
            }
            ap_int<24> ar = reA[a];
            ap_int<24> ai = imA[a];
            ap_int<24> br = reA[b];
            ap_int<24> bi = imA[b];
            ap_int<64> tr = br * wr - bi * wi;
            ap_int<64> ti = br * wi + bi * wr;
            ap_int<24> trs = sat24(rshift_round_s(tr, 16));
            ap_int<24> tis = sat24(rshift_round_s(ti, 16));
            ap_int<64> ar64 = (ap_int<64>)ar;
            ap_int<64> ai64 = (ap_int<64>)ai;
            ap_int<64> tr64 = (ap_int<64>)trs;
            ap_int<64> ti64 = (ap_int<64>)tis;
            if (shift) {
                reB[a] = sat24(rshift_round_s(ar64 + tr64, 1));
                imB[a] = sat24(rshift_round_s(ai64 + ti64, 1));
                reB[b] = sat24(rshift_round_s(ar64 - tr64, 1));
                imB[b] = sat24(rshift_round_s(ai64 - ti64, 1));
            } else {
                reB[a] = sat24(ar64 + tr64);
                imB[a] = sat24(ai64 + ti64);
                reB[b] = sat24(ar64 - tr64);
                imB[b] = sat24(ai64 - ti64);
            }
        }
    }
}

// ---------------------------------------------------------------------------
// Vocal extraction (bin 0..256 + conjugate mirror), 3 phases:
//   1. pipelined II=1: M/S powers -> raw-mask numerator/denominator
//   2. sequential: shared divider computes raw mask per bin
//   3. pipelined II=1: floor/weight, 0.6/0.4 smoothing, M*sm -> L/R spectra
// ---------------------------------------------------------------------------
static void vocal_process() {
#pragma HLS INLINE off
    for (int k = 0; k < BINS; k++) {
#pragma HLS PIPELINE II=1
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
        if (pm > ps) {
            g_vNum[k] = (ap_uint<49>)(((ap_uint<64>)(pm - ps)) << 16);
        } else {
            g_vNum[k] = 0;
        }
        g_vDen[k] = (ap_uint<34>)((ap_uint<64>)pm + (ap_uint<64>)ps + 1);
    }
    for (int k = 0; k < BINS; k++) {
        g_vRaw[k] = div_clamp_q16((ap_uint<64>)g_vNum[k], (ap_uint<64>)g_vDen[k]);
    }
    for (int k = 0; k < BINS; k++) {
#pragma HLS PIPELINE II=1
        ap_int<24> lr = g_lRe[k];
        ap_int<24> li = g_lIm[k];
        ap_int<24> rr = g_rRe[k];
        ap_int<24> ri = g_rIm[k];
        ap_int<24> mr = sat24(rshift_round_s((ap_int<64>)lr + (ap_int<64>)rr, 1));
        ap_int<24> mi = sat24(rshift_round_s((ap_int<64>)li + (ap_int<64>)ri, 1));
        ap_uint<17> m = g_vRaw[k];
        ap_uint<17> fl = (ap_uint<17>)HWDSP_VOCAL_FLOOR_Q16[k];
        if (m < fl) {
            m = fl;
        }
        ap_uint<17> w = (ap_uint<17>)HWDSP_VOCAL_WEIGHT_Q16[k];
        ap_uint<17> target;
        if (w >= 65536) {
            target = m;
        } else {
            ap_uint<34> prod = m * w;
            target = (ap_uint<17>)rshift_round_u((ap_uint<64>)prod, 16);
        }
        ap_uint<17> sm = smooth_mask(g_vocalPrev[k], target);
        g_vocalPrev[k] = sm;
        ap_int<18> sm_s = (ap_int<18>)sm;
        ap_int<24> orv = sat24(rshift_round_s((ap_int<64>)(mr * sm_s), 16));
        ap_int<24> oiv = sat24(rshift_round_s((ap_int<64>)(mi * sm_s), 16));
        g_lRe[k] = orv;
        g_lIm[k] = oiv;
        g_rRe[k] = orv;
        g_rIm[k] = oiv;
    }
    for (int k = 1; k < FRAME_SIZE / 2; k++) {
#pragma HLS PIPELINE II=1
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
    for (int k = 0; k < BINS; k++) {
        g_dnPowL[k] = 0;
        g_dnPowR[k] = 0;
    }
    g_dnHaveP = 0;
}

static void denoise_start_learning() {
#pragma HLS INLINE off
    for (int k = 0; k < BINS; k++) {
        g_dnAccumL[k] = 0;
        g_dnAccumR[k] = 0;
        g_dnPsdL[k] = 0;
        g_dnPsdR[k] = 0;
    }
    g_accumN = 0;
    g_dnReady = 0;
    g_dnLearning = 1;
    denoise_reset_smoothing();
}

static void denoise_abort_learning() {
#pragma HLS INLINE off
    for (int k = 0; k < BINS; k++) {
        g_dnAccumL[k] = 0;
        g_dnAccumR[k] = 0;
        g_dnPsdL[k] = 0;
        g_dnPsdR[k] = 0;
    }
    g_accumN = 0;
    g_dnReady = 0;
    g_dnLearning = 0;
    denoise_reset_smoothing();
}

static void denoise_accumulate_frame() {
#pragma HLS INLINE off
    for (int k = 0; k < BINS; k++) {
#pragma HLS PIPELINE II=1
        ap_uint<48> pl = (ap_uint<48>)power_q28(g_lRe[k], g_lIm[k]);
        ap_uint<48> pr = (ap_uint<48>)power_q28(g_rRe[k], g_rIm[k]);
        g_dnAccumL[k] = g_dnAccumL[k] + pl;
        g_dnAccumR[k] = g_dnAccumR[k] + pr;
    }
    g_accumN = g_accumN + 1;
}

static void denoise_finish_learning() {
#pragma HLS INLINE off
    for (int k = 0; k < BINS; k++) {
        ap_uint<64> numL = (ap_uint<64>)g_dnAccumL[k] + (ap_uint<64>)187;
        ap_uint<64> numR = (ap_uint<64>)g_dnAccumR[k] + (ap_uint<64>)187;
        g_dnPsdL[k] = div_q32(numL, (ap_uint<64>)LEARN_FRAMES);
        g_dnPsdR[k] = div_q32(numR, (ap_uint<64>)LEARN_FRAMES);
        g_dnAccumL[k] = 0;
        g_dnAccumR[k] = 0;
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
    // Phase 1 (II=1): power, 0.6/0.4 smoothing, an/den/num for both channels.
    for (int k = 0; k < BINS; k++) {
#pragma HLS PIPELINE II=1
        ap_int<24> lr = g_lRe[k];
        ap_int<24> li = g_lIm[k];
        ap_int<24> rr = g_rRe[k];
        ap_int<24> ri = g_rIm[k];
        ap_uint<32> pl = power_q28(lr, li);
        ap_uint<32> pr = power_q28(rr, ri);
        if (g_dnHaveP) {
            pl = smooth_power(g_dnPowL[k], pl);
            pr = smooth_power(g_dnPowR[k], pr);
        }
        g_dnPowL[k] = pl;
        g_dnPowR[k] = pr;

        ap_uint<48> prodL = str * g_dnPsdL[k];
        // str <= 32768 and psd <= 2^32-1, so round(str*psd/2^15) <= 2^32-1
        // always fits UQ4.28 (no saturation branch needed).
        ap_uint<64> anL = rshift_round_u((ap_uint<64>)prodL, 15);
        ap_uint<64> denL = (ap_uint<64>)pl + 1;
        if (anL >= denL) {
            g_dnNumL[k] = 0;
            g_dnDenL[k] = 1;
        } else {
            g_dnNumL[k] = (ap_uint<49>)((denL - anL) << 16);
            g_dnDenL[k] = (ap_uint<34>)denL;
        }

        ap_uint<48> prodR = str * g_dnPsdR[k];
        ap_uint<64> anR = rshift_round_u((ap_uint<64>)prodR, 15);
        ap_uint<64> denR = (ap_uint<64>)pr + 1;
        if (anR >= denR) {
            g_dnNumR[k] = 0;
            g_dnDenR[k] = 1;
        } else {
            g_dnNumR[k] = (ap_uint<49>)((denR - anR) << 16);
            g_dnDenR[k] = (ap_uint<34>)denR;
        }
    }
    // Phase 2 (sequential, shared iterative units): frac division + sqrt gain.
    for (int k = 0; k < BINS; k++) {
        ap_uint<17> fL = div_clamp_q16((ap_uint<64>)g_dnNumL[k], (ap_uint<64>)g_dnDenL[k]);
        ap_uint<24> gL24 = isqrt36((ap_uint<36>)(((ap_uint<64>)fL) << 16));
        ap_uint<64> gL = (ap_uint<64>)gL24; // <= 65536 (fL <= 65536)
        if (gL < 6554) {
            gL = 6554;
        }
        g_dnGainL[k] = (ap_uint<17>)gL;

        ap_uint<17> fR = div_clamp_q16((ap_uint<64>)g_dnNumR[k], (ap_uint<64>)g_dnDenR[k]);
        ap_uint<24> gR24 = isqrt36((ap_uint<36>)(((ap_uint<64>)fR) << 16));
        ap_uint<64> gR = (ap_uint<64>)gR24; // <= 65536 (fR <= 65536)
        if (gR < 6554) {
            gR = 6554;
        }
        g_dnGainR[k] = (ap_uint<17>)gR;
    }
    // Phase 3 (II=1): apply gain to bins k=0..256 for both channels.
    for (int k = 0; k < BINS; k++) {
#pragma HLS PIPELINE II=1
        ap_int<18> gL = (ap_int<18>)g_dnGainL[k];
        ap_int<18> gR = (ap_int<18>)g_dnGainR[k];
        g_lRe[k] = sat24(rshift_round_s((ap_int<64>)(g_lRe[k] * gL), 16));
        g_lIm[k] = sat24(rshift_round_s((ap_int<64>)(g_lIm[k] * gL), 16));
        g_rRe[k] = sat24(rshift_round_s((ap_int<64>)(g_rRe[k] * gR), 16));
        g_rIm[k] = sat24(rshift_round_s((ap_int<64>)(g_rIm[k] * gR), 16));
    }
    // Phase 4 (II=1): apply gain to conjugate mirror bins 512-k (k=1..255).
    for (int k = 1; k < FRAME_SIZE / 2; k++) {
#pragma HLS PIPELINE II=1
        int j = FRAME_SIZE - k;
        ap_int<18> gL = (ap_int<18>)g_dnGainL[k];
        ap_int<18> gR = (ap_int<18>)g_dnGainR[k];
        g_lRe[j] = sat24(rshift_round_s((ap_int<64>)(g_lRe[j] * gL), 16));
        g_lIm[j] = sat24(rshift_round_s((ap_int<64>)(g_lIm[j] * gL), 16));
        g_rRe[j] = sat24(rshift_round_s((ap_int<64>)(g_rRe[j] * gR), 16));
        g_rIm[j] = sat24(rshift_round_s((ap_int<64>)(g_rIm[j] * gR), 16));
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
#pragma HLS PIPELINE
        ap_int<64> acc0 = (ap_int<64>)(x0 * g_bqCoef[s][0]) + g_bqS1[s][0];
        ap_int<32> y0 = sat32(rshift_round_s(acc0, 23));
        ap_int<64> n10 = (ap_int<64>)(x0 * g_bqCoef[s][1])
                       - (ap_int<64>)(g_bqCoef[s][3] * y0) + g_bqS2[s][0];
        ap_int<64> n20 = (ap_int<64>)(x0 * g_bqCoef[s][2])
                       - (ap_int<64>)(g_bqCoef[s][4] * y0);
        g_bqS1[s][0] = n10;
        g_bqS2[s][0] = n20;

        ap_int<64> acc1 = (ap_int<64>)(x1 * g_bqCoef[s][0]) + g_bqS1[s][1];
        ap_int<32> y1 = sat32(rshift_round_s(acc1, 23));
        ap_int<64> n11 = (ap_int<64>)(x1 * g_bqCoef[s][1])
                       - (ap_int<64>)(g_bqCoef[s][3] * y1) + g_bqS2[s][1];
        ap_int<64> n21 = (ap_int<64>)(x1 * g_bqCoef[s][2])
                       - (ap_int<64>)(g_bqCoef[s][4] * y1);
        g_bqS1[s][1] = n11;
        g_bqS2[s][1] = n21;

        x0 = y0;
        x1 = y1;
    }
    yl = x0;
    yr = x1;
}

// ---------------------------------------------------------------------------
// Spectrum analyzer (1024-pt Hann FFT, 512 bins, 20 Hz over output frames)
// ---------------------------------------------------------------------------
static void spectrum_compute(int snapStart) {
#pragma HLS INLINE off
    for (int i = 0; i < SPEC_SIZE; i++) {
#pragma HLS PIPELINE II=1
        int idx = snapStart + i;
        if (idx >= SPEC_RING) {
            idx = idx - SPEC_RING;
        }
        int r = bitrev10(i);
        ap_int<64> prod = g_specRing[idx] * (ap_int<16>)HWDSP_HANN1024[i];
        g_wReA[r] = sat24(rshift_round_s(prod, 15));
        g_wImA[r] = 0;
    }
    fft_stages<SPEC_SIZE>(g_wReA, g_wImA, g_wReB, g_wImB, false);
    // N=1024 has 10 stages -> result is in buf A.
    // Phase A (II=1): squared magnitude |X|^2.
    for (int k = 0; k < SPEC_BINS; k++) {
#pragma HLS PIPELINE II=1
        ap_int<24> re = g_wReA[k];
        ap_int<24> im = g_wImA[k];
        ap_int<48> rr = re * re;
        ap_int<48> ii = im * im;
        g_specSq[k] = (ap_uint<48>)((ap_uint<64>)rr + (ap_uint<64>)ii);
    }
    // Phase B (sequential, shared radix-4 sqrt): h = isqrt(sq).
    for (int k = 0; k < SPEC_BINS; k++) {
        ap_uint<24> h = isqrt48((ap_uint<48>)g_specSq[k]);
        g_specSq[k] = (ap_uint<48>)h;
    }
    // Phase C (II=1): magnitude = clamp(round(h*131070, 21), 0, 65535).
    for (int k = 0; k < SPEC_BINS; k++) {
#pragma HLS PIPELINE II=1
        ap_uint<24> h = (ap_uint<24>)g_specSq[k];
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
        g_vNum[k] = 0;
        g_vDen[k] = 0;
        g_vRaw[k] = 0;
        g_dnAccumL[k] = 0;
        g_dnAccumR[k] = 0;
        g_dnPsdL[k] = 0;
        g_dnPsdR[k] = 0;
        g_dnPowL[k] = 0;
        g_dnPowR[k] = 0;
        g_dnNumL[k] = 0;
        g_dnNumR[k] = 0;
        g_dnDenL[k] = 0;
        g_dnDenR[k] = 0;
        g_dnGainL[k] = 0;
        g_dnGainR[k] = 0;
    }
    for (int s = 0; s < BIQUAD_STAGES; s++) {
        for (int ch = 0; ch < 2; ch++) {
            g_bqS1[s][ch] = 0;
            g_bqS2[s][ch] = 0;
        }
    }
    for (int i = 0; i < SPEC_RING; i++) {
        g_specRing[i] = 0;
    }
    for (int k = 0; k < SPEC_BINS; k++) {
        g_specBins[k] = 0;
        g_specSq[k] = 0;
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

    // Large state arrays: block RAM. Pipelined II=1 phases access each array
    // at most 1R+1W per cycle (ram_t2p); ping-pong FFT buffers need 2 same-
    // direction accesses per cycle per bank.
#pragma HLS BIND_STORAGE variable=g_inL type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_inR type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_lRe type=ram_t2p impl=bram
#pragma HLS BIND_STORAGE variable=g_lIm type=ram_t2p impl=bram
#pragma HLS BIND_STORAGE variable=g_rRe type=ram_t2p impl=bram
#pragma HLS BIND_STORAGE variable=g_rIm type=ram_t2p impl=bram
#pragma HLS BIND_STORAGE variable=g_olaL type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_olaR type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_vocalPrev type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_vNum type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_vDen type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_vRaw type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_dnAccumL type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_dnAccumR type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_dnPsdL type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_dnPsdR type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_dnPowL type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_dnPowR type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_dnNumL type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_dnNumR type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_dnDenL type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_dnDenR type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_dnGainL type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_dnGainR type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_specRing type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_specBins type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_specSq type=ram_s2p impl=bram
#pragma HLS BIND_STORAGE variable=g_wReA type=ram_t2p impl=bram
#pragma HLS BIND_STORAGE variable=g_wImA type=ram_t2p impl=bram
#pragma HLS BIND_STORAGE variable=g_wReB type=ram_t2p impl=bram
#pragma HLS BIND_STORAGE variable=g_wImB type=ram_t2p impl=bram
#pragma HLS BIND_STORAGE variable=HWDSP_TWRE type=rom_1p impl=bram
#pragma HLS BIND_STORAGE variable=HWDSP_TWIM type=rom_1p impl=bram
#pragma HLS BIND_STORAGE variable=HWDSP_HANN512 type=rom_1p impl=bram
#pragma HLS BIND_STORAGE variable=HWDSP_HANN1024 type=rom_1p impl=bram
#pragma HLS BIND_STORAGE variable=HWDSP_VOCAL_FLOOR_Q16 type=rom_1p impl=bram
#pragma HLS BIND_STORAGE variable=HWDSP_VOCAL_WEIGHT_Q16 type=rom_1p impl=bram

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
#pragma HLS PIPELINE II=1
        g_inL[i] = g_inL[i + HOP];
        g_inR[i] = g_inR[i + HOP];
    }
    for (int i = 0; i < HOP; i++) {
#pragma HLS PIPELINE II=1 style=flp
        hwdsp_axis32_t v = s_axis.read();
        ap_uint<32> d = v.data;
        ap_int<16> ls = (ap_int<16>)(d & 0xFFFF);
        ap_int<16> rs = (ap_int<16>)(d >> 16);
        g_inL[FRAME_SIZE - HOP + i] = ((ap_int<24>)ls) << 6;
        g_inR[FRAME_SIZE - HOP + i] = ((ap_int<24>)rs) << 6;
    }

    // ---- 2. Window + forward FFT L/R (ping-pong work buffers; 9 stages
    //         leave the result in B) ----
    for (int i = 0; i < FRAME_SIZE; i++) {
#pragma HLS PIPELINE II=1
        ap_int<64> wlProd = g_inL[i] * (ap_int<16>)HWDSP_HANN512[i];
        int r = bitrev9(i);
        g_wReA[r] = sat24(rshift_round_s(wlProd, 15));
        g_wImA[r] = 0;
    }
    fft_stages<FRAME_SIZE>(g_wReA, g_wImA, g_wReB, g_wImB, false);
    for (int i = 0; i < FRAME_SIZE; i++) {
#pragma HLS PIPELINE II=1
        g_lRe[i] = g_wReB[i];
        g_lIm[i] = g_wImB[i];
    }
    for (int i = 0; i < FRAME_SIZE; i++) {
#pragma HLS PIPELINE II=1
        ap_int<64> wrProd = g_inR[i] * (ap_int<16>)HWDSP_HANN512[i];
        int r = bitrev9(i);
        g_wReA[r] = sat24(rshift_round_s(wrProd, 15));
        g_wImA[r] = 0;
    }
    fft_stages<FRAME_SIZE>(g_wReA, g_wImA, g_wReB, g_wImB, false);
    for (int i = 0; i < FRAME_SIZE; i++) {
#pragma HLS PIPELINE II=1
        g_rRe[i] = g_wReB[i];
        g_rIm[i] = g_wImB[i];
    }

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

    // ---- 5. Inverse FFT L/R + synthesis window + overlap-add ----
    //         (load bit-reversed into A; 9 inverse stages -> result in B;
    //          the inverse imaginary part is not needed for OLA.)
    for (int i = 0; i < FRAME_SIZE; i++) {
#pragma HLS PIPELINE II=1
        int r = bitrev9(i);
        g_wReA[r] = g_lRe[i];
        g_wImA[r] = g_lIm[i];
    }
    fft_stages<FRAME_SIZE>(g_wReA, g_wImA, g_wReB, g_wImB, true);
    for (int i = 0; i < FRAME_SIZE; i++) {
#pragma HLS PIPELINE II=1
        ap_int<64> wlProd = g_wReB[i] * (ap_int<16>)HWDSP_HANN512[i];
        ap_int<24> ywl = sat24(rshift_round_s(wlProd, 15));
        g_olaL[i] = sat26((ap_int<64>)g_olaL[i] + (ap_int<64>)ywl);
    }
    for (int i = 0; i < FRAME_SIZE; i++) {
#pragma HLS PIPELINE II=1
        int r = bitrev9(i);
        g_wReA[r] = g_rRe[i];
        g_wImA[r] = g_rIm[i];
    }
    fft_stages<FRAME_SIZE>(g_wReA, g_wImA, g_wReB, g_wImB, true);
    for (int i = 0; i < FRAME_SIZE; i++) {
#pragma HLS PIPELINE II=1
        ap_int<64> wrProd = g_wReB[i] * (ap_int<16>)HWDSP_HANN512[i];
        ap_int<24> ywr = sat24(rshift_round_s(wrProd, 15));
        g_olaR[i] = sat26((ap_int<64>)g_olaR[i] + (ap_int<64>)ywr);
    }

    // ---- 7. Emit 128 frames from frame 4 onward ----
    g_frameIdx = g_frameIdx + 1;
    bool emitted_snapshot = false;
    if (g_frameIdx >= (FRAME_SIZE / HOP)) {
        bool snapDue = false;
        int snapStart = 0;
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

            // Spectrum ring push (always advances while streaming). The ring
            // is 1024+128 deep so the 1024-sample snapshot window is still
            // intact after the remaining frames of this hop are pushed.
            ap_int<32> mono = ((ap_int<32>)sl + (ap_int<32>)sr) << 5;
            g_specRing[g_specPos] = (ap_int<24>)mono;
            g_specPos = g_specPos + 1;
            if (g_specPos == SPEC_RING) {
                g_specPos = 0;
            }
            g_specTick = g_specTick + 1;
            if (g_specTick == SPEC_PERIOD) {
                g_specTick = 0;
                if (ctrl[3]) {
                    snapDue = true;
                    snapStart = g_specPos - SPEC_SIZE;
                    if (snapStart < 0) {
                        snapStart = snapStart + SPEC_RING;
                    }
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
        // Snapshot FFT runs once after the fixed 128-frame output loop so the
        // hop's hot loop has no conditional heavy call and bounded latency.
        if (snapDue) {
            spectrum_compute(snapStart);
            emitted_snapshot = true;
        }
    }

    // ---- 8. Emit 512 spectrum bins when a snapshot completed ----
    if (emitted_snapshot) {
        for (int k = 0; k < SPEC_BINS; k++) {
#pragma HLS PIPELINE II=1 style=flp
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
#pragma HLS PIPELINE II=1
        g_olaL[i] = g_olaL[i + HOP];
        g_olaR[i] = g_olaR[i + HOP];
    }
    for (int i = FRAME_SIZE - HOP; i < FRAME_SIZE; i++) {
#pragma HLS PIPELINE II=1
        g_olaL[i] = 0;
        g_olaR[i] = 0;
    }

    stat_noise_ready = g_dnReady;
    stat_noise_learning = g_dnLearning;
    stat_learn_progress = g_learnProgress;
    stat_spectrum_seq = g_specSeq;
    stat_error_sticky = g_errSticky;
}
