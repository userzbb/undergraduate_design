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
