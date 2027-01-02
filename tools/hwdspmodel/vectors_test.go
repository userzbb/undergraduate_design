package hwdspmodel

import (
	"flag"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

var updateVectors = flag.Bool("update", false, "regenerate golden vectors under hardware/sim/hwdsp/vectors")

func vectorsDir() string {
	return filepath.Join("..", "..", "hardware", "sim", "hwdsp", "vectors")
}

// buildVectors defines the golden vector set. Vectors with file inputs carry
// their full input; the 1-second noise-learn vector uses the compact LCG input
// generator and stores only the post-learning output window.
func buildVectors(t *testing.T) []*Vector {
	t.Helper()
	bypassIn := LCGInput(5, 20000, 1408)
	vocalMixIn := toneMix(1408,
		toneComp{1000, 11000, 11000, 0},
		toneComp{110, 9000, 9000, 0},
		toneComp{2000, 7000, -7000, 0})
	colocatedIn := toneMix(1408,
		toneComp{500, 3500, 3500, 0},
		toneComp{500, 6500, -6500, 0},
		toneComp{6000, 4500, 4500, 0.3},
		toneComp{6000, 6500, -6500, 0.3})
	biquadIn := addFrames(
		toneMix(1408,
			toneComp{2500, 19000, 19000, 0},
			toneComp{200, 6000, 6000, 0},
			toneComp{1000, 4000, 4000, 0.7}),
		LCGInput(31, 600, 1408))
	spectrumIn := toneMix(2816,
		toneComp{1000, 12000, 12000, 0},
		toneComp{3000, 6000, 6000, 0},
		toneComp{250, 4000, -4000, 0})
	chunksIn := toneMix(1408,
		toneComp{600, 8000, 8000, 0},
		toneComp{900, 6000, -6000, 0},
		toneComp{2500, 5000, 5000, 0.7})
	chunkCoefs := IdentityStages()
	chunkCoefs[0] = DesignCoefs(FilterHighpass, 80, 0.70710678, 0)
	chunkCoefs[1] = DesignCoefs(FilterPeakingEQ, 2500, 1.0, 4)
	chunkCoefs[2] = DesignCoefs(FilterLowpass, 6000, 0.70710678, 0)

	vecs := []*Vector{
		{
			Name:         "silence",
			Ctrl:         CtrlEnable | CtrlVocal | CtrlDenoise | CtrlSpectrum | CtrlBiquad,
			Coefs:        IdentityStages(),
			InputKind:    "zeros",
			InputFrames:  1152,
			OutputStart:  0,
			OutputFrames: 768,
			Notes:        "all blocks enabled (denoise has no profile); silence must yield exact zeros",
		},
		{
			Name:         "bypass",
			Ctrl:         CtrlEnable,
			Coefs:        IdentityStages(),
			InputKind:    "file",
			Input:        bypassIn,
			InputFrames:  len(bypassIn),
			OutputStart:  0,
			OutputFrames: 1024,
			Notes:        "enable only: STFT/OLA unity path; input = LCG seed 5 amp 20000, 1408 frames",
		},
		{
			Name:         "vocal_mix",
			Ctrl:         CtrlEnable | CtrlVocal,
			Coefs:        IdentityStages(),
			InputKind:    "file",
			Input:        vocalMixIn,
			InputFrames:  len(vocalMixIn),
			OutputStart:  0,
			OutputFrames: 1024,
			Notes:        "vocal: center 1 kHz amp 11000 + center 110 Hz amp 9000 (low-cut) + side 2 kHz amp 7000",
		},
		{
			Name:         "vocal_colocated",
			Ctrl:         CtrlEnable | CtrlVocal,
			Coefs:        IdentityStages(),
			InputKind:    "file",
			Input:        colocatedIn,
			InputFrames:  len(colocatedIn),
			OutputStart:  0,
			OutputFrames: 1024,
			Notes:        "vocal floor: 500 Hz co-located center 3500 + side 6500 (-> ~0.70*M) and 6 kHz center 4500 + side 6500 (faded floor -> ~0)",
		},
		{
			Name:         "biquad_chain",
			Ctrl:         CtrlEnable | CtrlBiquad,
			Coefs:        biquadChainStages(),
			InputKind:    "file",
			Input:        biquadIn,
			InputFrames:  len(biquadIn),
			OutputStart:  0,
			OutputFrames: 1024,
			Notes:        "6-stage EQ (HP200, LP3400, LowShelf120+12, PEQ2500+5, PEQ500-3, HP80) with loud tones + LCG noise; includes S16 clamping",
		},
		{
			Name:         "spectrum",
			Ctrl:         CtrlEnable | CtrlSpectrum,
			Coefs:        IdentityStages(),
			InputKind:    "file",
			Input:        spectrumIn,
			InputFrames:  len(spectrumIn),
			OutputStart:  1920,
			OutputFrames: 512,
			Notes:        "spectrum: 1 kHz 12000 + 3 kHz 6000 (center) + 250 Hz 4000 (side), 2816 in -> 2432 out, snapshot at output 2400 (seq 1, last 1024 frames)",
		},
		{
			Name:         "noise_learn_denoise",
			Ctrl:         CtrlEnable | CtrlDenoise | CtrlNoiseLearn,
			Strength:     16384,
			Coefs:        IdentityStages(),
			InputKind:    "lcg",
			LCGSeed:      2027,
			LCGAmp:       6000,
			InputFrames:  49152,
			OutputStart:  47616,
			OutputFrames: 1024,
			Notes:        "noise learn (375 frames, completes at input 48000) then denoise strength 0.5; input = LCG seed 2027 amp 6000 x 49152; output window = first 8 denoised hops",
		},
		{
			Name:         "stream_chunks",
			Ctrl:         CtrlEnable | CtrlVocal | CtrlBiquad,
			Coefs:        chunkCoefs,
			InputKind:    "file",
			Input:        chunksIn,
			InputFrames:  len(chunksIn),
			OutputStart:  0,
			OutputFrames: 1024,
			Chunks:       []int{7, 37, 128, 1, 256, 240, 355, 128, 256},
			Notes:        "multi-chunk streaming: vocal + 3-stage EQ (HP80, PEQ2500+5, LP6000), center 600 8000 + side 900 6000 + center 2500 5000; chunk pattern must not change output",
		},
	}
	return vecs
}

func TestVectors(t *testing.T) {
	dir := vectorsDir()
	vecs := buildVectors(t)

	if *updateVectors {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		existing, _ := filepath.Glob(filepath.Join(dir, "*.vec"))
		for _, p := range existing {
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
		}
		for _, v := range vecs {
			m, res, err := v.Run()
			if err != nil {
				t.Fatalf("%s: %v", v.Name, err)
			}
			if v.Name == "noise_learn_denoise" {
				if !m.NoiseReady() || m.NoiseLearnProgress() != NoiseLearnFrames {
					t.Fatalf("noise vector: ready=%v progress=%d", m.NoiseReady(), m.NoiseLearnProgress())
				}
			}
			v.Output = res.Output
			v.Spectrum = res.Spectrum
			v.SpectrumSeq = res.SpectrumSeq
			outPath := filepath.Join(dir, v.Name+".vec")
			if err := WriteVectorFile(outPath, v); err != nil {
				t.Fatalf("%s: %v", outPath, err)
			}
			t.Logf("wrote %s (%d output frames, spectrum seq %d)", outPath, len(v.Output), v.SpectrumSeq)
		}
		return
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read vectors dir: %v (run: go test ./tools/hwdspmodel -run TestVectors -update)", err)
	}
	var files []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".vec") {
			files = append(files, strings.TrimSuffix(e.Name(), ".vec"))
		}
	}
	var names []string
	for _, v := range vecs {
		names = append(names, v.Name)
	}
	sort.Strings(files)
	sort.Strings(names)
	if strings.Join(files, ",") != strings.Join(names, ",") {
		t.Fatalf("vector files %v do not match definitions %v", files, names)
	}

	totalBytes := 0
	for _, v := range vecs {
		path := filepath.Join(dir, v.Name+".vec")
		if fi, err := os.Stat(path); err == nil {
			totalBytes += int(fi.Size())
		}
		w, err := ReadVectorFile(path)
		if err != nil {
			t.Fatalf("%s: %v", v.Name, err)
		}
		if w.Name != v.Name || w.Ctrl != v.Ctrl || w.Strength != v.Strength || w.Coefs != v.Coefs {
			t.Fatalf("%s: header mismatch between committed vector and definition", v.Name)
		}
		if len(w.Chunks) != 0 && len(w.Chunks) != len(v.Chunks) {
			t.Fatalf("%s: chunk pattern mismatch", v.Name)
		}
		if w.InputKind != v.InputKind || w.InputFrames != v.InputFrames || w.OutputStart != v.OutputStart || w.OutputFrames != v.OutputFrames {
			t.Fatalf("%s: input/output metadata mismatch", v.Name)
		}
		m, res, err := w.Run()
		if err != nil {
			t.Fatalf("%s: %v", v.Name, err)
		}
		_ = m
		if res.SpectrumSeq != w.SpectrumSeq {
			t.Fatalf("%s: SpectrumSeq = %d, committed %d", v.Name, res.SpectrumSeq, w.SpectrumSeq)
		}
		for i := range w.Output {
			if res.Output[i] != w.Output[i] {
				t.Fatalf("%s: output frame %d = %+v, committed %+v (regenerate with -update only for an intended model change)", v.Name, i, res.Output[i], w.Output[i])
			}
		}
		if w.SpectrumSeq > 0 && res.Spectrum != w.Spectrum {
			for k := range SpecBins {
				if res.Spectrum[k] != w.Spectrum[k] {
					t.Fatalf("%s: spectrum bin %d = %d, committed %d", v.Name, k, res.Spectrum[k], w.Spectrum[k])
				}
			}
		}
		t.Logf("%-18s ok: %d in -> %d out window, spectrum seq %d, chunks %d", v.Name, w.InputFrames, len(w.Output), w.SpectrumSeq, len(w.Chunks))
	}
	t.Logf("total vector size: %d bytes", totalBytes)
	if totalBytes > 200*1024 {
		t.Fatalf("golden vectors total %d bytes > 200 KB budget", totalBytes)
	}
}

