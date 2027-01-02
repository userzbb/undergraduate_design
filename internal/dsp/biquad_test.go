package dsp

import (
	"math"
	"testing"
)

func almost(t *testing.T, name string, got, want, tol float64) {
	t.Helper()
	if math.IsNaN(got) || math.Abs(got-want) > tol {
		t.Errorf("%s = %.6f, want %.6f ± %.6f", name, got, want, tol)
	}
}

func TestBiquadGoldenCoefficients(t *testing.T) {
	fs := 48000.0
	cases := []struct {
		name string
		spec StageSpec
		want BiquadCoeffs
	}{
		{
			name: "LP 1k Q0.7071",
			spec: StageSpec{Type: FilterLowpass, FcHz: 1000, Q: 0.70710678},
			want: BiquadCoeffs{0.003916126660, 0.007832253320, 0.003916126660, -1.815341082447, 0.831005589087},
		},
		{
			name: "HP 200 Q0.7071",
			spec: StageSpec{Type: FilterHighpass, FcHz: 200, Q: 0.70710678},
			want: BiquadCoeffs{0.981658268373, -1.963316536747, 0.981658268373, -1.962980089329, 0.963652984164},
		},
		{
			name: "PEQ 2.5k Q1 +6dB",
			spec: StageSpec{Type: FilterPeakingEQ, FcHz: 2500, Q: 1.0, GainDB: 6},
			want: BiquadCoeffs{1.101673321643, -1.700388587890, 0.694012056746, -1.700388587890, 0.795685378389},
		},
	}
	for _, tc := range cases {
		got := DesignBiquad(tc.spec, fs)
		vals := []struct {
			name     string
			got, exp float64
		}{
			{"B0", got.B0, tc.want.B0}, {"B1", got.B1, tc.want.B1}, {"B2", got.B2, tc.want.B2},
			{"A1", got.A1, tc.want.A1}, {"A2", got.A2, tc.want.A2},
		}
		for _, v := range vals {
			if math.Abs(v.got-v.exp) > 1e-9 {
				t.Errorf("%s %s = %.12f, want %.12f", tc.name, v.name, v.got, v.exp)
			}
		}
	}
}

func TestBiquadCoefficientProperties(t *testing.T) {
	fs := 48000.0
	c := DesignBiquad(StageSpec{Type: FilterLowpass, FcHz: 1000, Q: math.Sqrt2 / 2}, fs)
	almost(t, "LP DC dB", c.MagnitudeDB(1, fs), 0, 0.01)
	almost(t, "LP fc dB", c.MagnitudeDB(1000, fs), -3.0103, 0.05)
	if att := -c.MagnitudeDB(10000, fs); att < 30 {
		t.Errorf("LP 10 kHz attenuation %.1f dB < 30", att)
	}

	c = DesignBiquad(StageSpec{Type: FilterHighpass, FcHz: 200, Q: math.Sqrt2 / 2}, fs)
	almost(t, "HP high dB", c.MagnitudeDB(20000, fs), 0, 0.01)
	almost(t, "HP fc dB", c.MagnitudeDB(200, fs), -3.0103, 0.05)
	if att := -c.MagnitudeDB(10, fs); att < 40 {
		t.Errorf("HP 10 Hz attenuation %.1f dB", att)
	}

	c = DesignBiquad(StageSpec{Type: FilterBandpass, FcHz: 1000, Q: 4}, fs)
	almost(t, "BP fc dB", c.MagnitudeDB(1000, fs), 0, 0.01)
	if att := -c.MagnitudeDB(5000, fs); att < 10 {
		t.Errorf("BP 5k attenuation %.1f dB", att)
	}

	c = DesignBiquad(StageSpec{Type: FilterPeakingEQ, FcHz: 2500, Q: 1.0, GainDB: 6}, fs)
	almost(t, "PEQ fc dB", c.MagnitudeDB(2500, fs), 6, 0.02)
	almost(t, "PEQ far dB", c.MagnitudeDB(50, fs), 0, 0.05)

	c = DesignBiquad(StageSpec{Type: FilterLowShelf, FcHz: 120, Q: math.Sqrt2 / 2, GainDB: 6}, fs)
	almost(t, "LowShelf low dB", c.MagnitudeDB(20, fs), 6, 0.2)
	almost(t, "LowShelf high dB", c.MagnitudeDB(10000, fs), 0, 0.1)

	c = DesignBiquad(StageSpec{Type: FilterHighShelf, FcHz: 4000, Q: math.Sqrt2 / 2, GainDB: -6}, fs)
	almost(t, "HighShelf high dB", c.MagnitudeDB(16000, fs), -6, 0.3)
	almost(t, "HighShelf low dB", c.MagnitudeDB(100, fs), 0, 0.1)
}

func TestBiquadImpulseAndChain(t *testing.T) {
	fs := 48000.0
	spec := StageSpec{Type: FilterLowpass, FcHz: 1000, Q: 0.70710678}
	c := NewChainAt([]StageSpec{spec}, fs)
	if c.Stages() != 1 {
		t.Fatalf("stages = %d", c.Stages())
	}
	coeffs := DesignBiquad(spec, fs)
	// Transposed direct form II impulse response: first output sample is b0.
	l0, r0 := c.ProcessStereoFloat(1, 0)
	almost(t, "impulse L0", l0, coeffs.B0, 1e-15)
	almost(t, "impulse R0", r0, 0, 1e-15)
	// Second output sample: b1 - a1*b0.
	l1, _ := c.ProcessStereoFloat(0, 0)
	almost(t, "impulse L1", l1, coeffs.B1-coeffs.A1*coeffs.B0, 1e-15)

	// Chain of 0 stages is identity.
	bypass := NewChain(nil)
	if bypass.Stages() != 0 {
		t.Fatalf("bypass stages = %d", bypass.Stages())
	}
	vl, vr := bypass.ProcessStereoInt16(1234, -5678)
	if vl != 1234 || vr != -5678 {
		t.Fatalf("bypass changed samples: %d,%d", vl, vr)
	}
}

func TestBiquadInt16ClampAndClipCounter(t *testing.T) {
	// High-shelf +24 dB at 12 kHz overdrives full-scale high-frequency input.
	chain := NewChain([]StageSpec{{Type: FilterHighShelf, FcHz: 1000, Q: 0.70710678, GainDB: 24}})
	clipped := 0
	for i := range 200 {
		v := int16(30000)
		if i%2 == 1 {
			v = -30000
		}
		l, r := chain.ProcessStereoInt16(v, -v)
		if l == 32767 || l == -32768 || r == 32767 || r == -32768 {
			clipped++
		}
	}
	if chain.Clipped() == 0 || clipped == 0 {
		t.Fatalf("expected clipping: counter=%d observed=%d", chain.Clipped(), clipped)
	}
	// Values never leave int16 range by construction; explicit clamp boundaries:
	if got := chain.ClampInt16(40000); got != 32767 {
		t.Errorf("clamp high = %d", got)
	}
	if got := chain.ClampInt16(-40000); got != -32768 {
		t.Errorf("clamp low = %d", got)
	}
	before := chain.Clipped()
	chain.Reset()
	if chain.Clipped() != before {
		t.Errorf("Reset changed clip counter")
	}
	chain.ResetClipped()
	if chain.Clipped() != 0 {
		t.Errorf("ResetClipped left %d", chain.Clipped())
	}
}
