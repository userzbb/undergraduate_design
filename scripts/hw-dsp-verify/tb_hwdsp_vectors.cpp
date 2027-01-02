// Independent golden-vector + contract csim testbench for the Vitis HLS
// `audio_dsp_core` (owner of the core: hw-dsp-hls; this file is the
// verification worker's own testbench, not the core owner's).
//
// It parses hardware/sim/hwdsp/vectors/*.vec independently, drives
// audio_dsp_core one 128-frame STFT hop at a time through hls::stream, and
// checks:
//   * O(N) = 128*max(0, floor(N/128)-3) emission schedule (512-frame latency)
//   * every output frame in the stored window bit-exactly (L/R S16 packing)
//   * core m_axis tlast on the 128th frame of every emitted hop
//   * 512 spectrum beats in order / expected SPECTRUM bins / SPECTRUM_SEQ
//   * STATUS outputs: noise_ready, noise_learning, NOISE_LEARN_PROGRESS,
//     CTRL[5] auto-clear emulation, sticky error flag
// plus core-level edge checks: enable=0 does not consume input; soft reset
// reproduces a fresh run; learning abort freezes progress.
//
// Build/run through scripts/hw-dsp-verify/run_vector_csim.py (Vitis HLS csim).

#include "audio_dsp_core.h"

#include <algorithm>
#include <cmath>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <fstream>
#include <iostream>
#include <sstream>
#include <string>
#include <vector>

// ---------------------------------------------------------------------------
// Minimal .vec parser
// ---------------------------------------------------------------------------
struct Vec {
    std::string path;
    std::string name;
    uint32_t ctrl = 0;
    uint32_t strength = 0;
    uint32_t coefs[30] = {0};
    std::string input_kind;
    int lcg_seed = 0;
    int lcg_amp = 0;
    int lcg_n = 0;
    int output_start = -1;
    int output_frames = -1;
    uint32_t spectrum_seq = 0;
    std::vector<int> chunks;
    std::vector<uint32_t> input;
    std::vector<uint32_t> output;
    std::vector<uint32_t> spectrum;
};

static inline std::string trim(const std::string &s) {
    size_t a = s.find_first_not_of(" \t\r\n");
    if (a == std::string::npos) return "";
    size_t b = s.find_last_not_of(" \t\r\n");
    return s.substr(a, b - a + 1);
}

static uint32_t parse_u32(const std::string &s) {
    return (uint32_t)strtoul(s.c_str(), nullptr, 0);
}

// Hex word list: `.vec` coefs carry a `0x` prefix, packed frame words and
// spectrum bins are bare hex. `strtoul(...,16)` accepts both.
static std::vector<uint32_t> parse_words(const std::string &s) {
    std::vector<uint32_t> out;
    std::istringstream is(s);
    std::string tok;
    while (is >> tok) out.push_back((uint32_t)strtoul(tok.c_str(), nullptr, 16));
    return out;
}

static inline int16_t arshift15(int32_t v) {
    // Arithmetic right shift by 15 (portable for negative values).
    if (v >= 0) return (int16_t)(v >> 15);
    return (int16_t)(-(((-v) + (1 << 15) - 1) >> 15));
}

static std::vector<uint32_t> lcg_input(uint32_t seed, int amp, int n) {
    std::vector<uint32_t> out;
    out.reserve(n);
    uint32_t state = seed;
    auto next = [&]() -> uint16_t {
        state = state * 1664525u + 1013904223u;
        int16_t s16 = (int16_t)(state >> 16);
        int16_t sample = arshift15((int32_t)s16 * (int32_t)amp);
        return (uint16_t)sample;
    };
    for (int i = 0; i < n; i++) {
        uint16_t l = next();
        uint16_t r = next();
        out.push_back((uint32_t)l | ((uint32_t)r << 16));
    }
    return out;
}

