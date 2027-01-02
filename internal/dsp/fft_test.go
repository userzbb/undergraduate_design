package dsp

import (
	"math"
	"math/rand/v2"
	"testing"
)

func naiveDFT(re, im []float64) ([]float64, []float64) {
	n := len(re)
	or := make([]float64, n)
	oi := make([]float64, n)
	for k := range n {
		var sr, si float64
		for t := range n {
			ang := -2 * math.Pi * float64(k*t) / float64(n)
			c, s := math.Cos(ang), math.Sin(ang)
			sr += re[t]*c - im[t]*s
			si += re[t]*s + im[t]*c
		}
		or[k], oi[k] = sr, si
	}
	return or, oi
}

func TestFFTMatchesNaiveDFT(t *testing.T) {
	const n = 32
	rng := rand.New(rand.NewPCG(42, 7))
	re := make([]float64, n)
	im := make([]float64, n)
	for i := range n {
		re[i] = rng.Float64()*2 - 1
		im[i] = rng.Float64()*2 - 1
	}
	wr, wi := naiveDFT(re, im)
	plan, err := NewFFTPlan(n)
	if err != nil {
		t.Fatal(err)
	}
	gr := append([]float64(nil), re...)
	gi := append([]float64(nil), im...)
	plan.Forward(gr, gi)
	for i := range n {
		if math.Abs(gr[i]-wr[i]) > 1e-9 || math.Abs(gi[i]-wi[i]) > 1e-9 {
			t.Fatalf("bin %d: got (%g,%g) want (%g,%g)", i, gr[i], gi[i], wr[i], wi[i])
		}
	}
	// Round trip through inverse.
	plan.Inverse(gr, gi)
	for i := range n {
		if math.Abs(gr[i]-re[i]) > 1e-10 || math.Abs(gi[i]-im[i]) > 1e-10 {
			t.Fatalf("round trip %d: got (%g,%g) want (%g,%g)", i, gr[i], gi[i], re[i], im[i])
		}
	}
}

func TestFFTSinePeakBin(t *testing.T) {
	const n = 1024
	re := make([]float64, n)
	im := make([]float64, n)
	const bin = 43
	for i := range n {
		re[i] = math.Sin(2 * math.Pi * float64(bin) * float64(i) / float64(n))
	}
	FFT(re, im)
	peak := 0
	best := 0.0
	for k := range n / 2 {
		m := math.Hypot(re[k], im[k])
		if m > best {
			best = m
			peak = k
		}
	}
	if peak != bin {
		t.Fatalf("peak bin = %d, want %d", peak, bin)
	}
	// Amplitude of a unit sine at an exact bin is N/2.
	if math.Abs(best-float64(n)/2) > 1e-6 {
		t.Fatalf("peak magnitude = %g, want %g", best, float64(n)/2)
	}
}

func TestHannWindow(t *testing.T) {
	w := Hann(512)
	if w[0] != 0 {
		t.Errorf("hann[0] = %g", w[0])
	}
	if math.Abs(w[256]-1) > 1e-12 {
		t.Errorf("hann[N/2] = %g", w[256])
	}
	sum := 0.0
	for _, v := range w {
		sum += v
	}
	if math.Abs(sum-256) > 1e-9 {
		t.Errorf("hann sum = %g, want 256", sum)
	}
}
