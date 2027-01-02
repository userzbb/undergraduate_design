package hwdspmodel

// vocalState holds the temporal mask smoothing state (per bin, UQ1.16).
type vocalState struct {
	prev [Bins]uint32
}

func (v *vocalState) reset() {
	v.prev = [Bins]uint32{}
}

// process modifies a stereo STFT frame in place (matches
// internal/dsp.VocalExtractor on branch dsp-vocal-extraction):
//
//	M=(L+R)/2, S=(L-R)/2
//	raw    = clamp((|M|^2-|S|^2)/(|M|^2+|S|^2), 0, 1)
//	target = max(raw, floor[k]) * lowCutWeight[k]
//	         floor[k]  = 0.70 * band(k), band smoothstep up 100-200 Hz,
//	                     = 1 in 200..4000 Hz, smoothstep down 4000-4800 Hz
//	         weight[k] = smoothstep((f-70)/(180-70))
//	sm     = 0.6*prev + 0.4*target
//	out    = M * sm, duplicated to L and R; conjugate mirror written
func (v *vocalState) process(lRe, lIm, rRe, rIm []int32) {
	for k := range Bins {
		lr, li, rr, ri := lRe[k], lIm[k], rRe[k], rIm[k]
		mr := sat24(rshiftRound(int64(lr)+int64(rr), 1))
		mi := sat24(rshiftRound(int64(li)+int64(ri), 1))
		sr := sat24(rshiftRound(int64(lr)-int64(rr), 1))
		si := sat24(rshiftRound(int64(li)-int64(ri), 1))
		pm := powerQ28(mr, mi)
		ps := powerQ28(sr, si)
		target := vocalMaskQ16(pm, ps, k)
		sm := smoothMask(v.prev[k], target)
		v.prev[k] = sm
		or := sat24(rshiftRound(int64(mr)*int64(sm), 16))
		oi := sat24(rshiftRound(int64(mi)*int64(sm), 16))
		lRe[k], lIm[k] = or, oi
		rRe[k], rIm[k] = or, oi
	}
	for k := 1; k < FrameSize/2; k++ {
		j := FrameSize - k
		or, oi := lRe[k], lIm[k]
		nOi := sat24(-int64(oi))
		lRe[j], lIm[j] = or, nOi
		rRe[j], rIm[j] = or, nOi
	}
}