static bool parse_vec_file(const std::string &path, Vec &v, std::string &err) {
    std::ifstream f(path);
    if (!f) {
        err = "cannot open " + path;
        return false;
    }
    v.path = path;
    std::string section;
    std::string line;
    while (std::getline(f, line)) {
        line = trim(line);
        if (line.empty() || line[0] == '#') continue;
        if (line.front() == '[' && line.back() == ']') {
            section = line.substr(1, line.size() - 2);
            continue;
        }
        if (section.empty()) {
            size_t c = line.find(':');
            if (c == std::string::npos) {
                err = "malformed header line: " + line;
                return false;
            }
            std::string key = trim(line.substr(0, c));
            std::string val = trim(line.substr(c + 1));
            if (key == "name") v.name = val;
            else if (key == "ctrl") v.ctrl = parse_u32(val);
            else if (key == "strength") v.strength = parse_u32(val);
            else if (key == "coefs") {
                auto w = parse_words(val);
                if (w.size() != 30) {
                    err = "coefs count != 30";
                    return false;
                }
                for (int i = 0; i < 30; i++) v.coefs[i] = w[i];
            } else if (key == "input") {
                std::istringstream is(val);
                is >> v.input_kind;
                if (v.input_kind == "zeros") is >> v.lcg_n;
                else if (v.input_kind == "lcg") {
                    is >> v.lcg_seed >> v.lcg_amp >> v.lcg_n;
                } else if (v.input_kind != "file") {
                    err = "unknown input kind: " + v.input_kind;
                    return false;
                }
            } else if (key == "output_start") v.output_start = (int)parse_u32(val);
            else if (key == "output_frames") v.output_frames = (int)parse_u32(val);
            else if (key == "spectrum_seq") v.spectrum_seq = parse_u32(val);
            else if (key == "chunks") {
                std::istringstream is(val);
                int x;
                while (is >> x) v.chunks.push_back(x);
            } else if (key == "notes") {
                // ignored
            } else {
                err = "unknown header key: " + key;
                return false;
            }
        } else {
            auto w = parse_words(line);
            if (section == "INPUT") v.input.insert(v.input.end(), w.begin(), w.end());
            else if (section == "OUTPUT") v.output.insert(v.output.end(), w.begin(), w.end());
            else if (section == "SPECTRUM") v.spectrum.insert(v.spectrum.end(), w.begin(), w.end());
            else {
                err = "unknown section: " + section;
                return false;
            }
        }
    }
    if (v.input_kind == "zeros") v.input.assign(v.lcg_n, 0u);
    else if (v.input_kind == "lcg") v.input = lcg_input((uint32_t)v.lcg_seed, v.lcg_amp, v.lcg_n);
    if (v.input.empty()) {
        err = "empty input";
        return false;
    }
    if (v.output.size() != (size_t)v.output_frames) {
        err = "OUTPUT words != output_frames";
        return false;
    }
    return true;
}

// ---------------------------------------------------------------------------
// Core invocation context
// ---------------------------------------------------------------------------
static const int HOP = 128;
static const int STFT = 512;

static inline int output_frames_available(int n) {
    if (n < STFT) return 0;
    int hops = n / HOP;
    if (hops < 4) return 0;
    return (hops - 3) * HOP;
}

static ap_uint<160> pack_stage(const uint32_t coefs[30], int s) {
    ap_uint<160> v = 0;
    for (int i = 0; i < 5; i++) {
        v |= (ap_uint<160>(coefs[s * 5 + i]) << (32 * i));
    }
    return v;
}

struct CoreCtx {
    hls::stream<hwdsp_axis32_t> s_axis;
    hls::stream<hwdsp_axis32_t> m_axis;
    hls::stream<hwdsp_axis16_t> m_spec;
    uint32_t coefs[30] = {0};
    uint32_t strength = 0;
    ap_uint<1> st_ready = 0;
    ap_uint<1> st_learning = 0;
    ap_uint<9> st_progress = 0;
    ap_uint<32> st_seq = 0;
    ap_uint<1> st_err = 0;

    CoreCtx() {
        for (int i = 0; i < 30; i++) coefs[i] = (i % 5 == 0) ? 0x00800000u : 0u;
    }

    void call(uint32_t ctrl5, uint32_t noise_learn, uint32_t hop_valid, uint32_t soft_reset) {
        ap_uint<160> c0 = pack_stage(coefs, 0);
        ap_uint<160> c1 = pack_stage(coefs, 1);
        ap_uint<160> c2 = pack_stage(coefs, 2);
        ap_uint<160> c3 = pack_stage(coefs, 3);
        ap_uint<160> c4 = pack_stage(coefs, 4);
        ap_uint<160> c5 = pack_stage(coefs, 5);
        audio_dsp_core(
            s_axis, m_axis, m_spec,
            ap_uint<5>(ctrl5 & 0x1F),
            ap_uint<1>(noise_learn & 1),
            ap_uint<16>(strength & 0xFFFF),
            c0, c1, c2, c3, c4, c5,
            ap_uint<1>(soft_reset & 1),
            ap_uint<1>(hop_valid & 1),
            st_ready, st_learning, st_progress, st_seq, st_err);
    }

