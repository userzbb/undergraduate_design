package hwdsp

import (
	"errors"
	"sync"
	"time"

	"github.com/userzbb/undergraduate_design/internal/protocol"
)

var (
	// ErrUnsupported is returned when memory-mapped hardware access is not
	// available on this platform (non-Linux builds).
	ErrUnsupported = errors.New("hwdsp: hardware access not supported on this platform")
	// ErrNotReady is returned when the audio_dsp ID/VERSION probe failed, the
	// device is faulted, or it has been closed.
	ErrNotReady = errors.New("hwdsp: audio_dsp not ready")
	// ErrNotActive is returned when streaming is attempted before
	// BeginSession.
	ErrNotActive = errors.New("hwdsp: session not active")
)

// Bus is a 32-bit little-endian register access backend.
type Bus interface {
	Read32(offset uint32) uint32
	Write32(offset uint32, value uint32)
}

// CoherentBuffer is a physically contiguous, cache-coherent DMA buffer that
// is mapped into the process address space.
type CoherentBuffer interface {
	Bytes() []byte // CPU mapping, len == Size(), non-cached coherent memory
	Phys() uint64  // physical (DMA) base address
	Size() int
	Close() error
}

// Backend is the hardware DSP interface used by internal/board. Tests use a
// fake implementation; *Device is the real /dev/mem + /dev/audio_dma one.
type Backend interface {
	// Reprobe re-reads ID/VERSION (clears a previous fault when it matches).
	Reprobe() bool
	Ready() bool
	ID() uint32
	Version() uint32
	Capabilities() uint32

	// BeginSession soft-resets streaming state and applies cfg.
	BeginSession(cfg protocol.Config) error
	// ApplyConfig updates CTRL/strength/biquad coefficients without resetting
	// streaming state.
	ApplyConfig(cfg protocol.Config) error
	// StartNoiseLearn sets CTRL[5]; hardware learns 375 frames then
	// auto-clears and raises STATUS[1].
	StartNoiseLearn() error
	// Status returns the raw STATUS register.
	Status() (uint32, error)
	// LearnProgress returns NOISE_LEARN_PROGRESS (0..375).
	LearnProgress() int
	// ReadSpectrum fills dst (len 512) when SPECTRUM_SEQ changed since the
	// last call; changed reports whether dst was updated.
	ReadSpectrum(dst []uint16) (seq uint32, changed bool, err error)
	// Process runs one 240-frame stereo chunk through DMA. in/out are
	// interleaved S16 L,R. Hardware applies its fixed 512-frame stream
	// latency, matching the Go STFT path.
	Process(in, out []int16) error
	Close() error
}

// Device implements Backend over an AXI4-Lite register bus for audio_dsp, an
// AXI DMA register bus and a coherent DMA buffer.
type Device struct {
	// mu serializes all register/DMA state changes. The board server already
	// serializes calls through its own mutex; Device keeps its own so a second
	// caller (telemetry, tests) cannot race the DMA stream.
	mu sync.Mutex

	regs Bus
	dma  Bus
	buf  CoherentBuffer

	closers []func() error

	timeout time.Duration
	now     func() time.Time
	sleep   func(time.Duration)

	id, version, caps uint32
	probed            bool
	faulted           bool
	closed            bool
	active            bool
	learning          bool
	ctrl              uint32
	pair              int

	// Stream framing: the core releases output frames in STFT hops that lag
	// the input by 384..511 frames; outFifo restores the fixed 512-frame
	// latency matching the Go STFT + latency-FIFO path.
	inFrames    int
	outProduced int
	outFifo     []int16

	lastSpectrumSeq uint32
	spectrumValid   bool
}

// NewDevice builds a Device over the given buses and coherent buffer. The
// ID/VERSION probe runs immediately.
func NewDevice(regs, dma Bus, buf CoherentBuffer) *Device {
	d := &Device{
		regs:    regs,
		dma:     dma,
		buf:     buf,
		timeout: 20 * time.Millisecond,
		now:     time.Now,
		sleep:   time.Sleep,
	}
	d.Reprobe()
	return d
}

