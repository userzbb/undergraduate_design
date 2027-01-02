package dsp

import (
	"math"
	"testing"
)

func measureAmp(x []float64, freq float64) float64 {
	re, im := Goertzel(x, freq, SampleRate)
	return math.Hypot(re, im)
}

func TestVocalCenterRetainedSideAttenuated(t *testing.T) {
	const total = 38400 // 0.8 s
	l := make([]float64, total)
	r := make([]float64, total)
	for i := range total {
		tt := float64(i) / SampleRate
		center := 0.5 * math.Sin(2*math.Pi*1000*tt)
		side := 0.5 * math.Sin(2*math.Pi*5000*tt)
		l[i] = center + side
		r[i] = center - side
	}
	vocal := NewVocalExtractor(512)
	fn := func(lRe, lIm, rRe, rIm []float64) {
		vocal.ProcessFrame(lRe, lIm, rRe, rIm)
	}
	outL, outR, err := Reconstruct(l, r, 512, 128, fn)
	if err != nil {
		t.Fatal(err)
	}
	// Measure steady-state segment (0.3 s .. 0.8 s = 24000 samples, integer
	// cycles of both 1 kHz and 5 kHz).
	start := 14400
	segIn := l[start:total]
	segOut := outL[start:total]
	segOutR := outR[start:total]

	inCenter := measureAmp(segIn, 1000)
	outCenter := measureAmp(segOut, 1000)
	diffDB := 20 * math.Log10(outCenter/inCenter)
	if math.Abs(diffDB) > 1 {
		t.Fatalf("center 1 kHz changed by %.2f dB, want ±1 dB", diffDB)
	}

	inSide := measureAmp(segIn, 5000)
	outSide := measureAmp(segOut, 5000)
	if inSide < 0.4 {
		t.Fatalf("test signal side amplitude %.3f too low", inSide)
	}
	attDB := 20 * math.Log10(inSide/(outSide+1e-12))
	if attDB < 15 {
		t.Fatalf("side 5 kHz attenuation %.1f dB < 15 dB", attDB)
	}
	// Center extraction duplicates mono to L and R.
	for i := range segOut {
		if math.Abs(segOut[i]-segOutR[i]) > 1e-6 {
			t.Fatalf("output channels differ at %d: %g vs %g", i, segOut[i], segOutR[i])
		}
	}
}

func TestVocalMaskFormula(t *testing.T) {
	v := NewVocalExtractor(512)
	// Build frames where bin 3 is pure center and bin 4 is pure side.
	n := 512
	lRe := make([]float64, n)
	lIm := make([]float64, n)
	rRe := make([]float64, n)
	rIm := make([]float64, n)
	lRe[3], rRe[3] = 2, 2
	lRe[4], rRe[4] = 2, -2
	v.ProcessFrame(lRe, lIm, rRe, rIm)
	// Steady state after smoothing: mask center = 1, side = 0.
	// First frame smoothed 0.4*mask; run several more.
	for range 20 {
		lRe = make([]float64, n)
		lIm = make([]float64, n)
		rRe = make([]float64, n)
		rIm = make([]float64, n)
		lRe[3], rRe[3] = 2, 2
		lRe[4], rRe[4] = 2, -2
		v.ProcessFrame(lRe, lIm, rRe, rIm)
	}
	if math.Abs(lRe[3]-2) > 0.02 || math.Abs(rRe[3]-2) > 0.02 {
		t.Errorf("center bin = (%g,%g), want (2,2)", lRe[3], rRe[3])
	}
	if math.Abs(lRe[4]) > 1e-9 || math.Abs(rRe[4]) > 1e-9 {
		t.Errorf("side bin = (%g,%g), want 0", lRe[4], rRe[4])
	}
	// Conjugate mirror preserved.
	if lRe[n-3] != lRe[3] || lIm[n-3] != -lIm[3] {
		t.Errorf("mirror bin mismatch: (%g,%g) vs (%g,%g)", lRe[n-3], lIm[n-3], lRe[3], lIm[3])
	}
}

// centerToneDB reconstructs a centered tone and returns its steady-state
// attenuation in dB over the last 0.5 s (0.8 s total, aligned to integer
// cycles for 48 kHz test frequencies).
func centerToneDB(t *testing.T, freq, amp float64) float64 {
	t.Helper()
	const total = 38400
	l := make([]float64, total)
	r := make([]float64, total)
	for i := range total {
		tt := float64(i) / SampleRate
		v := amp * math.Sin(2*math.Pi*freq*tt)
		l[i], r[i] = v, v
	}
	vocal := NewVocalExtractor(512)
	outL, _, err := Reconstruct(l, r, 512, 128, func(lRe, lIm, rRe, rIm []float64) {
		vocal.ProcessFrame(lRe, lIm, rRe, rIm)
	})
	if err != nil {
		t.Fatal(err)
	}
	const start = 14400
	reI, imI := Goertzel(l[start:], freq, SampleRate)
	reO, imO := Goertzel(outL[start:], freq, SampleRate)
	return 20 * math.Log10((math.Hypot(reI, imI)+1e-15)/(math.Hypot(reO, imO)+1e-15))
}

