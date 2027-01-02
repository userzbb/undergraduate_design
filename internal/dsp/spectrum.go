package dsp

import "math"

// SpectrumAnalyzer computes a 1024-point Hann-windowed FFT over the most
// recent final-output mono mix (L+R)/2 and returns 512 magnitude bins
// normalized as sqrt(re^2+im^2)/(N/2)*65535, clamped to [0,65535].
type SpectrumAnalyzer struct {
	n      int
	bins   int
	window []float64
	plan   *FFTPlan
	ring   []float64 // normalized samples in [-1,1]
	pos    int
	count  int
	re, im []float64
	out    []uint16
}

// NewSpectrumAnalyzer creates a 1024-point analyzer (512 bins).
func NewSpectrumAnalyzer() *SpectrumAnalyzer {
	const n = 1024
	plan, err := NewFFTPlan(n)
	if err != nil {
		panic(err)
	}
	return &SpectrumAnalyzer{
		n:      n,
		bins:   n / 2,
		window: Hann(n),
		plan:   plan,
		ring:   make([]float64, n),
		re:     make([]float64, n),
		im:     make([]float64, n),
		out:    make([]uint16, n/2),
	}
}

// Reset clears the sample history.
func (s *SpectrumAnalyzer) Reset() {
	for i := range s.ring {
		s.ring[i] = 0
	}
	s.pos = 0
	s.count = 0
}

// PushInterleaved consumes interleaved stereo int16 PCM and updates the mono
// mix ring buffer.
func (s *SpectrumAnalyzer) PushInterleaved(pcm []int16) {
	for i := 0; i+1 < len(pcm); i += 2 {
		mono := (float64(pcm[i]) + float64(pcm[i+1])) * 0.5 / 32768.0
		s.ring[s.pos] = mono
		s.pos++
		if s.pos == s.n {
			s.pos = 0
		}
		if s.count < s.n {
			s.count++
		}
	}
}

// PushMono consumes normalized mono samples in [-1,1].
func (s *SpectrumAnalyzer) PushMono(samples []float64) {
	for _, v := range samples {
		s.ring[s.pos] = v
		s.pos++
		if s.pos == s.n {
			s.pos = 0
		}
		if s.count < s.n {
			s.count++
		}
	}
}

// Magnitudes fills dst (len 512) with the current spectrum bins. It reuses an
// internal scratch buffer when dst is nil.
func (s *SpectrumAnalyzer) Magnitudes(dst []uint16) []uint16 {
	if len(dst) != s.bins {
		dst = make([]uint16, s.bins)
	}
	n := s.n
	// Linearize ring oldest -> newest.
	start := s.pos
	for i := range n {
		idx := start + i
		if idx >= n {
			idx -= n
		}
		s.re[i] = s.ring[idx] * s.window[i]
		s.im[i] = 0
	}
	s.plan.Forward(s.re, s.im)
	norm := 1.0 / float64(n/2)
	for k := range s.bins {
		mag := math.Hypot(s.re[k], s.im[k]) * norm * 65535
		if math.IsNaN(mag) || mag < 0 {
			mag = 0
		}
		if mag > 65535 {
			mag = 65535
		}
		dst[k] = uint16(math.Round(mag))
	}
	return dst
}

// Fill implements streaming into a caller-provided slice, matching the
// package-level convention used by board/spectrum tests.
func (s *SpectrumAnalyzer) Bins() int { return s.bins }
