package dsp

import (
	"fmt"
	"math"
)

// FrameFunc receives the positive-bin spectrum of one stereo STFT frame
// (full-length real/imaginary arrays of size N; bins 0..N/2 are valid and the
// function may modify both channels in place).
type FrameFunc func(lRe, lIm, rRe, rIm []float64)

// StereoSTFT is a streaming 512-point Hann-windowed STFT/ISTFT engine with
// hop 128 and overlap-add reconstruction. It is configured for a fixed
// frame size N and hop H (N%H == 0, N power of two) and preserves a constant
// algorithmic latency of N samples while outputting samples in input order.
type StereoSTFT struct {
	size     int
	hop      int
	latency  int
	window   []float64
	invGain  float64
	plan     *FFTPlan
	inL      []float64
	inR      []float64
	olaL     []float64
	olaR     []float64
	discard  int
	reL, imL []float64
	reR, imR []float64
}

// NewStereoSTFT creates an STFT engine. Typical parameters: size=512, hop=128.
func NewStereoSTFT(size, hop int) (*StereoSTFT, error) {
	if size < 2 || size&(size-1) != 0 {
		return nil, fmt.Errorf("dsp: STFT size %d must be a power of two", size)
	}
	if hop <= 0 || hop > size || size%hop != 0 {
		return nil, fmt.Errorf("dsp: STFT hop %d must divide size %d", hop, size)
	}
	plan, err := NewFFTPlan(size)
	if err != nil {
		return nil, err
	}
	window := Hann(size)
	// Overlap-add gain: sum of w^2 over the frames covering one sample.
	frames := size / hop
	gain := 0.0
	offset := hop / 2
	for m := 0; m < frames; m++ {
		idx := m*hop + offset
		if idx >= size {
			idx -= size
		}
		gain += window[idx] * window[idx]
	}
	if gain <= 0 {
		gain = 1
	}
	pre := size - hop
	s := &StereoSTFT{
		size:    size,
		hop:     hop,
		latency: size,
		window:  window,
		invGain: 1 / gain,
		plan:    plan,
		inL:     make([]float64, pre, size+hop),
		inR:     make([]float64, pre, size+hop),
		olaL:    make([]float64, size),
		olaR:    make([]float64, size),
		discard: pre,
		reL:     make([]float64, size),
		imL:     make([]float64, size),
		reR:     make([]float64, size),
		imR:     make([]float64, size),
	}
	return s, nil
}

// Latency returns the fixed processing delay in samples (equals the frame size).
func (s *StereoSTFT) Latency() int { return s.latency }

// Size returns the STFT frame size.
func (s *StereoSTFT) Size() int { return s.size }

// Hop returns the STFT hop size.
func (s *StereoSTFT) Hop() int { return s.hop }

// Reset clears all buffers and filter state.
func (s *StereoSTFT) Reset() {
	pre := s.size - s.hop
	for i := range s.inL {
		s.inL[i] = 0
		s.inR[i] = 0
	}
	s.inL = s.inL[:pre]
	s.inR = s.inR[:pre]
	for i := range s.olaL {
		s.olaL[i] = 0
		s.olaR[i] = 0
	}
	s.discard = pre
}

// Process consumes equal-length stereo input chunks and returns the samples
// that became available (in input order, delayed by Latency samples in real time).
func (s *StereoSTFT) Process(l, r []float64, fn FrameFunc) ([]float64, []float64) {
	if len(l) != len(r) {
		n := len(l)
		if len(r) < n {
			n = len(r)
		}
		l = l[:n]
		r = r[:n]
	}
	s.inL = append(s.inL, l...)
	s.inR = append(s.inR, r...)
	var outL, outR []float64
	for len(s.inL) >= s.size {
		window := s.window
		for i := 0; i < s.size; i++ {
			s.reL[i] = s.inL[i] * window[i]
			s.imL[i] = 0
			s.reR[i] = s.inR[i] * window[i]
			s.imR[i] = 0
		}
		s.plan.Forward(s.reL, s.imL)
		s.plan.Forward(s.reR, s.imR)
		if fn != nil {
			fn(s.reL, s.imL, s.reR, s.imR)
		}
		s.plan.Inverse(s.reL, s.imL)
		s.plan.Inverse(s.reR, s.imR)
		for i := 0; i < s.size; i++ {
			s.olaL[i] += s.reL[i] * window[i]
			s.olaR[i] += s.reR[i] * window[i]
		}
		if s.discard >= s.hop {
			s.discard -= s.hop
		} else {
			start := len(outL)
			outL = append(outL, make([]float64, s.hop)...)
			outR = append(outR, make([]float64, s.hop)...)
			for i := range s.hop {
				outL[start+i] = s.olaL[i] * s.invGain
				outR[start+i] = s.olaR[i] * s.invGain
			}
		}
		// Advance overlap buffers and input by hop.
		copy(s.olaL, s.olaL[s.hop:])
		for i := range s.hop {
			s.olaL[s.size-s.hop+i] = 0
		}
		copy(s.olaR, s.olaR[s.hop:])
		for i := range s.hop {
			s.olaR[s.size-s.hop+i] = 0
		}
		copy(s.inL, s.inL[s.hop:])
		s.inL = s.inL[:len(s.inL)-s.hop]
		copy(s.inR, s.inR[s.hop:])
		s.inR = s.inR[:len(s.inR)-s.hop]
	}
	return outL, outR
}

// Flush pads the stream with zeros and returns the remaining overlap-add tail.
func (s *StereoSTFT) Flush(fn FrameFunc) ([]float64, []float64) {
	zeros := make([]float64, s.size)
	return s.Process(zeros, zeros, fn)
}

// Reconstruct samples a stereo buffer through the STFT/ISTFT with an optional
// frame callback. It is a helper for tests and offline processing: the
// returned slices have the same length as the input.
func Reconstruct(l, r []float64, size, hop int, fn FrameFunc) ([]float64, []float64, error) {
	st, err := NewStereoSTFT(size, hop)
	if err != nil {
		return nil, nil, err
	}
	var outL, outR []float64
	// Process in 240-frame blocks to mirror the board pipeline.
	for pos := 0; pos < len(l); pos += 240 {
		end := pos + 240
		if end > len(l) {
			end = len(l)
		}
		// Keep block sizes aligned by padding only on the final read.
		ol, or := st.Process(l[pos:end], r[pos:end], fn)
		outL = append(outL, ol...)
		outR = append(outR, or...)
	}
	fl, fr := st.Flush(fn)
	outL = append(outL, fl...)
	outR = append(outR, fr...)
	if len(outL) > len(l) {
		outL = outL[:len(l)]
		outR = outR[:len(r)]
	}
	return outL, outR, nil
}

// Goertzel returns the complex amplitude (2/N * sum) of a signal at freqHz
// over an integer number of cycles. Used by tests and diagnostics.
func Goertzel(x []float64, freqHz, sampleRate float64) (real, imag float64) {
	if len(x) == 0 {
		return 0, 0
	}
	w := 2 * math.Pi * freqHz / sampleRate
	var re, im float64
	for i, v := range x {
		ang := w * float64(i)
		re += v * math.Cos(ang)
		im -= v * math.Sin(ang)
	}
	scale := 2 / float64(len(x))
	return re * scale, im * scale
}
