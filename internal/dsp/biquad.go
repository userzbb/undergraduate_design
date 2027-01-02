// Package dsp implements the board-side audio DSP: biquad EQ, FFT/STFT,
// vocal center extraction, spectral-subtraction denoise and spectrum analysis.
package dsp

import "math"

// SampleRate is the fixed stream sample rate.
const SampleRate = 48000

// FilterType matches the ZAS1 CONFIG Stage type enum.
type FilterType int

const (
	FilterLowpass FilterType = iota
	FilterHighpass
	FilterBandpass
	FilterPeakingEQ
	FilterLowShelf
	FilterHighShelf
)

// StageSpec describes one biquad stage.
type StageSpec struct {
	Type   FilterType
	FcHz   float64
	Q      float64
	GainDB float64
}

// BiquadCoeffs are normalized (a0 = 1) biquad coefficients.
type BiquadCoeffs struct {
	B0, B1, B2 float64
	A1, A2     float64
}

// DesignBiquad computes RBJ Audio EQ Cookbook coefficients for a stage.
func DesignBiquad(spec StageSpec, sampleRate float64) BiquadCoeffs {
	fc := spec.FcHz
	if fc < 1 {
		fc = 1
	}
	if fc > sampleRate/2-1 {
		fc = sampleRate/2 - 1
	}
	q := spec.Q
	if q <= 0 {
		q = math.Sqrt2 / 2
	}
	w0 := 2 * math.Pi * fc / sampleRate
	cosw := math.Cos(w0)
	sinw := math.Sin(w0)
	alpha := sinw / (2 * q)
	a0 := 1 + alpha
	var b0, b1, b2, a1, a2 float64
	switch spec.Type {
	case FilterLowpass:
		b0 = (1 - cosw) / 2
		b1 = 1 - cosw
		b2 = (1 - cosw) / 2
		a1 = -2 * cosw
		a2 = 1 - alpha
	case FilterHighpass:
		b0 = (1 + cosw) / 2
		b1 = -(1 + cosw)
		b2 = (1 + cosw) / 2
		a1 = -2 * cosw
		a2 = 1 - alpha
	case FilterBandpass:
		// Constant 0 dB peak gain.
		b0 = alpha
		b1 = 0
		b2 = -alpha
		a1 = -2 * cosw
		a2 = 1 - alpha
	case FilterPeakingEQ:
		A := math.Pow(10, spec.GainDB/40)
		b0 = 1 + alpha*A
		b1 = -2 * cosw
		b2 = 1 - alpha*A
		a0 = 1 + alpha/A
		a1 = -2 * cosw
		a2 = 1 - alpha/A
	case FilterLowShelf:
		A := math.Pow(10, spec.GainDB/40)
		s := 2 * math.Sqrt(A) * alpha
		b0 = A * ((A + 1) - (A-1)*cosw + s)
		b1 = 2 * A * ((A - 1) - (A+1)*cosw)
		b2 = A * ((A + 1) - (A-1)*cosw - s)
		a0 = (A + 1) + (A-1)*cosw + s
		a1 = -2 * ((A - 1) + (A+1)*cosw)
		a2 = (A + 1) + (A-1)*cosw - s
	case FilterHighShelf:
		A := math.Pow(10, spec.GainDB/40)
		s := 2 * math.Sqrt(A) * alpha
		b0 = A * ((A + 1) + (A-1)*cosw + s)
		b1 = -2 * A * ((A - 1) + (A+1)*cosw)
		b2 = A * ((A + 1) + (A-1)*cosw - s)
		a0 = (A + 1) - (A-1)*cosw + s
		a1 = 2 * ((A - 1) - (A+1)*cosw)
		a2 = (A + 1) - (A-1)*cosw - s
	default:
		return BiquadCoeffs{B0: 1}
	}
	inv := 1 / a0
	return BiquadCoeffs{
		B0: b0 * inv,
		B1: b1 * inv,
		B2: b2 * inv,
		A1: a1 * inv,
		A2: a2 * inv,
	}
}