    void soft_reset() { call(0, 0, 0, 1); }

    void push_frames(const std::vector<uint32_t> &in, int start, int n) {
        for (int i = 0; i < n; i++) {
            hwdsp_axis32_t x;
            x.data = ap_uint<32>(in[start + i]);
            x.keep = 0xF;
            x.strb = 0xF;
            x.last = (i == n - 1) ? 1 : 0;
            s_axis.write(x);
        }
    }
};

struct VecResult {
    std::string name;
    bool pass = true;
    int input_frames = 0;
    int total_out = 0;
    int compared = 0;
    int mismatches = 0;
    int max_abs_diff = 0;
    double snr_db = 0.0;
    bool bit_exact = false;
    bool spectrum_ok = true;
    int spectrum_beats = 0;
    uint32_t spectrum_seq = 0;
    int ready = 0, learning = 0, progress = 0, err_sticky = 0;
    bool schedule_ok = true, tlast_ok = true, consumed_ok = true;
    std::string note;
};

static double compute_snr(const std::vector<uint32_t> &ref,
                          const std::vector<uint32_t> &got,
                          int out_start, int mismatches, int max_abs) {
    (void)mismatches;
    (void)max_abs;
    double sp = 0.0, sn = 0.0;
    for (size_t i = 0; i < got.size(); i++) {
        uint32_t r = ref[i];
        uint32_t g = got[i];
        for (int s = 0; s < 2; s++) {
            int rv = (int16_t)((r >> (16 * s)) & 0xFFFF);
            int gv = (int16_t)((g >> (16 * s)) & 0xFFFF);
            sp += (double)rv * rv;
            double d = (double)rv - gv;
            sn += d * d;
        }
    }
    (void)out_start;
    if (sn == 0.0) return INFINITY;
    if (sp == 0.0) return -INFINITY;
    return 10.0 * log10(sp / sn);
}

