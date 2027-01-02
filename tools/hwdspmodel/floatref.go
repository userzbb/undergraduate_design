package hwdspmodel

import "math"

// float64 reference tables (computed once; not used by the fixed model).
var (
	fHann512  = makeFloatHann(FrameSize)
	fHann1024 = makeFloatHann(SpecFrameSize)
	fTw       = makeFloatTwiddles(SpecFrameSize)
)

func makeFloatHann(n int) []float64 {
	w := make([]float64, n)
	for i := range n {
		w[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(n))
	}
	return w
}

type floatTw struct{ re, im []float64 }

func makeFloatTwiddles(n int) floatTw {
	re := make([]float64, n/2)
	im := make([]float64, n/2)
	for k := range n / 2 {
		ang := 2 * math.Pi * float64(k) / float64(n)
		re[k] = math.Cos(ang)
		im[k] = math.Sin(ang)
	}
	return floatTw{re: re, im: im}
}

// fftFloat is a standard radix-2 DIT FFT; inverse includes 1/N scaling.
func fftFloat(re, im []float64, inverse bool) {
	n := len(re)
	rev := rev512
	if n == SpecFrameSize {
		rev = rev1024
	}
	for i := range n {
		j := int(rev[i])
		if j > i {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	stride := len(fTw.re) / (n / 2)
	stage := 0
	for size := 2; size <= n; size <<= 1 {
		stage++
		half := size >> 1
		step := n / size
		for start := 0; start < n; start += size {
			for j := range half {
				idx := j * step * stride
				wr := fTw.re[idx]
				wi := fTw.im[idx]
				if !inverse {
					wi = -wi
				}
				a := start + j
				b := a + half
				tr := re[b]*wr - im[b]*wi
				ti := re[b]*wi + im[b]*wr
				re[b] = re[a] - tr
				im[b] = im[a] - ti
				re[a] += tr
				im[a] += ti
			}
		}
	}
	if inverse && stage > 0 {
		inv := 1 / float64(n)
		for i := range n {
			re[i] *= inv
			im[i] *= inv
		}
	}
}

// FloatRef is a float64 reference implementation of the same pipeline
// (contract algorithms in real arithmetic, ideal Biquad coefficients,
// alpha = strengthQ15/32768). It is used to measure fixed-point fidelity; its
// outputs are clamped/rounded to S16 like the fixed model.
type FloatRef struct {
	ctrl   uint32
	alpha  float64
	stages [][5]float64

	inL, inR   []float64
	olaL, olaR [FrameSize]float64
	lRe, lIm   []float64
	rRe, rIm   []float64
	frameIdx   int

	vocalPrev [Bins]float64

	accum    [2][Bins]float64
	accumN   int
	psd      [2][Bins]float64
	ready    bool
	learning bool
	pow      [2][Bins]float64
	haveP    bool

	z1, z2 [BiquadStages][2]float64

	ring  [SpecFrameSize]float64
	pos   int
	count int
	tick  int
	bins  [SpecBins]uint16
	seq   uint32
	re    []float64
	im    []float64
}

// NewFloatRef builds a float reference. ctrl uses the CTRL bit layout (bit5=1
// starts noise learning, bit7 ignored); strengthQ15 is 0..32768; stages holds
// up to 6 float biquad coefficient sets (b0,b1,b2,a1,a2); missing stages are
// identity.
func NewFloatRef(ctrl, strengthQ15 uint32, stages [][5]float64) *FloatRef {
	f := &FloatRef{
		ctrl:   ctrl & (ctrlConfigMask | CtrlNoiseLearn),
		alpha:  float64(strengthQ15) / float64(strengthMax),
		stages: make([][5]float64, BiquadStages),
	}
	for i := range f.stages {
		f.stages[i] = [5]float64{1, 0, 0, 0, 0}
	}
	for i := 0; i < len(stages) && i < BiquadStages; i++ {
		f.stages[i] = stages[i]
	}
	if f.alpha > 1 {
		f.alpha = 1
	}
	f.lRe, f.lIm = make([]float64, FrameSize), make([]float64, FrameSize)
	f.rRe, f.rIm = make([]float64, FrameSize), make([]float64, FrameSize)
	f.re, f.im = make([]float64, SpecFrameSize), make([]float64, SpecFrameSize)
	f.inL = make([]float64, FrameSize-Hop)
	f.inR = make([]float64, FrameSize-Hop)
	if f.ctrl&CtrlNoiseLearn != 0 {
		f.startLearning()
	}
	return f
}

// NoiseReady reports whether a float noise profile is installed.
func (f *FloatRef) NoiseReady() bool { return f.ready }

// SpectrumSeq returns the float reference's snapshot counter.
func (f *FloatRef) SpectrumSeq() uint32 { return f.seq }

// SpectrumBins returns the last float spectrum snapshot.
func (f *FloatRef) SpectrumBins() [SpecBins]uint16 { return f.bins }

func (f *FloatRef) startLearning() {
	f.accum = [2][Bins]float64{}
	f.accumN = 0
	f.psd = [2][Bins]float64{}
	f.ready = false
	f.learning = true
	f.resetSmoothing()
}

func (f *FloatRef) resetSmoothing() {
	f.pow = [2][Bins]float64{}
	f.haveP = false
}

// SoftReset resets streaming state and noise profile like the fixed model.
func (f *FloatRef) SoftReset() {
	f.inL = make([]float64, FrameSize-Hop)
	f.inR = make([]float64, FrameSize-Hop)
	f.olaL = [FrameSize]float64{}
	f.olaR = [FrameSize]float64{}
	f.frameIdx = 0
	f.vocalPrev = [Bins]float64{}
	f.accum = [2][Bins]float64{}
	f.accumN = 0
	f.psd = [2][Bins]float64{}
	f.ready = false
	f.learning = false
	f.resetSmoothing()
	f.z1 = [BiquadStages][2]float64{}
	f.z2 = [BiquadStages][2]float64{}
	f.ring = [SpecFrameSize]float64{}
	f.pos, f.count, f.tick = 0, 0, 0
	f.bins = [SpecBins]uint16{}
	f.seq = 0
	f.ctrl &^= CtrlNoiseLearn
}

// ProcessFrames mirrors Model.ProcessFrames in float64.
func (f *FloatRef) ProcessFrames(in []Frame) []Frame {
	if f.ctrl&CtrlEnable == 0 {
		return nil
	}
	out := make([]Frame, 0, len(in))
	for _, fr := range in {
		f.inL = append(f.inL, float64(fr.L)/32768)
		f.inR = append(f.inR, float64(fr.R)/32768)
		for len(f.inL) >= FrameSize {
			out = f.processFrame(out)
			copy(f.inL, f.inL[Hop:])
			f.inL = f.inL[:len(f.inL)-Hop]
			copy(f.inR, f.inR[Hop:])
			f.inR = f.inR[:len(f.inR)-Hop]
		}
	}
	return out
}

func (f *FloatRef) processFrame(out []Frame) []Frame {
	for i := range FrameSize {
		f.lRe[i] = f.inL[i] * fHann512[i]
		f.lIm[i] = 0
		f.rRe[i] = f.inR[i] * fHann512[i]
		f.rIm[i] = 0
	}
	fftFloat(f.lRe, f.lIm, false)
	fftFloat(f.rRe, f.rIm, false)

	if f.ctrl&CtrlVocal != 0 {
		f.vocalFrame()
	}
	if f.learning {
		for k := range Bins {
			f.accum[0][k] += f.lRe[k]*f.lRe[k] + f.lIm[k]*f.lIm[k]
			f.accum[1][k] += f.rRe[k]*f.rRe[k] + f.rIm[k]*f.rIm[k]
		}
		f.accumN++
		if f.accumN >= NoiseLearnFrames {
			inv := 1 / float64(f.accumN)
			for ch := range 2 {
				for k := range Bins {
					f.psd[ch][k] = f.accum[ch][k] * inv
					f.accum[ch][k] = 0
				}
			}
			f.accumN = 0
			f.ready = true
			f.learning = false
			f.ctrl &^= CtrlNoiseLearn
			f.resetSmoothing()
		}
	} else if f.ctrl&CtrlDenoise != 0 && f.ready {
		f.denoiseFrame()
	}

	fftFloat(f.lRe, f.lIm, true)
	fftFloat(f.rRe, f.rIm, true)

	for i := range FrameSize {
		f.olaL[i] += f.lRe[i] * fHann512[i]
		f.olaR[i] += f.rRe[i] * fHann512[i]
	}
	f.frameIdx++
	if f.frameIdx >= FrameSize/Hop {
		for j := range Hop {
			out = append(out, f.emit(f.olaL[j]*2.0/3.0, f.olaR[j]*2.0/3.0))
		}
	}
	copy(f.olaL[:], f.olaL[Hop:])
	clear(f.olaL[FrameSize-Hop:])
	copy(f.olaR[:], f.olaR[Hop:])
	clear(f.olaR[FrameSize-Hop:])
	return out
}

func clampFloatSample(v float64) int16 {
	r := math.Round(v * 32768)
	if r > math.MaxInt16 {
		return math.MaxInt16
	}
	if r < math.MinInt16 {
		return math.MinInt16
	}
	return int16(r)
}

func (f *FloatRef) emit(l, r float64) Frame {
	if f.ctrl&CtrlBiquad != 0 {
		x := [2]float64{l, r}
		for s := range BiquadStages {
			c := f.stages[s]
			for ch := range 2 {
				in := x[ch]
				y := c[0]*in + f.z1[s][ch]
				f.z1[s][ch] = c[1]*in - c[3]*y + f.z2[s][ch]
				f.z2[s][ch] = c[2]*in - c[4]*y
				x[ch] = y
			}
		}
		l, r = x[0], x[1]
	}
	sl, sr := clampFloatSample(l), clampFloatSample(r)
	f.spectrumPush(sl, sr)
	return Frame{L: sl, R: sr}
}

func smoothstep01f(t float64) float64 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	return t * t * (3 - 2*t)
}

// floatBand matches internal/dsp.VocalExtractor (branch dsp-vocal-extraction):
// smoothstep up 100-200 Hz, 1 in 200..4000 Hz, smoothstep down 4000-4800 Hz.
func floatBand(freq float64) float64 {
	switch {
	case freq < 200:
		return smoothstep01f((freq - 100) / (200 - 100))
	case freq > 4000:
		return 1 - smoothstep01f((freq-4000)/(4800-4000))
	default:
		return 1
	}
}

func (f *FloatRef) vocalFrame() {
	const eps = 1e-12
	var outRe, outIm [Bins]float64
	for k := range Bins {
		lr, li := f.lRe[k], f.lIm[k]
		rr, ri := f.rRe[k], f.rIm[k]
		mr, mi := 0.5*(lr+rr), 0.5*(li+ri)
		sr, si := 0.5*(lr-rr), 0.5*(li-ri)
		pm := mr*mr + mi*mi
		ps := sr*sr + si*si
		mask := (pm - ps) / (pm + ps + eps)
		if mask < 0 {
			mask = 0
		} else if mask > 1 {
			mask = 1
		}
		freq := float64(k) * 93.75
		fl := 0.70 * floatBand(freq)
		if mask < fl {
			mask = fl
		}
		target := mask * smoothstep01f((freq-70)/(180-70))
		sm := 0.6*f.vocalPrev[k] + 0.4*target
		f.vocalPrev[k] = sm
		outRe[k] = mr * sm
		outIm[k] = mi * sm
	}
	for k := range Bins {
		f.lRe[k], f.lIm[k] = outRe[k], outIm[k]
		f.rRe[k], f.rIm[k] = outRe[k], outIm[k]
		if k > 0 && k < FrameSize/2 {
			j := FrameSize - k
			f.lRe[j], f.lIm[j] = outRe[k], -outIm[k]
			f.rRe[j], f.rIm[j] = outRe[k], -outIm[k]
		}
	}
}

func (f *FloatRef) denoiseFrame() {
	const eps = 1e-12
	for ch := range 2 {
		var re, im []float64
		if ch == 0 {
			re, im = f.lRe, f.lIm
		} else {
			re, im = f.rRe, f.rIm
		}
		for k := range Bins {
			p := re[k]*re[k] + im[k]*im[k]
			if f.haveP {
				p = 0.6*f.pow[ch][k] + 0.4*p
			}
			f.pow[ch][k] = p
			frac := 1 - f.alpha*f.psd[ch][k]/(p+eps)
			if frac < 0 {
				frac = 0
			}
			g := math.Sqrt(frac)
			if g < 0.1 {
				g = 0.1
			}
			re[k] *= g
			im[k] *= g
			if k > 0 && k < FrameSize/2 {
				j := FrameSize - k
				re[j] *= g
				im[j] *= g
			}
		}
	}
	f.haveP = true
}

func (f *FloatRef) spectrumPush(l, r int16) {
	mono := (float64(l) + float64(r)) * 0.5 / 32768
	f.ring[f.pos] = mono
	f.pos++
	if f.pos == SpecFrameSize {
		f.pos = 0
	}
	if f.count < SpecFrameSize {
		f.count++
	}
	f.tick++
	if f.tick < SpecPeriod {
		return
	}
	f.tick = 0
	if f.ctrl&CtrlSpectrum == 0 {
		return
	}
	for i := range SpecFrameSize {
		idx := f.pos + i
		if idx >= SpecFrameSize {
			idx -= SpecFrameSize
		}
		f.re[i] = f.ring[idx] * fHann1024[i]
		f.im[i] = 0
	}
	fftFloat(f.re, f.im, false)
	for k := range SpecBins {
		mag := math.Hypot(f.re[k], f.im[k]) / float64(SpecFrameSize/2) * 65535
		if mag < 0 {
			mag = 0
		}
		if mag > 65535 {
			mag = 65535
		}
		f.bins[k] = uint16(math.Round(mag))
	}
	f.seq++
}
