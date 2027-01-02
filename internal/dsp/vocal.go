package dsp

// Frequency-weighting and mask constants for VocalExtractor.
//
// Stereo center extraction cannot remove center-panned instruments; it only
// separates center (M=(L+R)/2) from side (S=(L-R)/2). The tunings below make
// the result perceptually vocal-oriented without destroying the vocal:
//
//   - Low-frequency center content (bass/kick, where vocal fundamentals are
//     weak) is faded out between 70 Hz and 180 Hz.
//   - In the vocal band (150-4000 Hz, edges smoothed over 100 Hz and
//     500 Hz respectively) the mask has a floor of 0.70, bounding worst-case
//     attenuation of center content that shares a bin with side energy to
//     20*log10(0.70) = 3.1 dB instead of collapsing to silence.
//   - Above ~4.2 kHz the floor fades out so wide/panned high-frequency
//     accompaniment is still strongly suppressed; a center-panned vocal
//     (S~=0) is unaffected because it stays at mask~=1.
//   - The mask is smoothed over time with 0.6*prev + 0.4*current, keeping the
//     original ~3-frame (8 ms at 48 kHz/128 hop) response and stability.
const (
	vocalLowCutStartHz = 70.0
	vocalLowCutEndHz   = 180.0

	vocalGuardStartHz = 100.0
	vocalGuardFullHz  = 200.0
	vocalGuardEndHz   = 4000.0
	vocalGuardFadeHz  = 4800.0
	vocalMaskFloor    = 0.70

	vocalSmoothPrev = 0.6
	vocalSmoothNew  = 0.4
)

// VocalExtractor performs stereo center extraction in the STFT domain:
//
//	M = (L+R)/2, S = (L-R)/2
//	mask = clamp((|M|^2-|S|^2)/(|M|^2+|S|^2+eps), 0, 1)
//	target = max(mask, floor[k]) * lowCutWeight[k]
//	smoothed = 0.6*prev + 0.4*target
//	out = M * smoothed, duplicated to L and R
//
// where floor[k] is the vocal-band mask floor and lowCutWeight[k] attenuates
// sub-vocal bass. The output is bounded by |M| (no gain > 1), so it cannot
// clip beyond the input level and cannot overflow.
type VocalExtractor struct {
	size   int
	bins   int // size/2 + 1
	prev   []float64
	eps    float64
	weight []float64 // per-bin low-frequency attenuation (0..1)
	floor  []float64 // per-bin mask floor (0..vocalMaskFloor)
	maskR  []float64
	maskI  []float64
}

// NewVocalExtractor creates an extractor for STFT frames of length size.
func NewVocalExtractor(size int) *VocalExtractor {
	bins := size/2 + 1
	v := &VocalExtractor{
		size:   size,
		bins:   bins,
		prev:   make([]float64, bins),
		eps:    1e-12,
		weight: make([]float64, bins),
		floor:  make([]float64, bins),
		maskR:  make([]float64, bins),
		maskI:  make([]float64, bins),
	}
	binHz := float64(SampleRate) / float64(size)
	for k := range bins {
		freq := float64(k) * binHz
		v.weight[k] = smoothstep01((freq - vocalLowCutStartHz) / (vocalLowCutEndHz - vocalLowCutStartHz))
		band := 1.0
		if freq < vocalGuardFullHz {
			band = smoothstep01((freq - vocalGuardStartHz) / (vocalGuardFullHz - vocalGuardStartHz))
		}
		if freq > vocalGuardEndHz {
			band = 1 - smoothstep01((freq-vocalGuardEndHz)/(vocalGuardFadeHz-vocalGuardEndHz))
		}
		v.floor[k] = vocalMaskFloor * band
	}
	return v
}

// Reset clears temporal smoothing state.
func (v *VocalExtractor) Reset() {
	for i := range v.prev {
		v.prev[i] = 0
	}
}

// ProcessFrame modifies a stereo STFT frame in place to center-extracted mono
// duplicated on both channels. Only bins 0..N/2 drive the mask; the upper
// half is mirrored for conjugate symmetry.
func (v *VocalExtractor) ProcessFrame(lRe, lIm, rRe, rIm []float64) {
	n := v.size
	for k := range v.bins {
		lr, li := lRe[k], lIm[k]
		rr, ri := rRe[k], rIm[k]
		mr := 0.5 * (lr + rr)
		mi := 0.5 * (li + ri)
		sr := 0.5 * (lr - rr)
		si := 0.5 * (li - ri)
		pm := mr*mr + mi*mi
		ps := sr*sr + si*si
		mask := (pm - ps) / (pm + ps + v.eps)
		if mask < 0 {
			mask = 0
		} else if mask > 1 {
			mask = 1
		}
		if fl := v.floor[k]; mask < fl {
			mask = fl
		}
		target := mask * v.weight[k]
		sm := vocalSmoothPrev*v.prev[k] + vocalSmoothNew*target
		v.prev[k] = sm
		or := mr * sm
		oi := mi * sm
		v.maskR[k] = or
		v.maskI[k] = oi
	}
	for k := range v.bins {
		or, oi := v.maskR[k], v.maskI[k]
		lRe[k], lIm[k] = or, oi
		rRe[k], rIm[k] = or, oi
		if k > 0 && k < n/2 {
			j := n - k
			lRe[j], lIm[j] = or, -oi
			rRe[j], rIm[j] = or, -oi
		}
	}
}

// smoothstep01 maps t to a clamped cubic smoothstep in [0,1].
func smoothstep01(t float64) float64 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	return t * t * (3 - 2*t)
}
