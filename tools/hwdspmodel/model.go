package hwdspmodel

// Frame is one stereo PCM frame; the hardware packs it as
// tdata[15:0] = L (S16), tdata[31:16] = R (S16).
type Frame struct {
	L, R int16
}

// Pack returns the 32-bit AXI4-Stream beat for a stereo frame.
func Pack(f Frame) uint32 {
	return uint32(uint16(f.L)) | uint32(uint16(f.R))<<16
}

// Unpack decodes a 32-bit AXI4-Stream beat into a stereo frame.
func Unpack(v uint32) Frame {
	return Frame{L: int16(v), R: int16(v >> 16)}
}

// CTRL bits (offset 0x0008).
const (
	CtrlEnable     uint32 = 1 << 0
	CtrlVocal      uint32 = 1 << 1
	CtrlDenoise    uint32 = 1 << 2
	CtrlSpectrum   uint32 = 1 << 3
	CtrlBiquad     uint32 = 1 << 4
	CtrlNoiseLearn uint32 = 1 << 5
	CtrlASRTap     uint32 = 1 << 6
	CtrlSoftReset  uint32 = 1 << 7

	ctrlConfigMask uint32 = CtrlEnable | CtrlVocal | CtrlDenoise | CtrlSpectrum | CtrlBiquad | CtrlASRTap
)

// STATUS bits (offset 0x000C).
const (
	StatusStreamActive  uint32 = 1 << 0
	StatusNoiseReady    uint32 = 1 << 1
	StatusNoiseLearning uint32 = 1 << 2
	StatusError         uint32 = 1 << 3
	StatusInputReady    uint32 = 1 << 4
	StatusASRTapReady   uint32 = 1 << 5
)

// Register constants (AXI4-Lite base 0x40010000).
const (
	RegID          = 0x0000
	RegVersion     = 0x0004
	RegCtrl        = 0x0008
	RegStatus      = 0x000C
	RegStrength    = 0x0010
	RegBlockFrames = 0x0014
	RegLearnProg   = 0x0018
	RegSpectrumSeq = 0x001C
	RegBiquadCoef  = 0x0020
	RegCapability  = 0x0098
	RegSpectrum    = 0x3000

	HWID           uint32 = 0x48574453 // "HWDS"
	HWVersion      uint32 = 0x00010000
	DefaultBlock   uint32 = 240
	StrengthQ15Max uint32 = 32768
)

// Model emulates streaming state, config registers and the fixed-point DSP
// pipeline of audio_dsp_top. Only one ASR tap context is defined (optional in
// RTL, not implemented by this reference: Capabilities() == 0).
type Model struct {
	ctrl         uint32
	strength     uint32
	blockFrames  uint32
	stages       Stages
	capabilities uint32

	inL, inR      []int32 // STFT input buffer, 384..511 samples of Q2.21
	olaL, olaR    [FrameSize]int32
	lRe, lIm      [FrameSize]int32
	rRe, rIm      [FrameSize]int32
	frameIdx      int // STFT frames processed since last reset
	vocal         vocalState
	denoise       denoiseState
	bq            biquadState
	spectrum      spectrumState
	learnProgress uint32
	errSticky     bool
}

// NewModel creates a model with reset register values (CTRL=0, strength=0,
// BLOCK_FRAMES=240, identity biquad coefficients).
func NewModel() *Model {
	m := &Model{
		blockFrames: DefaultBlock,
		stages:      IdentityStages(),
	}
	m.resetStream()
	return m
}

// Capabilities reports CAPABILITIES (0: optional ASR tap not implemented).
func (m *Model) Capabilities() uint32 { return m.capabilities }

// Ctrl returns the stored CTRL config bits (soft reset and noise learn bits
// cleared).
func (m *Model) Ctrl() uint32 { return m.ctrl }

// DenoiseStrength returns DENOISE_STRENGTH.
func (m *Model) DenoiseStrength() uint32 { return m.strength }

// BlockFrames returns BLOCK_FRAMES.
func (m *Model) BlockFrames() uint32 { return m.blockFrames }

// Stages returns a copy of the biquad coefficient set.
func (m *Model) Stages() Stages { return m.stages }

// NoiseReady reports whether a noise profile is installed.
func (m *Model) NoiseReady() bool { return m.denoise.ready }

// NoiseLearning reports whether noise learning is in progress.
func (m *Model) NoiseLearning() bool { return m.denoise.learning }

// NoiseLearnProgress returns NOISE_LEARN_PROGRESS: frames accumulated in the
// current or last learning session (0..375; 375 after completion, frozen on
// abort until the next start/soft reset).
func (m *Model) NoiseLearnProgress() uint32 { return m.learnProgress }

// SpectrumSeq returns SPECTRUM_SEQ.
func (m *Model) SpectrumSeq() uint32 { return m.spectrum.seq }

