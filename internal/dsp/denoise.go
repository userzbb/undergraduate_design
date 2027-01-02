package dsp

import "math"

// DenoiseProcessor implements stationary spectral-subtraction noise reduction
// over STFT frames (512-point frames, 257 bins). Noise PSD is learned from a
// 1 s average of STFT frame power (after vocal extraction, before denoise) and
// kept per channel so that denoise operates per-channel when vocal is off.
type DenoiseProcessor struct {
	size   int
	bins   int          // size/2 + 1
	accum  [2][]float64 // sum of |X|^2 during learning
	accumN int          // frames accumulated
	psd    [2][]float64 // learned noise PSD
	ready  bool
	// smoothed current power (small time smoothing reduces variance; kept
	// separate per channel/bin)
	pow    [2][]float64
	haveP  bool
	smooth float64
}

const denoiseEps = 1e-12

// NewDenoiseProcessor creates a denoiser for STFT frames of length size.
func NewDenoiseProcessor(size int) *DenoiseProcessor {
	bins := size/2 + 1
	d := &DenoiseProcessor{size: size, bins: bins, smooth: 0.6}
	for ch := range 2 {
		d.accum[ch] = make([]float64, bins)
		d.psd[ch] = make([]float64, bins)
		d.pow[ch] = make([]float64, bins)
	}
	return d
}

// ResetProfile clears the learned profile and learning accumulators.
func (d *DenoiseProcessor) ResetProfile() {
	for ch := range 2 {
		for k := range d.bins {
			d.accum[ch][k] = 0
			d.psd[ch][k] = 0
		}
	}
	d.accumN = 0
	d.ready = false
}

// ResetSmoothing clears the current-frame power smoothing state.
func (d *DenoiseProcessor) ResetSmoothing() {
	for ch := range 2 {
		for k := range d.bins {
			d.pow[ch][k] = 0
		}
	}
	d.haveP = false
}

// NoiseReady reports whether a noise profile is available.
func (d *DenoiseProcessor) NoiseReady() bool { return d.ready }

// Bins returns the number of PSD bins (size/2+1).
func (d *DenoiseProcessor) Bins() int { return d.bins }

// Profile returns a copy of the learned PSD (or nil when not ready).
func (d *DenoiseProcessor) Profile() [2][]float64 {
	if !d.ready {
		return [2][]float64{}
	}
	out := [2][]float64{make([]float64, d.bins), make([]float64, d.bins)}
	for ch := range 2 {
		copy(out[ch], d.psd[ch])
	}
	return out
}

// SetProfile installs a learned noise PSD directly (used by tests/tools).
func (d *DenoiseProcessor) SetProfile(psd [2][]float64) error {
	for ch := range 2 {
		if len(psd[ch]) != d.bins {
			return errDenoiseProfile
		}
	}
	for ch := range 2 {
		copy(d.psd[ch], psd[ch])
	}
	d.ready = true
	return nil
}

type denoiseError string

func (e denoiseError) Error() string { return string(e) }

const errDenoiseProfile = denoiseError("dsp: noise profile bin mismatch")

// AccumulateFrame adds the power spectrum of one stereo frame to the learning
// accumulator. Call after vocal processing.
func (d *DenoiseProcessor) AccumulateFrame(lRe, lIm, rRe, rIm []float64) {
	for k := range d.bins {
		d.accum[0][k] += lRe[k]*lRe[k] + lIm[k]*lIm[k]
		d.accum[1][k] += rRe[k]*rRe[k] + rIm[k]*rIm[k]
	}
	d.accumN++
}

// AccumulatedFrames returns how many frames have been accumulated.
func (d *DenoiseProcessor) AccumulatedFrames() int { return d.accumN }

// FinishLearning averages the accumulated frames into the noise profile and
// marks it ready. It returns false when no frames were accumulated.
func (d *DenoiseProcessor) FinishLearning() bool {
	if d.accumN == 0 {
		return false
	}
	inv := 1 / float64(d.accumN)
	for ch := range 2 {
		for k := range d.bins {
			d.psd[ch][k] = d.accum[ch][k] * inv
			d.accum[ch][k] = 0
		}
	}
	d.accumN = 0
	d.ready = true
	d.ResetSmoothing()
	return true
}

// ProcessFrame applies spectral-subtraction gain to one stereo frame.
// alpha = strength/100; g = max(sqrt(max(1 - alpha*N/(P+eps), 0)), 0.1).
func (d *DenoiseProcessor) ProcessFrame(lRe, lIm, rRe, rIm []float64, strength uint8) {
	if !d.ready {
		return
	}
	if strength > 100 {
		strength = 100
	}
	alpha := float64(strength) / 100
	n := d.size
	for ch := range 2 {
		var re, im []float64
		if ch == 0 {
			re, im = lRe, lIm
		} else {
			re, im = rRe, rIm
		}
		for k := range d.bins {
			p := re[k]*re[k] + im[k]*im[k]
			if d.haveP {
				p = d.smooth*d.pow[ch][k] + (1-d.smooth)*p
			}
			d.pow[ch][k] = p
			nb := d.psd[ch][k]
			frac := 1 - alpha*nb/(p+denoiseEps)
			if frac < 0 {
				frac = 0
			}
			g := math.Sqrt(frac)
			if g < 0.1 {
				g = 0.1
			}
			// Apply symmetric real gain to bin k and its conjugate mirror.
			re[k] *= g
			im[k] *= g
			if k > 0 && k < n/2 {
				j := n - k
				re[j] *= g
				im[j] *= g
			}
		}
	}
	// Share smoothed power between channels only to keep both channels'
	// smoothing primed; each channel keeps its own estimate when vocal is off.
	d.haveP = true
}