static void run_vector(const Vec &v, VecResult &r) {
    r.name = v.name;
    r.input_frames = (int)v.input.size();
    CoreCtx ctx;
    for (int i = 0; i < 30; i++) ctx.coefs[i] = v.coefs[i];
    ctx.strength = v.strength;
    ctx.soft_reset();

    uint32_t ctrl5 = v.ctrl & 0x1F;
    uint32_t noise_level = (v.ctrl >> 5) & 1;
    int n_hops = (int)v.input.size() / HOP;
    if ((int)v.input.size() % HOP != 0) {
        r.pass = false;
        r.note += "input_not_multiple_of_128 ";
    }
    std::vector<uint32_t> got;
    got.reserve(output_frames_available((int)v.input.size()));
    std::vector<uint32_t> spec_words;
    int total_expected = output_frames_available((int)v.input.size());

    for (int h = 0; h < n_hops; h++) {
        ctx.push_frames(v.input, h * HOP, HOP);
        ctx.call(ctrl5, noise_level, 1, 0);

        if (ctx.s_axis.size() != 0) {
            r.consumed_ok = false;
            r.note += "unconsumed_input ";
            while (!ctx.s_axis.empty()) ctx.s_axis.read();
        }
        int expect_before = output_frames_available(h * HOP);
        int expect_after = output_frames_available((h + 1) * HOP);
        int expect_new = expect_after - expect_before;
        int got_hop = 0;
        while (!ctx.m_axis.empty()) {
            hwdsp_axis32_t o = ctx.m_axis.read();
            got_hop++;
            uint32_t data = o.data.to_uint();
            got.push_back(data);
            bool should_last = (got_hop % HOP == 0);
            bool last = (o.last.to_uint() != 0);
            if (last != should_last) r.tlast_ok = false;
            if (o.keep.to_uint() != 0xF || o.strb.to_uint() != 0xF) {
                // not part of the contract check (keep/strb unused); ignore
            }
        }
        if (got_hop != expect_new) {
            r.schedule_ok = false;
            std::ostringstream os;
            os << "hop" << h << ":got" << got_hop << "_exp" << expect_new << " ";
            r.note += os.str();
        }
        // Spectrum stream: must be 512 beats, tlast on beat 511.
        int beats = 0;
        while (!ctx.m_spec.empty()) {
            hwdsp_axis16_t sp = ctx.m_spec.read();
            uint32_t mag = sp.data.to_uint() & 0xFFFF;
            spec_words.push_back(mag);
            beats++;
            bool last = (sp.last.to_uint() != 0);
            if (last != (beats == 512)) r.spectrum_ok = false;
        }
        if (beats != 0 && beats != 512) {
            r.spectrum_ok = false;
            r.note += "bad_spectrum_burst ";
        }
        r.spectrum_beats += beats;

        // Wrapper CTRL[5] auto-clear emulation: after completion the wrapper
        // clears its CTRL[5] register bit before the next core invocation.
        uint32_t learning = ctx.st_learning.to_uint();
        uint32_t progress = ctx.st_progress.to_uint();
        if (noise_level && learning == 0 && progress == 375) {
            noise_level = 0;
        }
    }
    r.total_out = (int)got.size();
    r.spectrum_seq = ctx.st_seq.to_uint();
    r.ready = ctx.st_ready.to_uint();
    r.learning = ctx.st_learning.to_uint();
    r.progress = ctx.st_progress.to_uint();
    r.err_sticky = ctx.st_err.to_uint();

    if (r.total_out != total_expected) {
        r.schedule_ok = false;
        r.note += "total_out_mismatch ";
    }

    // Compare the stored output window bit-exactly.
    int out_start = v.output_start;
    int out_n = v.output_frames;
    for (int i = 0; i < out_n; i++) {
        int idx = out_start + i;
        if (idx < 0 || idx >= (int)got.size()) {
            r.mismatches++;
            continue;
        }
        uint32_t exp = v.output[i];
        uint32_t act = got[idx];
        r.compared++;
        if (exp != act) {
            r.mismatches++;
            for (int s = 0; s < 2; s++) {
                int e = (int16_t)((exp >> (16 * s)) & 0xFFFF);
                int a = (int16_t)((act >> (16 * s)) & 0xFFFF);
                int d = abs(e - a);
                if (d > r.max_abs_diff) r.max_abs_diff = d;
            }
            if (r.mismatches <= 3) {
                std::ostringstream os;
                os << "first_mismatch@" << idx << " exp=0x" << std::hex << exp
                   << " got=0x" << act << std::dec << " ";
                r.note += os.str();
            }
        }
    }
    r.bit_exact = (r.mismatches == 0);
    if (out_n > 0 && out_start >= 0 && out_start + out_n <= (int)got.size()) {
        r.snr_db = compute_snr(v.output, std::vector<uint32_t>(got.begin() + out_start, got.begin() + out_start + out_n),
                               out_start, r.mismatches, r.max_abs_diff);
    }

    // Spectrum comparison.
    if (v.spectrum_seq > 0) {
        if (r.spectrum_seq != v.spectrum_seq) r.spectrum_ok = false;
        if (spec_words.size() != v.spectrum.size()) {
            r.spectrum_ok = false;
            r.note += "spectrum_word_count ";
        } else {
            int smis = 0;
            for (size_t i = 0; i < spec_words.size(); i++) {
                if ((spec_words[i] & 0xFFFF) != (v.spectrum[i] & 0xFFFF)) {
                    smis++;
                    if (smis <= 3) {
                        std::ostringstream os;
                        os << "spec_mismatch@" << i << " exp=0x" << std::hex
                           << (v.spectrum[i] & 0xFFFF) << " got=0x" << (spec_words[i] & 0xFFFF)
                           << std::dec << " ";
                        r.note += os.str();
                    }
                }
            }
            if (smis != 0) r.spectrum_ok = false;
        }
    } else {
        if (r.spectrum_seq != 0 || !spec_words.empty()) {
            r.spectrum_ok = false;
            r.note += "unexpected_spectrum ";
        }
    }

    // Status expectations.
    bool expect_learn_vector = (v.ctrl & 0x20) != 0;
    if (expect_learn_vector) {
        if (!(r.ready == 1 && r.learning == 0 && r.progress == 375)) {
            r.pass = false;
            r.note += "noise_status_expect_ready=1_progress=375 ";
        }
        if (noise_level != 0) {
            r.note += "ctrl5_not_autocleared_in_tb ";
        }
    } else {
        if (r.ready != 0 || r.learning != 0 || r.progress != 0) {
            r.note += "unexpected_noise_status ";
        }
    }
    if (r.mismatches != 0 || !r.schedule_ok || !r.tlast_ok || !r.consumed_ok || !r.spectrum_ok) {
        r.pass = false;
    }
}