// TestVocalMixedSignal asserts the intended perceptual balance on a synthetic
// mix: center 1 kHz vocal, center 100 Hz bass, side 4 kHz accompaniment.
// Bounds: vocal attenuation <= 1 dB, bass attenuation >= 8 dB (measured ~11 dB),
// side attenuation >= 15 dB (pure anti-phase side is ~85 dB down).
func TestVocalMixedSignal(t *testing.T) {
	const total = 38400 // 0.8 s
	l := make([]float64, total)
	r := make([]float64, total)
	maxIn := 0.0
	for i := range total {
		tt := float64(i) / SampleRate
		vocal := 0.5 * math.Sin(2*math.Pi*1000*tt)
		bass := 0.3 * math.Sin(2*math.Pi*100*tt)
		side := 0.3 * math.Sin(2*math.Pi*4000*tt)
		l[i] = vocal + bass + side
		r[i] = vocal + bass - side
		if a := math.Abs(l[i]); a > maxIn {
			maxIn = a
		}
	}
	vocal := NewVocalExtractor(512)
	outL, outR, err := Reconstruct(l, r, 512, 128, func(lRe, lIm, rRe, rIm []float64) {
		vocal.ProcessFrame(lRe, lIm, rRe, rIm)
	})
	if err != nil {
		t.Fatal(err)
	}
	const start = 14400
	segIn := l[start:]
	segOut := outL[start:]
	att := func(freq float64) float64 {
		reI, imI := Goertzel(segIn, freq, SampleRate)
		reO, imO := Goertzel(segOut, freq, SampleRate)
		return 20 * math.Log10((math.Hypot(reI, imI)+1e-15)/(math.Hypot(reO, imO)+1e-15))
	}
	if d := att(1000); math.Abs(d) > 1 {
		t.Errorf("center 1 kHz vocal changed by %.2f dB, want ±1 dB", d)
	}
	if d := att(100); d < 8 {
		t.Errorf("center 100 Hz bass attenuation %.2f dB < 8 dB", d)
	}
	if d := att(4000); d < 15 {
		t.Errorf("side 4 kHz accompaniment attenuation %.2f dB < 15 dB", d)
	}
	for i := range outL {
		if math.IsNaN(outL[i]) || math.IsInf(outL[i], 0) || math.IsNaN(outR[i]) || math.IsInf(outR[i], 0) {
			t.Fatalf("non-finite output at %d: L=%g R=%g", i, outL[i], outR[i])
		}
		if math.Abs(outL[i]) > maxIn+1e-9 || math.Abs(outR[i]) > maxIn+1e-9 {
			t.Fatalf("output exceeds input bound at %d: L=%g R=%g maxIn=%g", i, outL[i], outR[i], maxIn)
		}
		if outL[i] != outR[i] {
			t.Fatalf("channels differ at %d: L=%g R=%g", i, outL[i], outR[i])
		}
	}
}

// TestVocalBandProtection checks that the vocal-band mask floor bounds vocal
// attenuation to 20*log10(0.7) = 3.1 dB even when side energy shares the same
// frequency bin (Ps/Pm = 0.7), while the low cut leaves vocal-band tone
// (200 Hz+) within ~1 dB.
func TestVocalBandProtection(t *testing.T) {
	const total = 38400
	for _, ratio := range []float64{0.4, 0.7} {
		l := make([]float64, total)
		r := make([]float64, total)
		sideAmp := 0.5 * math.Sqrt(ratio)
		for i := range total {
			tt := float64(i) / SampleRate
			v := 0.5 * math.Sin(2*math.Pi*1000*tt)
			s := sideAmp * math.Sin(2*math.Pi*1000*tt)
			l[i], r[i] = v+s, v-s
		}
		vocal := NewVocalExtractor(512)
		outL, _, err := Reconstruct(l, r, 512, 128, func(lRe, lIm, rRe, rIm []float64) {
			vocal.ProcessFrame(lRe, lIm, rRe, rIm)
		})
		if err != nil {
			t.Fatal(err)
		}
		re, im := Goertzel(outL[14400:], 1000, SampleRate)
		attDB := 20 * math.Log10((math.Hypot(re, im)+1e-15)/0.5)
		// Floor 0.7 -> -3.10 dB; allow a small numerical margin.
		if attDB < -3.5 {
			t.Errorf("Ps/Pm=%.1f: co-located vocal attenuated %.2f dB, want >= -3.5 dB", ratio, attDB)
		}
		if attDB > -2.5 {
			t.Errorf("Ps/Pm=%.1f: co-located vocal attenuation %.2f dB unexpectedly small", ratio, attDB)
		}
	}
	if d := centerToneDB(t, 200, 0.3); math.Abs(d) > 1.5 {
		t.Errorf("center 200 Hz tone changed by %.2f dB, want within ±1.5 dB", d)
	}
	if d := centerToneDB(t, 100, 0.3); d < 8 {
		t.Errorf("center 100 Hz tone attenuation %.2f dB < 8 dB", d)
	}
}

// TestVocalSilenceFinite ensures silence and degenerate frames produce finite,
// silent output (no NaN from 0/0).
func TestVocalSilenceFinite(t *testing.T) {
	const total = 4096
	zeros := make([]float64, total)
	vocal := NewVocalExtractor(512)
	outL, outR, err := Reconstruct(zeros, zeros, 512, 128, func(lRe, lIm, rRe, rIm []float64) {
		vocal.ProcessFrame(lRe, lIm, rRe, rIm)
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := range total {
		if outL[i] != 0 || outR[i] != 0 || math.IsNaN(outL[i]) {
			t.Fatalf("silence output at %d: L=%g R=%g", i, outL[i], outR[i])
		}
	}
	v := NewVocalExtractor(512)
	n := 512
	lRe, lIm := make([]float64, n), make([]float64, n)
	rRe, rIm := make([]float64, n), make([]float64, n)
	lRe[0], rRe[0] = 1e6, -1e6
	v.ProcessFrame(lRe, lIm, rRe, rIm)
	for k := range n {
		for _, x := range []float64{lRe[k], lIm[k], rRe[k], rIm[k]} {
			if math.IsNaN(x) || math.IsInf(x, 0) {
				t.Fatalf("degenerate large frame produced non-finite value at bin %d: %g", k, x)
			}
		}
	}
}