// SpectrumBins returns a copy of the last completed spectrum snapshot.
func (m *Model) SpectrumBins() [SpecBins]uint16 { return m.spectrum.bins }

// SetDenoiseStrength writes DENOISE_STRENGTH (clamped to 0..32768).
func (m *Model) SetDenoiseStrength(v uint32) {
	if v > StrengthQ15Max {
		v = StrengthQ15Max
	}
	m.strength = v
}

// SetBlockFrames writes BLOCK_FRAMES (clamped to 1..240, informational).
func (m *Model) SetBlockFrames(v uint32) {
	if v < 1 {
		v = 1
	}
	if v > DefaultBlock {
		v = DefaultBlock
	}
	m.blockFrames = v
}

// SetBiquadStages writes all 6 biquad stages; each field is masked to the
// signed 24-bit Q4.20 payload.
func (m *Model) SetBiquadStages(s Stages) {
	for i := range s {
		c := &s[i]
		c.B0 = maskCoef(c.B0)
		c.B1 = maskCoef(c.B1)
		c.B2 = maskCoef(c.B2)
		c.A1 = maskCoef(c.A1)
		c.A2 = maskCoef(c.A2)
	}
	m.stages = s
}

// SetBiquadStage writes one stage (0..5).
func (m *Model) SetBiquadStage(idx int, c Coefs) {
	c.B0 = maskCoef(c.B0)
	c.B1 = maskCoef(c.B1)
	c.B2 = maskCoef(c.B2)
	c.A1 = maskCoef(c.A1)
	c.A2 = maskCoef(c.A2)
	m.stages[idx] = c
}

// maskCoef keeps the low 28 bits and sign-extends them (Q5.23 payload).
func maskCoef(v int32) int32 {
	return int32(uint32(v)<<4) >> 4
}

// ReadStatus returns STATUS.
func (m *Model) ReadStatus() uint32 {
	var s uint32
	if m.ctrl&CtrlEnable != 0 {
		s |= StatusStreamActive | StatusInputReady
	}
	if m.denoise.ready {
		s |= StatusNoiseReady
	}
	if m.denoise.learning {
		s |= StatusNoiseLearning
	}
	if m.errSticky {
		s |= StatusError
	}
	// CTRL[6] / STATUS[5]: ASR tap not implemented by this reference model.
	return s
}

func (m *Model) resetStream() {
	m.inL = make([]int32, FrameSize-Hop, FrameSize+Hop)
	m.inR = make([]int32, FrameSize-Hop, FrameSize+Hop)
	m.olaL = [FrameSize]int32{}
	m.olaR = [FrameSize]int32{}
	m.frameIdx = 0
	m.vocal.reset()
	m.denoise.resetAll()
	m.bq.reset()
	m.spectrum.reset()
	m.errSticky = false
}

// SoftReset implements CTRL[7] W1P: clears streaming state, noise
// profile/learn state, smoothing, biquad state, spectrum, counters and sticky
// status. Keeps CTRL config bits [6:0] except bit5 (cleared), DENOISE_STRENGTH,
// BLOCK_FRAMES and BIQUAD_COEF. If CTRL[0] remains set, streaming restarts
// from the clean zero state on subsequent input.
func (m *Model) SoftReset() {
	m.resetStream()
	m.learnProgress = 0
	m.ctrl &^= CtrlNoiseLearn
}

// WriteCtrl emulates a write to CTRL (offset 0x0008).
//
//   - bit7 W1P: soft reset first; other bits in the same write are then applied.
//   - bit5 0->1: (re)start noise learning, clearing profile and progress.
//   - bit5 1->0: abort learning; profile cleared, progress frozen, ready=0.
//   - bit5 1->1: no change.
//   - bit6 (ASR tap) ignored: model reports CAPABILITIES[0] = 0.
func (m *Model) WriteCtrl(v uint32) {
	if v&CtrlSoftReset != 0 {
		m.SoftReset()
	}
	want := v & (ctrlConfigMask | CtrlNoiseLearn)
	want &^= CtrlASRTap // optional ASR tap not implemented by this reference
	oldLearn := m.ctrl&CtrlNoiseLearn != 0
	newLearn := want&CtrlNoiseLearn != 0
	if !oldLearn && newLearn {
		m.denoise.startLearning()
		m.learnProgress = 0
		m.ctrl = want
		return
	}
	if oldLearn && !newLearn {
		m.learnProgress = uint32(m.denoise.accumN)
		m.denoise.abortLearning()
		want &^= CtrlNoiseLearn
	}
	m.ctrl = want
}

// OutputFramesAvailable returns the number of output frames produced after N
// input frames since reset: 128 * max(0, floor(N/128) - 3).
func OutputFramesAvailable(n int) int {
	if n < FrameSize {
		return 0
	}
	return (n/Hop - (FrameSize/Hop - 1)) * Hop
}

