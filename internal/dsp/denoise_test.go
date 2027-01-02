package dsp

import (
	"math"
	"testing"
)

// makeStationaryNoise builds a white-ish stationary multisine whose components
// sit on STFT bin centers (48 kHz / 512 = 93.75 Hz), giving constant per-frame
// power so the noise profile is well-defined.
func makeStationaryNoise(total int, seed int64) []float64 {
	const binHz = 48000.0 / 512.0
	const amp = 0.04
	x := make([]float64, total)
	rng := newLCG(seed)
	for k := 2; k <= 86; k += 2 {
		if k >= 9 && k <= 13 { // keep the 1 kHz tone region clean
			continue
		}
		f := float64(k) * binHz
		ph := rng.Float64() * 2 * math.Pi
		w := 2 * math.Pi * f / 48000.0
		s, c := math.Sin(ph), math.Cos(ph)
		ws, wc := math.Sin(w), math.Cos(w)
		for i := range total {
			x[i] += amp * s
			s, c = s*wc+c*ws, c*wc-s*ws
		}
	}
	return x
}

func makeTone(total int, freq, amp float64) []float64 {
	x := make([]float64, total)
	w := 2 * math.Pi * freq / 48000.0
	for i := range total {
		x[i] = amp * math.Sin(w*float64(i))
	}
	return x
}

type lcg struct{ s uint64 }

func newLCG(seed int64) *lcg { return &lcg{s: uint64(seed)*6364136223846793005 + 1442695040888963407} }

func (l *lcg) Float64() float64 {
	l.s = l.s*6364136223846793005 + 1442695040888963407
	return float64(l.s>>11) / float64(1<<53)
}

func snrDB(signal, residual []float64, freq float64) float64 {
	re, im := Goertzel(signal, freq, 48000)
	amp := math.Hypot(re, im)
	var resSq float64
	w := 2 * math.Pi * freq / 48000
	for i, v := range signal {
		tone := amp * math.Sin(w*float64(i))
		d := v - tone
		_ = tone
		resSq += d * d
	}
	toneRms := amp / math.Sqrt2
	resRms := math.Sqrt(resSq / float64(len(signal)))
	_ = residual
	return 20 * math.Log10(toneRms/(resRms+1e-12))
}

func TestDenoiseSNRImprovementAtStrength80(t *testing.T) {
	const learnLen = 48000
	const mixLen = 48000
	total := learnLen + mixLen
	noise := makeStationaryNoise(total, 12345)
	tone := makeTone(mixLen, 1000, 0.5)
	mix := make([]float64, mixLen)
	for i := range mixLen {
		mix[i] = noise[learnLen+i] + tone[i]
	}
	l := make([]float64, total)
	r := make([]float64, total)
	copy(l[:learnLen], noise[:learnLen])
	copy(r[:learnLen], noise[:learnLen])
	copy(l[learnLen:], mix)
	copy(r[learnLen:], mix)

	st, err := NewStereoSTFT(512, 128)
	if err != nil {
		t.Fatal(err)
	}
	den := NewDenoiseProcessor(512)
	frames := 0
	fn := func(lRe, lIm, rRe, rIm []float64) {
		if frames < 375 {
			den.AccumulateFrame(lRe, lIm, rRe, rIm)
			frames++
			if frames == 375 {
				if !den.FinishLearning() {
					t.Errorf("FinishLearning failed")
				}
			}
			return
		}
		den.ProcessFrame(lRe, lIm, rRe, rIm, 80)
	}
	var outL, outR []float64
	for pos := 0; pos < total; pos += 240 {
		end := min(pos+240, total)
		ol, or := st.Process(l[pos:end], r[pos:end], fn)
		outL = append(outL, ol...)
		outR = append(outR, or...)
	}
	fl, fr := st.Flush(fn)
	outL = append(outL, fl...)
	outR = append(outR, fr...)
	if !den.NoiseReady() {
		t.Fatal("noise profile not ready")
	}
	if frames != 375 {
		t.Fatalf("learned frames = %d", frames)
	}
	// Measure last 0.5 s of the mix (skip 0.3 s transition after mix start).
	start := learnLen + 24000
	end := start + 24000
	inSeg := mix[start-learnLen : end-learnLen]
	outSeg := outL[start:end]
	inSNR := snrDB(inSeg, nil, 1000)
	outSNR := snrDB(outSeg, nil, 1000)
	t.Logf("denoise SNR: in=%.2f dB out=%.2f dB improvement=%.2f dB", inSNR, outSNR, outSNR-inSNR)
	if outSNR-inSNR < 6 {
		t.Fatalf("SNR improvement %.2f dB < 6 dB", outSNR-inSNR)
	}

	// The denoise is applied per channel when vocal is off: output L and R
	// differ (noise channels are identical here, so they should also match).
	for i := start; i < end; i += 97 {
		if math.Abs(outL[i]-outR[i]) > 1e-6 {
			t.Fatalf("per-channel denoise mismatch at %d", i)
		}
	}
}