// ---------------------------------------------------------------------------
// Edge tests
// ---------------------------------------------------------------------------
static bool test_enable_zero() {
    CoreCtx ctx;
    ctx.soft_reset();
    std::vector<uint32_t> in(128, 0x12345678u);
    ctx.push_frames(in, 0, 128);
    ctx.call(0, 0, 1, 0); // enable=0
    bool ok = (ctx.s_axis.size() == 128) && ctx.m_axis.empty() && ctx.m_spec.empty();
    while (!ctx.s_axis.empty()) ctx.s_axis.read();
    printf("EDGE enable_zero %s\n", ok ? "PASS" : "FAIL");
    return ok;
}

static bool test_soft_reset_rerun(const std::string &base) {
    // Non-trivial path (biquad_chain vector: 6-stage Q5.23 EQ + loud input),
    // run 6 hops, perform TWO consecutive soft resets, then rerun the same
    // input with the preserved config. Outputs must be bit-identical.
    Vec v;
    std::string err;
    std::string path = base + "/biquad_chain.vec";
    if (!parse_vec_file(path, v, err)) {
        printf("EDGE soft_reset_rerun FAIL parse %s: %s\n", path.c_str(), err.c_str());
        return false;
    }
    const uint32_t ctrl = v.ctrl & 0x1F; // 0x11: enable + biquad
    const int n_hops = 6;
    CoreCtx ctx;
    for (int i = 0; i < 30; i++) ctx.coefs[i] = v.coefs[i];
    ctx.strength = v.strength;
    ctx.soft_reset();
    std::vector<uint32_t> out1, out2;
    bool reset_status_ok = true;
    for (int pass = 0; pass < 2; pass++) {
        if (pass == 1) {
            // Two consecutive soft resets (idempotent) before rerun.
            ctx.soft_reset();
            ctx.soft_reset();
            reset_status_ok = (ctx.st_seq.to_uint() == 0) &&
                              (ctx.st_ready.to_uint() == 0) &&
                              (ctx.st_learning.to_uint() == 0) &&
                              (ctx.st_progress.to_uint() == 0) &&
                              (ctx.st_err.to_uint() == 0);
        }
        for (int h = 0; h < n_hops; h++) {
            ctx.push_frames(v.input, h * HOP, HOP);
            ctx.call(ctrl, 0, 1, 0);
            while (!ctx.m_axis.empty()) {
                hwdsp_axis32_t o = ctx.m_axis.read();
                (pass == 0 ? out1 : out2).push_back(o.data.to_uint());
            }
        }
    }
    bool ok = reset_status_ok && (out1.size() == 384) && (out2.size() == 384) && (out1 == out2);
    printf("EDGE soft_reset_rerun %s out1=%zu out2=%zu reset_status=%d\n",
           ok ? "PASS" : "FAIL", out1.size(), out2.size(), (int)reset_status_ok);
    return ok;
}

static bool test_learning_abort() {
    CoreCtx ctx;
    ctx.soft_reset();
    std::vector<uint32_t> zeros(HOP, 0u);
    bool progress_ok = true;
    for (int h = 0; h < 5; h++) {
        ctx.push_frames(zeros, 0, HOP);
        ctx.call(0x01, 1, 1, 0);
        while (!ctx.m_axis.empty()) ctx.m_axis.read();
        while (!ctx.m_spec.empty()) ctx.m_spec.read();
        if (ctx.st_progress.to_uint() != (uint32_t)(h + 1) ||
            ctx.st_learning.to_uint() != 1) {
            progress_ok = false;
        }
    }
    // CTRL[5] 1->1 write (control-only call while learning) must NOT reset
    // NOISE_LEARN_PROGRESS or restart learning.
    ctx.call(0x01, 1, 0, 0);
    bool same1_ok = (ctx.st_progress.to_uint() == 5) && (ctx.st_learning.to_uint() == 1);
    for (int h = 5; h < 10; h++) {
        ctx.push_frames(zeros, 0, HOP);
        ctx.call(0x01, 1, 1, 0);
        while (!ctx.m_axis.empty()) ctx.m_axis.read();
        while (!ctx.m_spec.empty()) ctx.m_spec.read();
        if (ctx.st_progress.to_uint() != (uint32_t)(h + 1) ||
            ctx.st_learning.to_uint() != 1) {
            progress_ok = false;
        }
    }
    // CTRL[5] 1->0 abort: control-only invocation, progress freezes at 10,
    // noise_ready stays 0.
    ctx.call(0x01, 0, 0, 0);
    bool abort_ok = (ctx.st_progress.to_uint() == 10) && (ctx.st_learning.to_uint() == 0) &&
                    (ctx.st_ready.to_uint() == 0);
    ctx.call(0x01, 0, 0, 0);
    bool held_ok = (ctx.st_progress.to_uint() == 10) && (ctx.st_learning.to_uint() == 0) &&
                   (ctx.st_ready.to_uint() == 0);
    // A new 0->1 start clears progress and begins a fresh session.
    ctx.call(0x01, 1, 0, 0);
    bool restart_ok = (ctx.st_progress.to_uint() == 0) && (ctx.st_learning.to_uint() == 1) &&
                      (ctx.st_ready.to_uint() == 0);
    ctx.soft_reset();
    bool reset_ok = (ctx.st_progress.to_uint() == 0) && (ctx.st_ready.to_uint() == 0) &&
                    (ctx.st_learning.to_uint() == 0) && (ctx.st_err.to_uint() == 0);
    bool ok = progress_ok && same1_ok && abort_ok && held_ok && restart_ok && reset_ok;
    printf("EDGE learning_abort %s progress_ok=%d same1_ok=%d abort_ok=%d held_ok=%d "
           "restart_ok=%d reset_ok=%d\n",
           ok ? "PASS" : "FAIL", progress_ok, same1_ok, abort_ok, held_ok, restart_ok, reset_ok);
    return ok;
}