// ProcessFrames consumes any number of input stereo frames and returns the
// output frames that became available (0..len(in)); output is delayed by 512
// frames at hop granularity (output hop c is produced once input up to frame
// 128*(c+4)+127 has been accepted). Results are bit-identical regardless of
// how input is chunked. When CTRL[0] (enable) is 0 no input is consumed and no
// output is produced.
func (m *Model) ProcessFrames(in []Frame) []Frame {
	if m.ctrl&CtrlEnable == 0 {
		return nil
	}
	out := make([]Frame, 0, len(in))
	for _, f := range in {
		m.inL = append(m.inL, int32(f.L)<<6)
		m.inR = append(m.inR, int32(f.R)<<6)
		for len(m.inL) >= FrameSize {
			out = m.processFrame(out)
			copy(m.inL, m.inL[Hop:])
			m.inL = m.inL[:len(m.inL)-Hop]
			copy(m.inR, m.inR[Hop:])
			m.inR = m.inR[:len(m.inR)-Hop]
		}
	}
	return out
}

// processFrame runs one complete STFT frame (analysis -> vocal -> denoise ->
// synthesis -> OLA) and appends up to 128 output frames.
func (m *Model) processFrame(out []Frame) []Frame {
	// Window + forward FFT for L and R.
	for i := range FrameSize {
		w := int64(hann512[i])
		m.lRe[i] = sat24(rshiftRound(int64(m.inL[i])*w, 15))
		m.lIm[i] = 0
		m.rRe[i] = sat24(rshiftRound(int64(m.inR[i])*w, 15))
		m.rIm[i] = 0
	}
	fftFixed(m.lRe[:], m.lIm[:], false)
	fftFixed(m.rRe[:], m.rIm[:], false)

	// Vocal extraction (if enabled).
	if m.ctrl&CtrlVocal != 0 {
		m.vocal.process(m.lRe[:], m.lIm[:], m.rRe[:], m.rIm[:])
	}

	// Noise learning has priority over denoise processing (matches the CPU
	// pipeline: if noiseLearn { accumulate } else if denoise { apply }).
	if m.denoise.learning {
		m.denoise.accumulateFrame(m.lRe[:], m.lIm[:], m.rRe[:], m.rIm[:])
		m.learnProgress = uint32(m.denoise.accumN)
		if m.denoise.accumN >= NoiseLearnFrames {
			m.denoise.finishLearning()
			m.ctrl &^= CtrlNoiseLearn
			m.learnProgress = NoiseLearnFrames
		}
	} else if m.ctrl&CtrlDenoise != 0 && m.denoise.ready {
		m.denoise.applyFrame(m.lRe[:], m.lIm[:], m.rRe[:], m.rIm[:], m.strength)
	}

	// Inverse FFT.
	fftFixed(m.lRe[:], m.lIm[:], true)
	fftFixed(m.rRe[:], m.rIm[:], true)

	// Window + overlap-add.
	for i := range FrameSize {
		w := int64(hann512[i])
		ywL := sat24(rshiftRound(int64(m.lRe[i])*w, 15))
		ywR := sat24(rshiftRound(int64(m.rRe[i])*w, 15))
		m.olaL[i] = sat26(int64(m.olaL[i]) + int64(ywL))
		m.olaR[i] = sat26(int64(m.olaR[i]) + int64(ywR))
	}

	m.frameIdx++
	// Frames 1..3 only prime the OLA discard; frame 4 onwards emits 128 frames.
	if m.frameIdx >= FrameSize/Hop {
		for j := range Hop {
			out = append(out, m.emit(m.olaL[j], m.olaR[j]))
		}
	}
	// Advance OLA window by one hop.
	copy(m.olaL[:], m.olaL[Hop:])
	clear(m.olaL[FrameSize-Hop:])
	copy(m.olaR[:], m.olaR[Hop:])
	clear(m.olaR[FrameSize-Hop:])
	return out
}

// emit converts one OLA sample (Q4.21) through the optional biquad and S16
// clamp, updates the spectrum analyzer and returns the output frame.
func (m *Model) emit(olaL, olaR int32) Frame {
	ol := rshiftRound(int64(olaL)*olaGainQ16, 16) // Q4.21 normalized output
	or := rshiftRound(int64(olaR)*olaGainQ16, 16)
	var sl, sr int16
	if m.ctrl&CtrlBiquad != 0 {
		ql := satI32(ol << 3) // Q4.21 -> Q8.24 (3 more fractional bits)
		qr := satI32(or << 3)
		yl, yr := m.bq.process(&m.stages, ql, qr)
		sl = clamp16(rshiftRound(int64(yl), 9)) // Q8.24 -> S16
		sr = clamp16(rshiftRound(int64(yr), 9))
	} else {
		sl = clamp16(rshiftRound(ol, 6))
		sr = clamp16(rshiftRound(or, 6))
	}
	if m.spectrum.push(sl, sr) && m.ctrl&CtrlSpectrum != 0 {
		m.spectrum.compute()
	}
	return Frame{L: sl, R: sr}
}
