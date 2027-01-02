package dsp

import (
	"math"
	"math/rand/v2"
	"testing"
)

func TestSTFTReconstruction(t *testing.T) {
	const total = 24000
	rng := rand.New(rand.NewPCG(7, 99))
	l := make([]float64, total)
	r := make([]float64, total)
	for i := range total {
		l[i] = (rng.Float64()*2 - 1) * 0.5
		r[i] = (rng.Float64()*2 - 1) * 0.5
	}
	outL, outR, err := Reconstruct(l, r, 512, 128, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(outL) != total || len(outR) != total {
		t.Fatalf("length = %d/%d, want %d", len(outL), len(outR), total)
	}
	var errL, errR, sigL, sigR float64
	count := 0
	for i := range total {
		dl := outL[i] - l[i]
		dr := outR[i] - r[i]
		if i >= 1024 && i < total-1024 {
			errL += dl * dl
			errR += dr * dr
			sigL += l[i] * l[i]
			sigR += r[i] * r[i]
			count++
		}
	}
	relL := 10 * math.Log10(errL/(sigL+1e-30))
	relR := 10 * math.Log10(errR/(sigR+1e-30))
	// Reconstruction error in dBFS (full scale = 1.0).
	dbfsL := 10 * math.Log10(errL/float64(count)+1e-30)
	dbfsR := 10 * math.Log10(errR/float64(count)+1e-30)
	t.Logf("reconstruction error: relative L=%.1f dB R=%.1f dB; dBFS L=%.1f dB R=%.1f dB", relL, relR, dbfsL, dbfsR)
	if dbfsL > -80 || dbfsR > -80 {
		t.Fatalf("reconstruction error too high: L %.1f dBFS, R %.1f dBFS", dbfsL, dbfsR)
	}
}

func TestSTFTLatencyAndBlockStreaming(t *testing.T) {
	st, err := NewStereoSTFT(512, 128)
	if err != nil {
		t.Fatal(err)
	}
	if st.Latency() != 512 {
		t.Fatalf("latency = %d", st.Latency())
	}
	// First 240-frame block cannot produce output (512-sample latency).
	l := make([]float64, 240)
	outL, outR := st.Process(l, l, nil)
	if len(outL) != 0 || len(outR) != 0 {
		t.Fatalf("unexpected early output %d/%d", len(outL), len(outR))
	}
	// After two more blocks we should have output, and no more than 240 per block.
	totalOut := 0
	for range 2 {
		outL, outR = st.Process(make([]float64, 240), make([]float64, 240), nil)
		if len(outL) != len(outR) {
			t.Fatalf("L/R output mismatch")
		}
		totalOut += len(outL)
	}
	if totalOut != 256 {
		t.Fatalf("output after 3 blocks (720 samples) = %d, want 256", totalOut)
	}
}

func TestSTFTThroughputSines(t *testing.T) {
	// A centered 1 kHz tone should survive an identity STFT at unity gain.
	const total = 14400 // 0.3 s
	l := make([]float64, total)
	for i := range total {
		l[i] = 0.5 * math.Sin(2*math.Pi*1000*float64(i)/48000)
	}
	out, _, err := Reconstruct(l, l, 512, 128, nil)
	if err != nil {
		t.Fatal(err)
	}
	seg := out[4800 : 4800+4800]
	re, im := Goertzel(seg, 1000, 48000)
	amp := math.Hypot(re, im)
	if math.Abs(20*math.Log10(amp/0.5)) > 0.05 {
		t.Fatalf("1 kHz amplitude %g, want 0.5", amp)
	}
}