// Magnitude returns the linear frequency response magnitude at freqHz.
func (c BiquadCoeffs) Magnitude(freqHz, sampleRate float64) float64 {
	w := 2 * math.Pi * freqHz / sampleRate
	cosw := math.Cos(w)
	sinw := math.Sin(w)
	cos2 := math.Cos(2 * w)
	sin2 := math.Sin(2 * w)
	// z^-1 = cos - j sin, z^-2 = cos2 - j sin2.
	br := c.B0 + c.B1*cosw + c.B2*cos2
	bi := -(c.B1*sinw + c.B2*sin2)
	ar := 1 + c.A1*cosw + c.A2*cos2
	ai := -(c.A1*sinw + c.A2*sin2)
	num := math.Hypot(br, bi)
	den := math.Hypot(ar, ai)
	if den == 0 {
		return 0
	}
	return num / den
}

// MagnitudeDB returns the frequency response in dB.
func (c BiquadCoeffs) MagnitudeDB(freqHz, sampleRate float64) float64 {
	m := c.Magnitude(freqHz, sampleRate)
	if m <= 0 {
		return -200
	}
	return 20 * math.Log10(m)
}

type biquadStage struct {
	c  BiquadCoeffs
	z1 [2]float64
	z2 [2]float64
}

// Chain is a 0..6 stage stereo biquad chain with per-channel state and an
// int16 clipping counter.
type Chain struct {
	fs      float64
	stages  []biquadStage
	clipped uint64
}

// NewChain builds a chain for 48 kHz from the enabled stage specs.
func NewChain(specs []StageSpec) *Chain {
	return NewChainAt(specs, SampleRate)
}

// NewChainAt builds a chain at the given sample rate.
func NewChainAt(specs []StageSpec, sampleRate float64) *Chain {
	if sampleRate <= 0 {
		sampleRate = SampleRate
	}
	c := &Chain{fs: sampleRate, stages: make([]biquadStage, 0, len(specs))}
	for _, s := range specs {
		c.stages = append(c.stages, biquadStage{c: DesignBiquad(s, sampleRate)})
	}
	return c
}

// Stages returns the number of stages in the chain.
func (c *Chain) Stages() int { return len(c.stages) }

// Reset clears filter state but keeps coefficients and the clipping counter.
func (c *Chain) Reset() {
	for i := range c.stages {
		c.stages[i].z1 = [2]float64{}
		c.stages[i].z2 = [2]float64{}
	}
}

// ProcessStereoFloat filters one stereo sample without clamping.
func (c *Chain) ProcessStereoFloat(l, r float64) (float64, float64) {
	x := [2]float64{l, r}
	for i := range c.stages {
		st := &c.stages[i]
		for ch := 0; ch < 2; ch++ {
			in := x[ch]
			y := st.c.B0*in + st.z1[ch]
			st.z1[ch] = st.c.B1*in - st.c.A1*y + st.z2[ch]
			st.z2[ch] = st.c.B2*in - st.c.A2*y
			x[ch] = y
		}
	}
	return x[0], x[1]
}

// ClampInt16 rounds and saturates a float sample to int16, counting clips.
func (c *Chain) ClampInt16(v float64) int16 {
	r := math.Round(v)
	if r > math.MaxInt16 {
		r = math.MaxInt16
		c.clipped++
	} else if r < math.MinInt16 {
		r = math.MinInt16
		c.clipped++
	}
	return int16(r)
}

// ProcessStereoInt16 filters and clamps one stereo sample.
func (c *Chain) ProcessStereoInt16(l, r int16) (int16, int16) {
	fl, fr := c.ProcessStereoFloat(float64(l), float64(r))
	return c.ClampInt16(fl), c.ClampInt16(fr)
}

// ProcessBlockInt16 filters an interleaved stereo block, returning a new slice.
func (c *Chain) ProcessBlockInt16(in []int16, dst []int16) {
	if dst == nil || len(dst) != len(in) {
		dst = make([]int16, len(in))
	}
	for i := 0; i+1 < len(in); i += 2 {
		l, r := c.ProcessStereoInt16(in[i], in[i+1])
		dst[i], dst[i+1] = l, r
	}
}

// Clipped returns the number of clips counted since construction/last ResetClipped.
func (c *Chain) Clipped() uint64 { return c.clipped }

// ResetClipped clears the clipping counter.
func (c *Chain) ResetClipped() { c.clipped = 0 }
