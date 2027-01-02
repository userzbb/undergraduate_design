package dsp

import (
	"math"
	"testing"
)

func TestSpectrumPeakBin1kHz(t *testing.T) {
	an := NewSpectrumAnalyzer()
	const n = 2400
	pcm := make([]int16, n*2)
	for i := range n {
		v := int16(math.Round(0.8 * 32767 * math.Sin(2*math.Pi*1000*float64(i)/48000)))
		pcm[2*i] = v
		pcm[2*i+1] = v
	}
	an.PushInterleaved(pcm)
	mags := an.Magnitudes(nil)
	if len(mags) != 512 {
		t.Fatalf("bins = %d", len(mags))
	}
	peak := 0
	for k := range mags {
		if mags[k] > mags[peak] {
			peak = k
		}
	}
	want := 1000.0 / (48000.0 / 1024.0) // 21.333 (1024-point FFT, 512 bins)
	if math.Abs(float64(peak)-want) > 1.0 {
		t.Fatalf("peak bin = %d (%.1f Hz), want ~%.2f", peak, float64(peak)*23.4375, want)
	}
	if mags[peak] < 18000 || mags[peak] > 34000 {
		t.Fatalf("peak magnitude = %d, want ~26214 (0.8 full-scale)", mags[peak])
	}
}

func TestSpectrumNormalizationAndClamp(t *testing.T) {
	an := NewSpectrumAnalyzer()
	// Amplitude 2.0 normalized must clamp to 65535.
	x := make([]float64, 2048)
	for i := range x {
		x[i] = 2.0 * math.Sin(2*math.Pi*float64(48)*float64(i)/1024)
	}
	an.PushMono(x)
	mags := an.Magnitudes(nil)
	peak := uint16(0)
	for _, m := range mags {
		if m > peak {
			peak = m
		}
	}
	if peak != 65535 {
		t.Fatalf("clamped peak = %d, want 65535", peak)
	}

	// Silence produces all zeros.
	an.Reset()
	an.PushMono(make([]float64, 2048))
	mags = an.Magnitudes(nil)
	for k, m := range mags {
		if m != 0 {
			t.Fatalf("silent bin %d = %d", k, m)
		}
	}
}
