package hwdspmodel

import "math"

// toneComp is one sinusoidal component: s(n) = amp * sin(2*pi*freq*n/48000 + phase).
type toneComp struct {
	Freq, AmpL, AmpR, Phase float64
}

// toneMix builds n stereo frames from sinusoidal components (rounded and
// clamped to S16).
func toneMix(n int, comps ...toneComp) []Frame {
	out := make([]Frame, n)
	for i := range out {
		var l, r float64
		for _, c := range comps {
			s := math.Sin(2*math.Pi*c.Freq*float64(i)/float64(SampleRate) + c.Phase)
			l += c.AmpL * s
			r += c.AmpR * s
		}
		out[i] = Frame{L: clamp16(int64(math.Round(l))), R: clamp16(int64(math.Round(r)))}
	}
	return out
}

// addFrames sums two equal-length streams, clamping to S16.
func addFrames(a, b []Frame) []Frame {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	out := make([]Frame, n)
	for i := range out {
		out[i] = Frame{
			L: clamp16(int64(a[i].L) + int64(b[i].L)),
			R: clamp16(int64(a[i].R) + int64(b[i].R)),
		}
	}
	return out
}

// repeatFeed feeds frames to a model in a repeating chunk pattern.
func feedChunks(m *Model, in []Frame, chunks []int) []Frame {
	var out []Frame
	pos, ci := 0, 0
	for pos < len(in) {
		n := chunks[ci%len(chunks)]
		ci++
		if n > len(in)-pos {
			n = len(in) - pos
		}
		out = append(out, m.ProcessFrames(in[pos:pos+n])...)
		pos += n
	}
	return out
}

// toneAmp estimates the amplitude of a sinusoid at freqHz over mono samples
// (mean of L and R) using a direct DFT correlation.
func toneAmp(frames []Frame, freqHz float64) float64 {
	n := len(frames)
	if n == 0 {
		return 0
	}
	var re, im float64
	for i, f := range frames {
		x := 0.5 * (float64(f.L) + float64(f.R))
		ang := 2 * math.Pi * freqHz * float64(i) / float64(SampleRate)
		re += x * math.Cos(ang)
		im += x * math.Sin(ang)
	}
	return 2 * math.Hypot(re, im) / float64(n)
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// rmsFrames returns the RMS over both channels in S16 LSB.
func rmsFrames(frames []Frame) float64 {
	if len(frames) == 0 {
		return 0
	}
	var sum float64
	for _, f := range frames {
		sum += float64(f.L)*float64(f.L) + float64(f.R)*float64(f.R)
	}
	return math.Sqrt(sum / float64(2*len(frames)))
}

// biquadChainStages is the 6-stage test chain used by the biquad vectors:
// HP 200, LP 3400, LowShelf 120 +12 dB, PEQ 2500 +5 dB, PEQ 500 -3 dB, HP 80.
func biquadChainSpecs() []struct {
	Kind FilterKind
	Fc   float64
	Q    float64
	Gain float64
} {
	return []struct {
		Kind FilterKind
		Fc   float64
		Q    float64
		Gain float64
	}{
		{FilterHighpass, 200, 0.70710678, 0},
		{FilterLowpass, 3400, 0.70710678, 0},
		{FilterLowShelf, 120, 0.70710678, 12},
		{FilterPeakingEQ, 2500, 1.0, 5},
		{FilterPeakingEQ, 500, 1.0, -3},
		{FilterHighpass, 80, 0.70710678, 0},
	}
}

func biquadChainStages() Stages {
	s := IdentityStages()
	for i, spec := range biquadChainSpecs() {
		s[i] = DesignCoefs(spec.Kind, spec.Fc, spec.Q, spec.Gain)
	}
	return s
}

func biquadChainFloat() [][5]float64 {
	out := make([][5]float64, 0, BiquadStages)
	for _, spec := range biquadChainSpecs() {
		out = append(out, DesignCoefsFloat(spec.Kind, spec.Fc, spec.Q, spec.Gain))
	}
	return out
}
