package hwdspmodel

// spectrumState implements the 1024-point Hann spectrum analyzer over the
// final mono output mix ((L+R)/2), snapshotting 512 magnitudes (uint16)
// every SpecPeriod (2400) output frames (20 Hz at 48 kHz).
type spectrumState struct {
	ring  [SpecFrameSize]int32 // mono samples, Q2.21
	pos   int                  // next write index
	count int
	tick  int // output frames since last snapshot period boundary
	bins  [SpecBins]uint16
	seq   uint32
	re    [SpecFrameSize]int32
	im    [SpecFrameSize]int32
}

func (s *spectrumState) reset() {
	*s = spectrumState{}
}

// push adds one output frame's mono mix and reports whether a snapshot is due.
func (s *spectrumState) push(l, r int16) bool {
	mono := (int32(l) + int32(r)) << 5
	s.ring[s.pos] = mono
	s.pos++
	if s.pos == SpecFrameSize {
		s.pos = 0
	}
	if s.count < SpecFrameSize {
		s.count++
	}
	s.tick++
	if s.tick == SpecPeriod {
		s.tick = 0
		return true
	}
	return false
}

// compute runs the 1024-point fixed FFT over the last 1024 mono samples,
// fills bins and increments seq.
func (s *spectrumState) compute() {
	for i := range SpecFrameSize {
		idx := s.pos + i
		if idx >= SpecFrameSize {
			idx -= SpecFrameSize
		}
		s.re[i] = sat24(rshiftRound(int64(s.ring[idx])*int64(hann1024[i]), 15))
		s.im[i] = 0
	}
	fftFixed(s.re[:], s.im[:], false)
	for k := range SpecBins {
		sq := uint64(int64(s.re[k])*int64(s.re[k])) + uint64(int64(s.im[k])*int64(s.im[k]))
		h := isqrt(sq)
		mag := rshiftRoundU(h*131070, 21)
		if mag > 65535 {
			mag = 65535
		}
		s.bins[k] = uint16(mag)
	}
	s.seq++
}