func TestDenoisePerChannelIndependent(t *testing.T) {
	den := NewDenoiseProcessor(512)
	bins := den.Bins()
	psd := [2][]float64{make([]float64, bins), make([]float64, bins)}
	for k := range bins {
		psd[0][k] = 100 // left channel noise floor high
		psd[1][k] = 1   // right channel noise floor low
	}
	if err := den.SetProfile(psd); err != nil {
		t.Fatal(err)
	}
	lRe := make([]float64, 512)
	rRe := make([]float64, 512)
	lRe[10], rRe[10] = 10, 10 // power 100 on both channels
	lRe[502], rRe[502] = 10, 10
	den.ProcessFrame(lRe, make([]float64, 512), rRe, make([]float64, 512), 100)
	gl := lRe[10] / 10
	gr := rRe[10] / 10
	if math.Abs(gl-0.1) > 1e-6 {
		t.Errorf("left gain = %g, want floor 0.1", gl)
	}
	if gr < 0.98 || gr > 1.0 {
		t.Errorf("right gain = %g, want ~0.995", gr)
	}
}

func TestDenoiseGainFloorAndProfile(t *testing.T) {
	den := NewDenoiseProcessor(512)
	if den.NoiseReady() {
		t.Fatal("fresh denoiser ready")
	}
	bins := den.Bins()
	psd := [2][]float64{make([]float64, bins), make([]float64, bins)}
	for ch := range 2 {
		for k := range bins {
			psd[ch][k] = 1.0
		}
	}
	if err := den.SetProfile(psd); err != nil {
		t.Fatal(err)
	}
	// Zero-current-power frame: gain is floored at 0.1. But gain is applied
	// to the frame itself, so test a spectral bin with very low power vs a
	// high-power bin in the same frame.
	lRe := make([]float64, 512)
	lIm := make([]float64, 512)
	rRe := make([]float64, 512)
	rIm := make([]float64, 512)
	lRe[10] = 0.01 // P << N -> floor 0.1
	rRe[10] = 0.01
	lRe[20] = 100 // P >> N -> gain ≈ 1
	rRe[20] = 100
	lRe[512-20] = 100
	rRe[512-20] = 100
	den.ProcessFrame(lRe, lIm, rRe, rIm, 100)
	if g := lRe[10] / 0.01; math.Abs(g-0.1) > 1e-6 {
		t.Errorf("floor gain = %g, want 0.1", g)
	}
	if g := lRe[20] / 100; g < 0.95 || g > 1.0 {
		t.Errorf("high-power gain = %g, want ~1", g)
	}
	// Mirror bin got the same real gain.
	if math.Abs(lRe[512-20]-lRe[20]) > 1e-9 {
		t.Errorf("mirror gain mismatch")
	}
}
