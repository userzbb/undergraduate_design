package dsp

// VocalExtractor performs stereo center extraction in the STFT domain:
//
//	M = (L+R)/2, S = (L-R)/2
//	mask = clamp((|M|^2-|S|^2)/(|M|^2+|S|^2+eps), 0, 1)
//	smoothed = 0.6*prev + 0.4*mask
//	out = M * smoothed, duplicated to L and R
type VocalExtractor struct {
	size  int
	bins  int // size/2 + 1
	prev  []float64
	eps   float64
	maskR []float64
	maskI []float64
}

// NewVocalExtractor creates an extractor for STFT frames of length size.
func NewVocalExtractor(size int) *VocalExtractor {
	bins := size/2 + 1
	return &VocalExtractor{
		size:  size,
		bins:  bins,
		prev:  make([]float64, bins),
		eps:   1e-12,
		maskR: make([]float64, bins),
		maskI: make([]float64, bins),
	}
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
		sm := 0.6*v.prev[k] + 0.4*mask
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