// SetTimeout bounds the DMA done polling wait (default 20 ms).
func (d *Device) SetTimeout(t time.Duration) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if t > 0 {
		d.timeout = t
	}
}

// Reprobe reads ID/VERSION/CAPABILITIES. A matching ID/VERSION clears a
// previous fault so a new session can retry the hardware path.
func (d *Device) Reprobe() bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.reprobe()
}

func (d *Device) reprobe() bool {
	if d.regs == nil || d.closed {
		return false
	}
	d.id = d.regs.Read32(RegID)
	d.version = d.regs.Read32(RegVersion)
	d.caps = d.regs.Read32(RegCapabilities)
	d.probed = true
	if d.id == ExpectedID && d.version == ExpectedVersion {
		d.faulted = false
		return true
	}
	return false
}

// Ready reports whether the ID/VERSION probe matches and the device is not
// faulted or closed.
func (d *Device) Ready() bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ready()
}

func (d *Device) ready() bool {
	if d.closed || d.faulted || !d.probed {
		return false
	}
	return d.id == ExpectedID && d.version == ExpectedVersion
}

func (d *Device) ID() uint32 {
	if d == nil {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.id
}

func (d *Device) Version() uint32 {
	if d == nil {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.version
}

func (d *Device) Capabilities() uint32 {
	if d == nil {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.caps
}

func (d *Device) fault(err error) {
	d.faulted = true
	d.active = false
	d.learning = false
}

// BeginSession soft-resets streaming state (profiles/spectrum/status cleared,
// config registers kept), resets the DMA channels and applies cfg. The
// output stream is delayed by 512 frames like the Go STFT path: the core
// produces output hops once 512 input frames have been accepted, and the
// device prepends 512 zero frames to its output FIFO so every 240-frame input
// chunk returns exactly 240 output frames with out[f] = proc(in[f-512]).
func (d *Device) BeginSession(cfg protocol.Config) error {
	if d == nil {
		return ErrNotReady
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.ready() {
		return ErrNotReady
	}
	if d.buf == nil || len(d.buf.Bytes()) < 4*SlotSize {
		return errors.New("hwdsp: coherent DMA buffer too small")
	}
	// Soft reset: W1P bit7; follow with 0 so a level-style bit also clears.
	d.regs.Write32(RegCtrl, CtrlSoftReset)
	d.regs.Write32(RegCtrl, 0)
	d.learning = false
	d.ctrl = 0
	d.active = false
	d.spectrumValid = false
	d.lastSpectrumSeq = 0
	d.pair = 0
	d.inFrames = 0
	d.outProduced = 0
	if cap(d.outFifo) < (LatencyFrames+MaxOutputFrames)*2 {
		d.outFifo = make([]int16, 0, (LatencyFrames+MaxOutputFrames)*2)
	} else {
		d.outFifo = d.outFifo[:0]
	}
	for range LatencyFrames {
		d.outFifo = append(d.outFifo, 0, 0)
	}
	if err := d.resetDMA(); err != nil {
		d.fault(err)
		return err
	}
	if err := d.writeConfig(cfg); err != nil {
		d.fault(err)
		return err
	}
	d.active = true
	return nil
}

// ApplyConfig writes DENOISE_STRENGTH, BLOCK_FRAMES, BIQUAD_COEF and CTRL
// without resetting streaming state.
func (d *Device) ApplyConfig(cfg protocol.Config) error {
	if d == nil {
		return ErrNotReady
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.ready() {
		return ErrNotReady
	}
	if err := d.writeConfig(cfg); err != nil {
		d.fault(err)
		return err
	}
	return nil
}

// StartNoiseLearn sets CTRL[5]. The hardware learns 375 frames then clears
// the bit and raises STATUS[1] (noise_ready).
func (d *Device) StartNoiseLearn() error {
	if d == nil {
		return ErrNotReady
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.ready() {
		return ErrNotReady
	}
	d.learning = true
	d.ctrl |= CtrlNoiseLearn
	d.regs.Write32(RegCtrl, d.ctrl)
	return nil
}

// Status reads STATUS and updates the internal noise-learning latch.
func (d *Device) Status() (uint32, error) {
	if d == nil {
		return 0, ErrNotReady
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.ready() {
		return 0, ErrNotReady
	}
	st := d.regs.Read32(RegStatus)
	if d.learning && (st&StatusNoiseReady != 0 || st&StatusNoiseLearning == 0) {
		d.learning = false
	}
	return st, nil
}

// LearnProgress returns NOISE_LEARN_PROGRESS clamped to 0..375.
func (d *Device) LearnProgress() int {
	if d == nil {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.regs == nil {
		return 0
	}
	n := int(d.regs.Read32(RegNoiseLearnProgress))
	if n < 0 {
		n = 0
	}
	if n > NoiseFrames {
		n = NoiseFrames
	}
	return n
}

// ReadSpectrum polls SPECTRUM_SEQ and reads the 512 magnitude bins from
// 0x3000 only when the sequence advanced. The 512-word read is accepted only
// when SPECTRUM_SEQ is unchanged before and after it (contract §6.4); a
// snapshot swap during the read restarts it with the new sequence so a torn
// snapshot is never returned.
func (d *Device) ReadSpectrum(dst []uint16) (uint32, bool, error) {
	if d == nil {
		return 0, false, ErrNotReady
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.ready() {
		return 0, false, ErrNotReady
	}
	if len(dst) != SpectrumBins {
		return 0, false, errors.New("hwdsp: spectrum dst must have 512 bins")
	}
	seq := d.regs.Read32(RegSpectrumSeq)
	if d.spectrumValid && seq == d.lastSpectrumSeq {
		return seq, false, nil
	}
	const maxAttempts = 4
	for range maxAttempts {
		for i := range SpectrumBins {
			v := d.regs.Read32(RegSpectrum + uint32(i*4))
			if v > 0xFFFF {
				v = 0xFFFF
			}
			dst[i] = uint16(v)
		}
		after := d.regs.Read32(RegSpectrumSeq)
		if after == seq {
			d.lastSpectrumSeq = seq
			d.spectrumValid = true
			return seq, true, nil
		}
		seq = after
	}
	return 0, false, errors.New("hwdsp: spectrum snapshot kept changing during read")
}

// Process transfers one 240-frame input chunk and returns 240 output frames.
// The core emits 128-frame hops that lag the input: chunks 0 and 1 produce no
// output (MM2S-only), later chunks arm S2MM with the exact number of released
// frames (128 or 256) computed from OutputFramesAvailable. The released frames
// are appended behind a 512-frame zero FIFO so the caller always gets 240
// frames with the same latency as the Go STFT path.
func (d *Device) Process(in, out []int16) error {
	if d == nil {
		return ErrNotReady
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.ready() {
		return ErrNotReady
	}
	if !d.active {
		return ErrNotActive
	}
	if len(in) != ChunkSamples || len(out) != ChunkSamples {
		return errors.New("hwdsp: chunk must be 240 stereo frames")
	}
	nextIn := d.inFrames + ChunkFrames
	avail := OutputFramesAvailable(nextIn)
	newFrames := avail - d.outProduced
	if newFrames < 0 || newFrames > MaxOutputFrames || newFrames%Hop != 0 {
		err := errors.New("hwdsp: internal output framing mismatch")
		d.fault(err)
		return err
	}

	pair := d.pair
	inSlot := pair * 2
	outSlot := inSlot + 1
	mem := d.buf.Bytes()
	inOff := inSlot * SlotSize
	outOff := outSlot * SlotSize
	for i, v := range in {
		mem[inOff+2*i] = byte(uint16(v))
		mem[inOff+2*i+1] = byte(uint16(v) >> 8)
	}
	if err := d.transfer(inSlot, outSlot, ChunkBytes, uint32(newFrames*4)); err != nil {
		d.fault(err)
		return err
	}
	st := d.regs.Read32(RegStatus)
	if st&StatusError != 0 {
		err := errors.New("hwdsp: audio_dsp overflow/error status stuck")
		d.fault(err)
		return err
	}
	for i := range newFrames * 2 {
		d.outFifo = append(d.outFifo, int16(uint16(mem[outOff+2*i])|uint16(mem[outOff+2*i+1])<<8))
	}
	d.inFrames = nextIn
	d.outProduced = avail

	if len(d.outFifo) < ChunkSamples {
		err := errors.New("hwdsp: output latency FIFO underrun")
		d.fault(err)
		return err
	}
	copy(out, d.outFifo[:ChunkSamples])
	remain := len(d.outFifo) - ChunkSamples
	copy(d.outFifo, d.outFifo[ChunkSamples:])
	d.outFifo = d.outFifo[:remain]
	d.pair = 1 - d.pair
	return nil
}

// writeConfig maps protocol.Config onto the hardware registers.
func (d *Device) writeConfig(cfg protocol.Config) error {
	d.regs.Write32(RegDenoiseStrength, DenoiseStrengthQ15(cfg.DenoiseStrength))
	d.regs.Write32(RegBlockFrames, ChunkFrames)

	stage := 0
	for _, st := range cfg.Stages {
		if !st.Enabled {
			continue
		}
		if stage >= MaxStages {
			break
		}
		c := biquadCoeffs(st)
		base := RegBiquadCoef + uint32(stage*CoefsPerStage*4)
		coefs := [CoefsPerStage]float64{c[0], c[1], c[2], c[3], c[4]}
		for i, v := range coefs {
			d.regs.Write32(base+uint32(i*4), uint32(FloatToCoef(v)))
		}
		stage++
	}
	// Unused stages are unity passthrough.
	for s := stage; s < MaxStages; s++ {
		base := RegBiquadCoef + uint32(s*CoefsPerStage*4)
		d.regs.Write32(base, uint32(FloatToCoef(1)))
		for i := 1; i < CoefsPerStage; i++ {
			d.regs.Write32(base+uint32(i*4), 0)
		}
	}

	ctrl := CtrlEnable | CtrlSpectrum
	if cfg.VocalEnabled {
		ctrl |= CtrlVocal
	}
	if cfg.DenoiseEnabled {
		ctrl |= CtrlDenoise
	}
	if stage > 0 {
		ctrl |= CtrlBiquad
	}
	if cfg.NoiseLearn || d.learning {
		ctrl |= CtrlNoiseLearn
	}
	// ASR tap hardware context (CTRL[6]) is optional per contract; the
	// daemon keeps the CPU vocal ASR path and never requests it here.
	d.ctrl = ctrl
	d.regs.Write32(RegCtrl, ctrl)
	return nil
}

// resetDMA soft-resets both AXI DMA channels and enables run/stop with
// interrupts masked (polling mode).
func (d *Device) resetDMA() error {
	if d.dma == nil {
		return errors.New("hwdsp: AXI DMA bus not mapped")
	}
	for _, ch := range []uint32{dmaMM2SBase, dmaS2MMBase} {
		d.dma.Write32(ch+dmaRegCR, dmaCRReset)
	}
	deadline := d.now().Add(d.timeout)
	for {
		mm := d.dma.Read32(dmaMM2SBase + dmaRegSR)
		sm := d.dma.Read32(dmaS2MMBase + dmaRegSR)
		if mm&dmaSRHalted != 0 && sm&dmaSRHalted != 0 {
			break
		}
		if !d.now().Before(deadline) {
			return errors.New("hwdsp: AXI DMA reset timeout")
		}
		d.sleep(50 * time.Microsecond)
	}
	for _, ch := range []uint32{dmaMM2SBase, dmaS2MMBase} {
		d.dma.Write32(ch+dmaRegCR, dmaCRRunStop)
		// Clear sticky status (IOC/ERR are write-1-to-clear).
		d.dma.Write32(ch+dmaRegSR, dmaSRIOC|dmaSRErrIOC|dmaSRError)
	}
	return nil
}

// transfer runs one simple-mode MM2S transfer of inLen bytes, plus an S2MM
// transfer of outLen bytes when outLen > 0, and waits for the channel(s) to
// report IOC with a bounded timeout. S2MM is armed before MM2S starts so no
// output beat is lost.
func (d *Device) transfer(srcSlot, dstSlot int, inLen, outLen uint32) error {
	if inLen == 0 || inLen%4 != 0 {
		return errors.New("hwdsp: DMA length must be a non-zero multiple of 4")
	}
	if outLen%4 != 0 {
		return errors.New("hwdsp: DMA output length must be a multiple of 4")
	}
	if srcSlot*SlotSize+int(inLen) > len(d.buf.Bytes()) ||
		(outLen > 0 && dstSlot*SlotSize+int(outLen) > len(d.buf.Bytes())) {
		return errors.New("hwdsp: DMA slot out of coherent buffer")
	}
	srcPhys := d.buf.Phys() + uint64(srcSlot*SlotSize)
	dstPhys := d.buf.Phys() + uint64(dstSlot*SlotSize)
	if srcPhys > 0xFFFFFFFF || dstPhys > 0xFFFFFFFF {
		return errors.New("hwdsp: DMA address exceeds 32-bit AXI address space")
	}
	mmSR := dmaMM2SBase + dmaRegSR
	s2SR := dmaS2MMBase + dmaRegSR
	d.dma.Write32(mmSR, dmaSRIOC|dmaSRErrIOC|dmaSRError)
	d.dma.Write32(s2SR, dmaSRIOC|dmaSRErrIOC|dmaSRError)

	if outLen > 0 {
		d.dma.Write32(dmaS2MMBase+dmaRegAddr, uint32(dstPhys))
		d.dma.Write32(dmaS2MMBase+dmaRegAddrHi, uint32(dstPhys>>32))
		d.dma.Write32(dmaS2MMBase+dmaRegLength, outLen)
	}
	d.dma.Write32(dmaMM2SBase+dmaRegAddr, uint32(srcPhys))
	d.dma.Write32(dmaMM2SBase+dmaRegAddrHi, uint32(srcPhys>>32))
	d.dma.Write32(dmaMM2SBase+dmaRegLength, inLen)

	deadline := d.now().Add(d.timeout)
	for {
		mm := d.dma.Read32(mmSR)
		sm := d.dma.Read32(s2SR)
		if mm&(dmaSRError|dmaSRErrIOC) != 0 || sm&(dmaSRError|dmaSRErrIOC) != 0 {
			return errors.New("hwdsp: AXI DMA transfer error")
		}
		mmDone := mm&dmaSRIOC != 0
		s2Done := outLen == 0 || sm&dmaSRIOC != 0
		if mmDone && s2Done {
			break
		}
		if !d.now().Before(deadline) {
			return errors.New("hwdsp: AXI DMA done timeout")
		}
		d.sleep(50 * time.Microsecond)
	}
	d.dma.Write32(mmSR, dmaSRIOC)
	d.dma.Write32(s2SR, dmaSRIOC)
	return nil
}

// Close releases the coherent buffer and register windows.
func (d *Device) Close() error {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil
	}
	d.closed = true
	d.active = false
	var firstErr error
	if d.buf != nil {
		if err := d.buf.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for _, c := range d.closers {
		if err := c(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	d.closers = nil
	return firstErr
}

// DenoiseStrengthQ15 maps protocol strength 0..100 onto unsigned Q15
// 0..32768 (0.0..1.0), saturating.
func DenoiseStrengthQ15(strength uint8) uint32 {
	if strength > 100 {
		strength = 100
	}
	return (uint32(strength)*32768 + 50) / 100
}

// FloatToCoef converts a normalized biquad coefficient to the signed 32-bit
// register representation: signed 28-bit Q5.23 payload sign-extended into
// 32 bits (1.0 = 1<<23, range +-16), matching the hw-dsp fixed-point model.
func FloatToCoef(v float64) int32 {
	scale := float64(int64(1) << CoefFracBits)
	x := v * scale
	if x >= float64(CoefSatMax) {
		return CoefSatMax
	}
	if x <= float64(CoefSatMin) {
		return CoefSatMin
	}
	if x >= 0 {
		return int32(x + 0.5)
	}
	return int32(x - 0.5)
}
