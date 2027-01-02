// tb_hwdsp_csim.cpp — C-simulation testbench for audio_dsp_core.
//
// Reads the committed golden vectors hardware/sim/hwdsp/vectors/*.vec
// (hwdsp-vector v1) and runs the synthesizable HLS core against them:
//   * configures CTRL/DENOISE_STRENGTH/BIQUAD_COEF like the register wrapper,
//   * feeds 128 input frames per core invocation (one STFT hop),
//   * captures m_axis output frames and m_spec spectrum snapshots,
//   * compares output frames and spectrum bins bit-exactly,
//   * checks noise-learn status invariants for noise_learn_denoise.
//
// The vector directory is resolved relative to this source file
// (<repo>/hardware/hls/tb -> <repo>/hardware/sim/hwdsp/vectors), so the
// testbench works from the Vitis csim build directory and from any cwd.

#include "audio_dsp_core.h"

#include <cstdint>
#include <cstdio>
#include <cstring>
#include <fstream>
#include <sstream>
#include <string>
#include <vector>

namespace {

const char *kVectorNames[] = {
    "silence",
    "bypass",
    "vocal_mix",
    "vocal_colocated",
    "biquad_chain",
    "spectrum",
    "noise_learn_denoise",
    "stream_chunks",
};

struct Coefs {
    int32_t b0 = 0, b1 = 0, b2 = 0, a1 = 0, a2 = 0;
};

struct Vector {
    std::string name;
    uint32_t ctrl = 0;
    uint32_t strength = 0;
    Coefs coefs[6];
    std::string inputKind = "file";
    int inputFrames = 0;
    uint32_t lcgSeed = 0;
    int lcgAmp = 0;
    int outputStart = 0;
    int outputFrames = 0;
    uint32_t spectrumSeq = 0;
    std::vector<uint32_t> input;   // packed frames (file/zeros/lcg materialized)
    std::vector<uint32_t> output;  // packed expected frames
    std::vector<uint16_t> spectrum;
};

std::string trim(const std::string &s) {
    size_t a = 0;
    while (a < s.size() && (s[a] == ' ' || s[a] == '\t' || s[a] == '\r' || s[a] == '\n')) a++;
    size_t b = s.size();
    while (b > a && (s[b - 1] == ' ' || s[b - 1] == '\t' || s[b - 1] == '\r' || s[b - 1] == '\n')) b--;
    return s.substr(a, b - a);
}

uint32_t parseHex32(const std::string &s) {
    return (uint32_t)strtoul(s.c_str(), nullptr, 16);
}

int16_t lcgNext(uint32_t &state, int amp) {
    state = state * 1664525u + 1013904223u;
    int32_t s16 = (int32_t)(int16_t)(state >> 16);
    return (int16_t)((s16 * (int32_t)amp) >> 15);
}

std::vector<uint32_t> parsePackedFrames(const std::string &line) {
    std::vector<uint32_t> out;
    std::istringstream is(line);
    std::string tok;
    while (is >> tok) {
        out.push_back(parseHex32(tok));
    }
    return out;
}

bool readVector(const std::string &path, Vector &v) {
    std::ifstream f(path);
    if (!f) {
        std::fprintf(stderr, "cannot open vector %s\n", path.c_str());
        return false;
    }
    std::string line;
    std::string section;
    int coefCount = 0;
    int specCount = 0;
    while (std::getline(f, line)) {
        std::string t = trim(line);
        if (t.empty() || t[0] == '#') continue;
        if (t.front() == '[' && t.back() == ']') {
            section = t.substr(1, t.size() - 2);
            continue;
        }
        if (section.empty()) {
            size_t pos = t.find(':');
            if (pos == std::string::npos) {
                std::fprintf(stderr, "%s: malformed header '%s'\n", path.c_str(), t.c_str());
                return false;
            }
            std::string key = trim(t.substr(0, pos));
            std::string val = trim(t.substr(pos + 1));
            std::istringstream is(val);
            if (key == "name") {
                v.name = val;
            } else if (key == "ctrl") {
                v.ctrl = parseHex32(val);
            } else if (key == "strength") {
                v.strength = (uint32_t)strtoul(val.c_str(), nullptr, 10);
            } else if (key == "coefs") {
                std::string tok;
                while (is >> tok) {
                    uint32_t w = parseHex32(tok);
                    if (coefCount < 30) {
                        int s = coefCount / 5;
                        int c = coefCount % 5;
                        int32_t sw = (int32_t)w;
                        if (c == 0) v.coefs[s].b0 = sw;
                        else if (c == 1) v.coefs[s].b1 = sw;
                        else if (c == 2) v.coefs[s].b2 = sw;
                        else if (c == 3) v.coefs[s].a1 = sw;
                        else v.coefs[s].a2 = sw;
                    }
                    coefCount++;
                }
            } else if (key == "input") {
                std::istringstream ins(val);
                std::string kind;
                ins >> kind;
                v.inputKind = kind;
                if (kind == "zeros") {
                    ins >> v.inputFrames;
                } else if (kind == "lcg") {
                    ins >> v.lcgSeed >> v.lcgAmp >> v.inputFrames;
                }
            } else if (key == "output_start") {
                v.outputStart = atoi(val.c_str());
            } else if (key == "output_frames") {
                v.outputFrames = atoi(val.c_str());
            } else if (key == "spectrum_seq") {
                v.spectrumSeq = (uint32_t)strtoul(val.c_str(), nullptr, 10);
            }
            // chunks/notes are not needed for bit-exact content verification.
        } else if (section == "INPUT") {
            auto words = parsePackedFrames(t);
            v.input.insert(v.input.end(), words.begin(), words.end());
        } else if (section == "OUTPUT") {
            auto words = parsePackedFrames(t);
            v.output.insert(v.output.end(), words.begin(), words.end());
        } else if (section == "SPECTRUM") {
            std::istringstream is(t);
            std::string tok;
            while (is >> tok) {
                v.spectrum.push_back((uint16_t)strtoul(tok.c_str(), nullptr, 16));
                specCount++;
            }
        }
    }
    if (v.inputKind == "file") {
        v.inputFrames = (int)v.input.size();
    } else if (v.inputKind == "zeros") {
        v.input.assign(v.inputFrames, 0u);
    } else if (v.inputKind == "lcg") {
        v.input.resize(v.inputFrames);
        uint32_t state = v.lcgSeed;
        for (int i = 0; i < v.inputFrames; i++) {
            uint16_t l = (uint16_t)lcgNext(state, v.lcgAmp);
            uint16_t r = (uint16_t)lcgNext(state, v.lcgAmp);
            v.input[i] = (uint32_t)l | ((uint32_t)r << 16);
        }
    }
    return true;
}

ap_uint<160> packStage(const Coefs &c) {
    ap_uint<160> p = (ap_uint<160>)(uint32_t)c.a2;
    p = (p << 32) | (ap_uint<160>)(uint32_t)c.a1;
    p = (p << 32) | (ap_uint<160>)(uint32_t)c.b2;
    p = (p << 32) | (ap_uint<160>)(uint32_t)c.b1;
    p = (p << 32) | (ap_uint<160>)(uint32_t)c.b0;
    return p;
}

struct CoreCfg {
    ap_uint<5> ctrl = 0;
    ap_uint<1> learn = 0;
    ap_uint<16> strength = 0;
    ap_uint<160> coef[6];
};

struct CoreStatus {
    ap_uint<1> noiseReady = 0;
    ap_uint<1> noiseLearning = 0;
    ap_uint<9> learnProgress = 0;
    ap_uint<32> spectrumSeq = 0;
    ap_uint<1> errorSticky = 0;
};

void callCore(hls::stream<hwdsp_axis32_t> &in,
              hls::stream<hwdsp_axis32_t> &out,
              hls::stream<hwdsp_axis16_t> &spec,
              const CoreCfg &cfg,
              bool softReset,
              bool hopValid,
              CoreStatus &st) {
    audio_dsp_core(in, out, spec,
                   cfg.ctrl, cfg.learn, cfg.strength,
                   cfg.coef[0], cfg.coef[1], cfg.coef[2],
                   cfg.coef[3], cfg.coef[4], cfg.coef[5],
                   (ap_uint<1>)(softReset ? 1 : 0),
                   (ap_uint<1>)(hopValid ? 1 : 0),
                   st.noiseReady, st.noiseLearning, st.learnProgress,
                   st.spectrumSeq, st.errorSticky);
}

std::vector<uint32_t> makeLcgFrames(uint32_t seed, int amp, int n) {
    std::vector<uint32_t> out(n);
    uint32_t state = seed;
    for (int i = 0; i < n; i++) {
        uint16_t l = (uint16_t)lcgNext(state, amp);
        uint16_t r = (uint16_t)lcgNext(state, amp);
        out[i] = (uint32_t)l | ((uint32_t)r << 16);
    }
    return out;
}

struct RunResult {
    bool pass = false;
    int outFrames = 0;
    int comparedFrames = 0;
    int frameMismatches = 0;
    int specMismatches = 0;
    bool statusOk = false;
    bool errorSticky = false;
    uint32_t seq = 0;
    uint16_t learnProgress = 0;
    bool noiseReady = false;
    bool noiseLearning = false;
};

RunResult runVector(const Vector &v, bool verbose) {
    RunResult r;
    hls::stream<hwdsp_axis32_t> in;
    hls::stream<hwdsp_axis32_t> out;
    hls::stream<hwdsp_axis16_t> spec;

    CoreCfg cfg;
    cfg.ctrl = (ap_uint<5>)(v.ctrl & 0x1F);
    cfg.learn = (ap_uint<1>)((v.ctrl >> 5) & 1);
    cfg.strength = (ap_uint<16>)(v.strength & 0xFFFF);
    for (int s = 0; s < 6; s++) cfg.coef[s] = packStage(v.coefs[s]);
    CoreStatus st;

    // Power-on / soft reset invocation (wrapper applies CTRL[7], keeps regs).
    callCore(in, out, spec, cfg, true, false, st);

    // Config-only invocation: latches CTRL[5] 0->1 (noise learning start).
    callCore(in, out, spec, cfg, false, false, st);
    if ((st.learnProgress == 375) && !(bool)st.noiseLearning && (bool)cfg.learn) {
        cfg.learn = 0;
    }

    std::vector<uint32_t> captured;
    std::vector<uint16_t> lastSnapshot;
    std::vector<uint16_t> snapCur;
    uint32_t specSnapCount = 0;
    int hops = v.inputFrames / 128;
    (void)hops;

    for (int pos = 0; pos < v.inputFrames; pos += 128) {
        // Feed one hop (128 frames). All golden vectors are multiples of 128.
        for (int i = 0; i < 128 && pos + i < v.inputFrames; i++) {
            hwdsp_axis32_t beat;
            beat.data = (ap_uint<32>)v.input[pos + i];
            beat.keep = 0xF;
            beat.strb = 0xF;
            beat.last = (i == 127) ? 1 : 0;
            in.write(beat);
        }
        callCore(in, out, spec, cfg, false, true, st);

        // Auto-clear CTRL[5] on learning completion (wrapper responsibility).
        if ((st.learnProgress == 375) && !(bool)st.noiseLearning && (bool)cfg.learn) {
            cfg.learn = 0;
        }

        while (!out.empty()) {
            hwdsp_axis32_t o = out.read();
            captured.push_back((uint32_t)o.data);
        }
        while (!spec.empty()) {
            hwdsp_axis16_t s = spec.read();
            snapCur.push_back((uint16_t)s.data);
            if ((bool)s.last) {
                lastSnapshot = snapCur;
                snapCur.clear();
                specSnapCount++;
            }
        }
    }

    r.outFrames = (int)captured.size();
    if (v.outputStart + v.outputFrames > r.outFrames) {
        if (verbose) {
            std::printf("  %s: produced %d output frames, expected at least %d\n",
                        v.name.c_str(), r.outFrames, v.outputStart + v.outputFrames);
        }
        return r;
    }
    for (int i = 0; i < v.outputFrames; i++) {
        uint32_t got = captured[v.outputStart + i];
        uint32_t exp = v.output[i];
        r.comparedFrames++;
        if (got != exp) {
            if (r.frameMismatches < 8 && verbose) {
                int16_t gl = (int16_t)(got & 0xFFFF), gr = (int16_t)(got >> 16);
                int16_t el = (int16_t)(exp & 0xFFFF), er = (int16_t)(exp >> 16);
                std::printf("  %s: frame[%d] got L=%d R=%d expected L=%d R=%d\n",
                            v.name.c_str(), v.outputStart + i, gl, gr, el, er);
            }
            r.frameMismatches++;
        }
    }

    // Spectrum comparison when the vector checks it.
    r.seq = (uint32_t)st.spectrumSeq;
    r.learnProgress = (uint16_t)st.learnProgress;
    r.noiseReady = (bool)st.noiseReady;
    r.noiseLearning = (bool)st.noiseLearning;
    r.errorSticky = (bool)st.errorSticky;
    if (v.spectrumSeq > 0) {
        if (r.seq != v.spectrumSeq) {
            r.specMismatches++;
        }
        if (lastSnapshot.size() != 512) {
            r.specMismatches++;
        } else {
            for (int k = 0; k < 512; k++) {
                if (lastSnapshot[k] != v.spectrum[k]) {
                    if (r.specMismatches < 8 && verbose) {
                        std::printf("  %s: spectrum[%d] got %u expected %u\n",
                                    v.name.c_str(), k, lastSnapshot[k], v.spectrum[k]);
                    }
                    r.specMismatches++;
                }
            }
        }
    } else {
        if (r.seq != 0) r.specMismatches++;
    }

    r.statusOk = true;
    if (v.name == "noise_learn_denoise") {
        r.statusOk = r.noiseReady && !r.noiseLearning && (r.learnProgress == 375);
    }
    r.pass = (r.frameMismatches == 0) && (r.specMismatches == 0) && r.statusOk;
    return r;
}

} // namespace

