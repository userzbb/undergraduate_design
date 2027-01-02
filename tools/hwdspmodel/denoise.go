package hwdspmodel

// denoiseState implements the stationary spectral-subtraction denoiser:
// 375-frame noise profile learning (per channel, bins 0..256), per-channel
// 0.6/0.4 power smoothing, gain = max(sqrt(1 - alpha*N/(P+eps)), 0.1).
type denoiseState struct {
	accum    [2][Bins]uint64 // UQ20.28 sums (RTL: 48-bit)
	accumN   int
	psd      [2][Bins]uint32 // UQ4.28
	ready    bool
	learning bool
	pow      [2][Bins]uint32 // UQ4.28 smoothed power
	haveP    bool
}

func (d *denoiseState) resetAll() {
	*d = denoiseState{}
}

func (d *denoiseState) resetSmoothing() {
	d.pow = [2][Bins]uint32{}
	d.haveP = false
}

// startLearning clears any profile and begins a new 375-frame accumulation.
func (d *denoiseState) startLearning() {
	d.accum = [2][Bins]uint64{}
	d.accumN = 0
	d.psd = [2][Bins]uint32{}
	d.ready = false
	d.learning = true
	d.resetSmoothing()
}

// abortLearning stops learning and discards the profile and accumulators.
func (d *denoiseState) abortLearning() {
	d.accum = [2][Bins]uint64{}
	d.accumN = 0
	d.psd = [2][Bins]uint32{}
	d.ready = false
	d.learning = false
	d.resetSmoothing()
}

// accumulateFrame adds one stereo frame's power spectrum to the accumulator.
func (d *denoiseState) accumulateFrame(lRe, lIm, rRe, rIm []int32) {
	for k := range Bins {
		d.accum[0][k] += uint64(powerQ28(lRe[k], lIm[k]))
		d.accum[1][k] += uint64(powerQ28(rRe[k], rIm[k]))
	}
	d.accumN++
}

// finishLearning averages the accumulated frames into the noise PSD and
// resets the smoothing state. Returns false if nothing was accumulated.
func (d *denoiseState) finishLearning() bool {
	if d.accumN == 0 {
		return false
	}
	for ch := range 2 {
		for k := range Bins {
			// round(accum / 375): (accum + 187) / 375
			d.psd[ch][k] = satU32U((d.accum[ch][k] + NoiseLearnFrames/2) / NoiseLearnFrames)
			d.accum[ch][k] = 0
		}
	}
	d.accumN = 0
	d.ready = true
	d.learning = false
	d.resetSmoothing()
	return true
}

// applyFrame applies the spectral-subtraction gain to a stereo STFT frame.
// strengthQ15 is alpha in 0..32768 (0..1.0).
func (d *denoiseState) applyFrame(lRe, lIm, rRe, rIm []int32, strengthQ15 uint32) {
	if strengthQ15 > strengthMax {
		strengthQ15 = strengthMax
	}
	for ch := range 2 {
		var re, im []int32
		if ch == 0 {
			re, im = lRe, lIm
		} else {
			re, im = rRe, rIm
		}
		for k := range Bins {
			p := powerQ28(re[k], im[k])
			if d.haveP {
				p = smoothPower(d.pow[ch][k], p)
			}
			d.pow[ch][k] = p
			g := int64(spectralGainQ16(p, d.psd[ch][k], strengthQ15))
			re[k] = sat24(rshiftRound(int64(re[k])*g, 16))
			im[k] = sat24(rshiftRound(int64(im[k])*g, 16))
			if k > 0 && k < FrameSize/2 {
				j := FrameSize - k
				re[j] = sat24(rshiftRound(int64(re[j])*g, 16))
				im[j] = sat24(rshiftRound(int64(im[j])*g, 16))
			}
		}
	}
	d.haveP = true
}