// TestVectorProperties asserts the semantic intent of each golden vector on
// the fixed model (so regenerated vectors cannot silently drift).
func TestVectorProperties(t *testing.T) {
	for _, v := range buildVectors(t) {
		_, res, err := v.Run()
		if err != nil {
			t.Fatalf("%s: %v", v.Name, err)
		}
		in, _ := v.MaterializeInput()
		switch v.Name {
		case "silence":
			for i, f := range res.Output {
				if f.L != 0 || f.R != 0 {
					t.Fatalf("silence output[%d] = %+v", i, f)
				}
			}
		case "bypass":
			met := CompareSNR(res.Output, in[:len(res.Output)])
			t.Logf("bypass vs input: SNR=%.1f dB maxErr=%d", met.SNRdB, met.MaxAbsErr)
			if met.SNRdB < 70 {
				t.Fatalf("bypass SNR vs input %.1f dB < 70", met.SNRdB)
			}
		case "vocal_mix":
			win := res.Output[512:1024]
			for i, f := range res.Output {
				if f.L != f.R {
					t.Fatalf("vocal_mix frame %d not duplicated mono: %+v", i, f)
				}
			}
			amp1k, ampBass, ampSide := toneAmp(win, 1000), toneAmp(win, 110), toneAmp(win, 2000)
			t.Logf("vocal_mix amps: 1kHz=%.1f bass110=%.1f side2k=%.1f", amp1k, ampBass, ampSide)
			if amp1k < 0.9*11000 || ampBass > 0.45*9000 || ampSide > 0.07*7000 {
				t.Fatalf("vocal_mix gain check failed: 1k=%.1f bass=%.1f side=%.1f", amp1k, ampBass, ampSide)
			}
		case "vocal_colocated":
			win := res.Output[512:1024]
			a500, a6k := toneAmp(win, 500), toneAmp(win, 6000)
			t.Logf("vocal_colocated amps: 500Hz=%.1f (M=3500 -> ~2450), 6kHz=%.1f (M=4500)", a500, a6k)
			if a500 < 0.66*3500 || a500 > 0.74*3500 || a6k > 0.03*4500 {
				t.Fatalf("vocal_colocated check failed: 500Hz=%.1f 6kHz=%.1f", a500, a6k)
			}
		case "biquad_chain":
			hi, lo := 0, 0
			for _, f := range res.Output {
				for _, s := range []int16{f.L, f.R} {
					if s == 32767 {
						hi++
					}
					if s == -32768 {
						lo++
					}
				}
			}
			t.Logf("biquad_chain clip samples: +32767=%d -32768=%d", hi, lo)
			if hi == 0 {
				t.Fatalf("biquad_chain expected S16 clipping (hi=0); increase input level")
			}
		case "spectrum":
			if res.SpectrumSeq != 1 {
				t.Fatalf("spectrum seq = %d, want 1", res.SpectrumSeq)
			}
			peak := 0
			for k := 1; k < SpecBins; k++ {
				if res.Spectrum[k] > res.Spectrum[peak] {
					peak = k
				}
			}
			t.Logf("spectrum peak bin=%d mag=%d, bin64=%d", peak, res.Spectrum[peak], res.Spectrum[64])
			if peak != 21 || res.Spectrum[64] < 3000 {
				t.Fatalf("spectrum peak=%d (want 21) bin64=%d", peak, res.Spectrum[64])
			}
		case "noise_learn_denoise":
			// Re-run keeping the model to inspect noise state.
			m := NewModel()
			m.SetBiquadStages(v.Coefs)
			m.SetDenoiseStrength(v.Strength)
			m.WriteCtrl(v.Ctrl)
			out := m.ProcessFrames(in)
			if !m.NoiseReady() || m.NoiseLearnProgress() != NoiseLearnFrames || m.Ctrl()&CtrlNoiseLearn != 0 {
				t.Fatalf("noise vector end state: ready=%v progress=%d ctrl=0x%x", m.NoiseReady(), m.NoiseLearnProgress(), m.Ctrl())
			}
			ratio := rmsFrames(out[v.OutputStart:v.OutputStart+v.OutputFrames]) / rmsFrames(in[v.OutputStart:v.OutputStart+v.OutputFrames])
			t.Logf("noise window RMS ratio out/in = %.3f", ratio)
			if ratio > 0.85 || ratio < 0.4 {
				t.Fatalf("noise vector denoise ratio %.3f out of [0.4,0.85]", ratio)
			}
		case "stream_chunks":
			// Same config fed in one block must match the chunked run.
			plain := *v
			plain.Chunks = nil
			_, resPlain, err := plain.Run()
			if err != nil {
				t.Fatal(err)
			}
			for i := range res.Output {
				if res.Output[i] != resPlain.Output[i] {
					t.Fatalf("stream_chunks frame %d differs from unchunked run: %+v vs %+v", i, res.Output[i], resPlain.Output[i])
				}
			}
		default:
			t.Fatalf("no property check for vector %s", v.Name)
		}
	}
}