int main() {
    std::string tbFile = __FILE__;
    size_t slash = tbFile.find_last_of("/\\");
    std::string tbDir = (slash == std::string::npos) ? "." : tbFile.substr(0, slash);
    std::string vecDir = tbDir + "/../../sim/hwdsp/vectors";

    std::printf("HWDSP csim: vector dir = %s\n", vecDir.c_str());
    int total = 0;
    int failed = 0;
    for (const char *name : kVectorNames) {
        std::string path = vecDir + "/" + name + ".vec";
        Vector v;
        if (!readVector(path, v)) {
            std::printf("FAIL %-20s (cannot read %s)\n", name, path.c_str());
            failed++;
            total++;
            continue;
        }
        RunResult r = runVector(v, true);
        total++;
        if (!r.pass) failed++;
        std::printf("%s %-20s in=%5d out=%5d cmp=%4d frameErr=%d specErr=%d seq=%u prog=%u ready=%d learning=%d err=%d\n",
                    r.pass ? "PASS" : "FAIL", name, v.inputFrames, r.outFrames,
                    r.comparedFrames, r.frameMismatches, r.specMismatches,
                    r.seq, (unsigned)r.learnProgress, (int)r.noiseReady,
                    (int)r.noiseLearning, (int)r.errorSticky);
    }

    // ------------------------------------------------------------------
    // Control-path tests: reset/enable, CTRL[5] edges, soft reset
    // idempotence + clean re-priming, spectrum snapshot sequencing.
    // ------------------------------------------------------------------
    {
        hls::stream<hwdsp_axis32_t> in, out;
        hls::stream<hwdsp_axis16_t> spec;
        CoreCfg cfg;
        CoreStatus st;
        // Reset -> all status zero; repeated control-only calls are side-effect free.
        callCore(in, out, spec, cfg, true, false, st);
        bool ok = !(bool)st.noiseReady && !(bool)st.noiseLearning &&
                  (unsigned)st.learnProgress == 0 && (uint32_t)st.spectrumSeq == 0 &&
                  !(bool)st.errorSticky;
        callCore(in, out, spec, cfg, false, false, st);
        callCore(in, out, spec, cfg, false, false, st);
        ok = ok && !(bool)st.noiseReady && !(bool)st.noiseLearning &&
             (unsigned)st.learnProgress == 0 && (uint32_t)st.spectrumSeq == 0;
        // Enable=0 + hop_valid=1 must not consume or emit.
        cfg.ctrl = 0;
        for (int i = 0; i < 128; i++) {
            hwdsp_axis32_t b;
            b.data = (ap_uint<32>)(0x12345678u + i);
            b.keep = 0xF; b.strb = 0xF; b.last = (i == 127);
            in.write(b);
        }
        callCore(in, out, spec, cfg, false, true, st);
        ok = ok && out.empty() && spec.empty();
        ok = ok && ((int)in.size() == 128);
        while (!in.empty()) (void)in.read();
        std::printf("%s control_reset_enable0\n", ok ? "PASS" : "FAIL");
        total++;
        if (!ok) failed++;
    }

    {
        // CTRL[5] rising-edge semantics: 1->1 rewrite has no effect, 1->0
        // abort freezes progress and clears profile/ready, restart clears.
        hls::stream<hwdsp_axis32_t> in, out;
        hls::stream<hwdsp_axis16_t> spec;
        CoreCfg cfg;
        CoreStatus st;
        Coefs idc;
        idc.b0 = 1 << 23;
        for (int s = 0; s < 6; s++) cfg.coef[s] = packStage(idc);
        cfg.ctrl = (ap_uint<5>)((1 << 0) | (1 << 2)); // enable + denoise
        cfg.learn = 1;
        cfg.strength = 16384;
        auto pushHop = [&](const std::vector<uint32_t> &w, int pos) {
            for (int i = 0; i < 128; i++) {
                hwdsp_axis32_t b;
                b.data = (ap_uint<32>)w[pos + i];
                b.keep = 0xF; b.strb = 0xF; b.last = (i == 127);
                in.write(b);
            }
        };
        auto drain = [&]() { while (!out.empty()) (void)out.read(); while (!spec.empty()) (void)spec.read(); };
        std::vector<uint32_t> w = makeLcgFrames(2027, 6000, 128 * 16);
        callCore(in, out, spec, cfg, true, false, st);
        callCore(in, out, spec, cfg, false, false, st); // 0->1 start
        bool ok = (bool)st.noiseLearning && (unsigned)st.learnProgress == 0 && !(bool)st.noiseReady;
        for (int h = 0; h < 5; h++) { pushHop(w, h * 128); callCore(in, out, spec, cfg, false, true, st); drain(); }
        ok = ok && (bool)st.noiseLearning && (unsigned)st.learnProgress == 5;
        // 1->1 rewrite: no restart, progress untouched; repeated status reads idle.
        callCore(in, out, spec, cfg, false, false, st);
        callCore(in, out, spec, cfg, false, false, st);
        ok = ok && (bool)st.noiseLearning && (unsigned)st.learnProgress == 5;
        for (int h = 5; h < 7; h++) { pushHop(w, h * 128); callCore(in, out, spec, cfg, false, true, st); drain(); }
        ok = ok && (bool)st.noiseLearning && (unsigned)st.learnProgress == 7;
        // 1->0 abort: progress frozen at 7, profile cleared, ready=0.
        cfg.learn = 0;
        callCore(in, out, spec, cfg, false, false, st);
        ok = ok && !(bool)st.noiseLearning && (unsigned)st.learnProgress == 7 && !(bool)st.noiseReady;
        // 0->0 idempotent.
        callCore(in, out, spec, cfg, false, false, st);
        ok = ok && !(bool)st.noiseLearning && (unsigned)st.learnProgress == 7 && !(bool)st.noiseReady;
        pushHop(w, 7 * 128); callCore(in, out, spec, cfg, false, true, st); drain();
        ok = ok && (unsigned)st.learnProgress == 7 && !(bool)st.noiseReady;
        // Restart: 0->1 clears progress/accumulators and starts learning.
        cfg.learn = 1;
        callCore(in, out, spec, cfg, false, false, st);
        ok = ok && (bool)st.noiseLearning && (unsigned)st.learnProgress == 0 && !(bool)st.noiseReady;
        pushHop(w, 8 * 128); callCore(in, out, spec, cfg, false, true, st); drain();
        ok = ok && (unsigned)st.learnProgress == 1;
        cfg.learn = 0;
        callCore(in, out, spec, cfg, false, false, st);
        ok = ok && !(bool)st.noiseLearning && (unsigned)st.learnProgress == 1;
        std::printf("%s control_learn_edge_abort\n", ok ? "PASS" : "FAIL");
        total++;
        if (!ok) failed++;
    }

    {
        // Soft reset: idempotent, clears streaming state, preserves config
        // (config lives in wrapper; passed again), re-priming bit-exact.
        hls::stream<hwdsp_axis32_t> in, out;
        hls::stream<hwdsp_axis16_t> spec;
        CoreCfg cfg;
        CoreStatus st;
        Coefs idc;
        idc.b0 = 1 << 23;
        for (int s = 0; s < 6; s++) cfg.coef[s] = packStage(idc);
        cfg.ctrl = (ap_uint<5>)(1 << 0); // enable only
        std::vector<uint32_t> w = makeLcgFrames(5, 20000, 128 * 16);
        auto pushHop = [&](int hop) {
            for (int i = 0; i < 128; i++) {
                hwdsp_axis32_t b;
                b.data = (ap_uint<32>)w[hop * 128 + i];
                b.keep = 0xF; b.strb = 0xF; b.last = (i == 127);
                in.write(b);
            }
        };
        auto run4 = [&](std::vector<uint32_t> &capt) {
            capt.clear();
            for (int h = 0; h < 4; h++) {
                pushHop(h);
                callCore(in, out, spec, cfg, false, true, st);
                while (!out.empty()) capt.push_back((uint32_t)out.read().data);
                while (!spec.empty()) (void)spec.read();
            }
        };
        std::vector<uint32_t> base, again;
        callCore(in, out, spec, cfg, true, false, st);
        run4(base);
        bool ok = (base.size() == 128);
        // Dirty state: continue streaming, then enable biquad (identity, still
        // updates states) for a few hops.
        for (int h = 4; h < 7; h++) { pushHop(h); callCore(in, out, spec, cfg, false, true, st); while (!out.empty()) (void)out.read(); }
        cfg.ctrl = (ap_uint<5>)((1 << 0) | (1 << 4));
        for (int h = 7; h < 10; h++) { pushHop(h); callCore(in, out, spec, cfg, false, true, st); while (!out.empty()) (void)out.read(); while (!spec.empty()) (void)spec.read(); }
        cfg.ctrl = (ap_uint<5>)(1 << 0);
        // Two consecutive soft resets == one; all status/stream state cleared.
        callCore(in, out, spec, cfg, true, false, st);
        ok = ok && !(bool)st.noiseReady && !(bool)st.noiseLearning &&
             (unsigned)st.learnProgress == 0 && (uint32_t)st.spectrumSeq == 0 &&
             !(bool)st.errorSticky && out.empty() && spec.empty();
        callCore(in, out, spec, cfg, true, false, st);
        ok = ok && !(bool)st.noiseReady && !(bool)st.noiseLearning &&
             (unsigned)st.learnProgress == 0 && (uint32_t)st.spectrumSeq == 0 &&
             !(bool)st.errorSticky;
        run4(again);
        ok = ok && (again.size() == base.size());
        for (size_t i = 0; ok && i < base.size(); i++) {
            if (again[i] != base[i]) ok = false;
        }
        std::printf("%s control_soft_reset_idempotent\n", ok ? "PASS" : "FAIL");
        total++;
        if (!ok) failed++;
    }

    {
        // Spectrum snapshot sequencing: one m_spec frame of 512 beats with
        // tlast on beat 511 per completed snapshot; seq increments only after
        // the snapshot completes; disabled spectrum emits nothing.
        hls::stream<hwdsp_axis32_t> in, out;
        hls::stream<hwdsp_axis16_t> spec;
        CoreCfg cfg;
        CoreStatus st;
        Coefs idc;
        idc.b0 = 1 << 23;
        for (int s = 0; s < 6; s++) cfg.coef[s] = packStage(idc);
        cfg.ctrl = (ap_uint<5>)((1 << 0) | (1 << 3)); // enable + spectrum
        auto pushZeros = [&]() {
            for (int i = 0; i < 128; i++) {
                hwdsp_axis32_t b;
                b.data = 0;
                b.keep = 0xF; b.strb = 0xF; b.last = (i == 127);
                in.write(b);
            }
        };
        auto drainOut = [&]() { while (!out.empty()) (void)out.read(); };
        callCore(in, out, spec, cfg, true, false, st);
        bool ok = true;
        int specBeats = 0;
        int lastIdx = -1;
        int snaps = 0;
        for (int h = 0; h < 22; h++) {
            pushZeros();
            callCore(in, out, spec, cfg, false, true, st);
            drainOut();
            int beatsThisHop = 0;
            while (!spec.empty()) {
                hwdsp_axis16_t b = spec.read();
                beatsThisHop++;
                specBeats++;
                if ((bool)b.last) { lastIdx = beatsThisHop - 1; snaps++; }
            }
            if (h < 21) ok = ok && (beatsThisHop == 0) && ((uint32_t)st.spectrumSeq == 0);
            else ok = ok && (beatsThisHop == 512) && ((uint32_t)st.spectrumSeq == 1);
        }
        ok = ok && (snaps == 1) && (specBeats == 512) && (lastIdx == 511);
        // Soft reset clears SPECTRUM_SEQ.
        callCore(in, out, spec, cfg, true, false, st);
        ok = ok && ((uint32_t)st.spectrumSeq == 0);
        // Spectrum disabled: the 2400-frame tick still advances but no
        // snapshot is emitted and SPECTRUM_SEQ stays 0.
        cfg.ctrl = (ap_uint<5>)(1 << 0);
        callCore(in, out, spec, cfg, true, false, st);
        for (int h = 0; h < 22; h++) {
            pushZeros();
            callCore(in, out, spec, cfg, false, true, st);
            drainOut();
            ok = ok && spec.empty();
        }
        ok = ok && ((uint32_t)st.spectrumSeq == 0);
        std::printf("%s control_spectrum_snapshot\n", ok ? "PASS" : "FAIL");
        total++;
        if (!ok) failed++;
    }

    std::printf("HWDSP_CSIM_RESULT %s (%d/%d passed)\n",
                failed == 0 ? "PASS" : "FAIL", total - failed, total);
    return failed == 0 ? 0 : 1;
}