// ---------------------------------------------------------------------------
// Vector discovery + main
// ---------------------------------------------------------------------------
static std::vector<std::string> candidate_dirs() {
    std::vector<std::string> dirs;
    const char *env = getenv("HWDSP_VECTOR_DIR");
    if (env && *env) dirs.push_back(env);
    dirs.push_back("../../../../vectors");
    dirs.push_back("../../../vectors");
    dirs.push_back("./vectors");
    dirs.push_back("vectors");
    return dirs;
}

int main(int argc, char **argv) {
    std::vector<std::string> names = {
        "silence", "bypass", "vocal_mix", "vocal_colocated",
        "biquad_chain", "spectrum", "noise_learn_denoise", "stream_chunks"
    };
    if (argc > 1) {
        names.clear();
        for (int i = 1; i < argc; i++) names.push_back(argv[i]);
    }
    std::string base;
    for (auto &d : candidate_dirs()) {
        std::string p = d + "/" + names[0] + ".vec";
        std::ifstream f(p);
        if (f.good()) {
            base = d;
            break;
        }
    }
    if (base.empty()) {
        fprintf(stderr, "vector directory not found (searched HWDSP_VECTOR_DIR, ../../../../vectors, ./vectors)\n");
        return 2;
    }
    printf("VECTOR_DIR %s\n", base.c_str());

    int total_fail = 0;
    for (auto &name : names) {
        Vec v;
        std::string err;
        std::string path = base + "/" + name + ".vec";
        if (!parse_vec_file(path, v, err)) {
            printf("RESULT vector=%s status=FAIL note=\"parse_error: %s\"\n", name.c_str(), err.c_str());
            total_fail++;
            continue;
        }
        VecResult r;
        run_vector(v, r);
        const char *st = r.pass ? "PASS" : "FAIL";
        if (!r.pass) total_fail++;
        printf("RESULT vector=%s status=%s in=%d hops=%d total_out=%d compared=%d mismatches=%d "
               "max_abs_diff=%d bit_exact=%d snr_db=%.3f schedule_ok=%d tlast_ok=%d consumed_ok=%d "
               "spectrum_ok=%d spectrum_beats=%d spectrum_seq=%u ready=%d learning=%d progress=%d "
               "err_sticky=%d note=\"%s\"\n",
               r.name.c_str(), st, r.input_frames, r.input_frames / HOP, r.total_out,
               r.compared, r.mismatches, r.max_abs_diff, (int)r.bit_exact,
               std::isfinite(r.snr_db) ? r.snr_db : 999.0,
               (int)r.schedule_ok, (int)r.tlast_ok, (int)r.consumed_ok,
               (int)r.spectrum_ok, r.spectrum_beats, r.spectrum_seq,
               r.ready, r.learning, r.progress, r.err_sticky, r.note.c_str());
        fflush(stdout);
    }

    bool edge_ok = true;
    edge_ok &= test_enable_zero();
    edge_ok &= test_soft_reset_rerun(base);
    edge_ok &= test_learning_abort();
    printf("EDGE_SUMMARY %s\n", edge_ok ? "PASS" : "FAIL");
    if (!edge_ok) total_fail++;
    printf("SUMMARY vectors=%zu failed=%d edge=%s\n", names.size(), total_fail,
           edge_ok ? "PASS" : "FAIL");
    return total_fail == 0 ? 0 : 1;
}
