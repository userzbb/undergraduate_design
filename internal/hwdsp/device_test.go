package hwdsp

import (
	"encoding/binary"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/userzbb/undergraduate_design/internal/protocol"
)

// fakeCoherent is an in-memory coherent DMA buffer at a fixed physical base.
type fakeCoherent struct {
	mem  []byte
	phys uint64
}

func newFakeCoherent(size int, phys uint64) *fakeCoherent {
	return &fakeCoherent{mem: make([]byte, size), phys: phys}
}

func (c *fakeCoherent) Bytes() []byte { return c.mem }
func (c *fakeCoherent) Phys() uint64  { return c.phys }
func (c *fakeCoherent) Size() int     { return len(c.mem) }
func (c *fakeCoherent) Close() error  { return nil }

// fakeDSP emulates the audio_dsp_top AXI4-Lite registers and the streaming
// core behaviour of the hw-dsp fixed-point model: output frames are released
// in 128-frame STFT hops after 512 input frames (OutputFramesAvailable), noise
// learning accumulates one frame per STFT frame (every 128 inputs) up to 375,
// and the spectrum updates every 2400 output frames (20 Hz).
type fakeDSP struct {
	mu sync.Mutex

	id, version, caps uint32

	ctrl        uint32
	strength    uint32
	blockFrames uint32
	coefs       [MaxStages * CoefsPerStage]uint32
	statusErr   bool

	learning   bool
	learnCount int
	noiseReady bool

	seq      uint32
	spectrum [SpectrumBins]uint32

	// Streaming state (bypass identity transform).
	inputFrames   int
	hopProcessed  int
	outProduced   int
	spectrumCount int
	inQueue       []uint32
}

func newFakeDSP() *fakeDSP {
	return &fakeDSP{
		id:          ExpectedID,
		version:     ExpectedVersion,
		caps:        0, // no optional ASR-tap context (matches the reference model)
		blockFrames: ChunkFrames,
	}
}

func (d *fakeDSP) resetStreamLocked() {
	d.ctrl = 0
	d.inputFrames = 0
	d.hopProcessed = 0
	d.outProduced = 0
	d.spectrumCount = 0
	d.inQueue = d.inQueue[:0]
	d.learning = false
	d.learnCount = 0
	d.noiseReady = false
	d.seq = 0
	d.spectrum = [SpectrumBins]uint32{}
	d.statusErr = false
}

func (d *fakeDSP) Read32(off uint32) uint32 {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch off {
	case RegID:
		return d.id
	case RegVersion:
		return d.version
	case RegCtrl:
		return d.ctrl
	case RegStatus:
		var st uint32
		if d.ctrl&CtrlEnable != 0 {
			st |= StatusStreamActive
		}
		if d.noiseReady {
			st |= StatusNoiseReady
		}
		if d.learning {
			st |= StatusNoiseLearning
		}
		if d.statusErr {
			st |= StatusError
		}
		st |= StatusInputReady
		return st
	case RegDenoiseStrength:
		return d.strength
	case RegBlockFrames:
		return d.blockFrames
	case RegNoiseLearnProgress:
		return uint32(d.learnCount)
	case RegSpectrumSeq:
		return d.seq
	case RegCapabilities:
		return d.caps
	}
	if off >= RegBiquadCoef && off < RegBiquadCoef+MaxStages*CoefsPerStage*4 && off%4 == 0 {
		return d.coefs[(off-RegBiquadCoef)/4]
	}
	if off >= RegSpectrum && off < RegSpectrum+SpectrumBins*4 && off%4 == 0 {
		return d.spectrum[(off-RegSpectrum)/4]
	}
	return 0
}

func (d *fakeDSP) Write32(off uint32, v uint32) {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch off {
	case RegCtrl:
		if v&CtrlSoftReset != 0 {
			// Clears streaming state/profiles/spectrum/status, keeps config.
			d.resetStreamLocked()
			// A W1P soft reset with config bits also reapplies them; our
			// Device writes reset then 0 then config, so just clear here.
			d.ctrl = v &^ CtrlSoftReset
			return
		}
		oldLearn := d.learning
		newLearn := v&CtrlNoiseLearn != 0
		d.ctrl = v
		if !oldLearn && newLearn {
			d.learning = true
			d.learnCount = 0
			d.noiseReady = false
		} else if oldLearn && !newLearn {
			// bit5 1->0 aborts learning and clears the profile.
			d.learning = false
			d.noiseReady = false
			d.learnCount = 0
		}
	case RegDenoiseStrength:
		d.strength = v
	case RegBlockFrames:
		d.blockFrames = v
	}
	if off >= RegBiquadCoef && off < RegBiquadCoef+MaxStages*CoefsPerStage*4 && off%4 == 0 {
		d.coefs[(off-RegBiquadCoef)/4] = v
	}
}

// transfer consumes the frames at src and fills dst with exactly the output
// frames the streaming core has released (bypass identity transform). outN is
// the S2MM length in frames (0 for an MM2S-only transfer). It returns false
// when the expected output count does not match the core (DMA/stream error).
func (d *fakeDSP) transfer(mem []byte, src, dst, inBytes, outBytes int) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := inBytes / 4
	for i := range n {
		d.inQueue = append(d.inQueue, binary.LittleEndian.Uint32(mem[src+4*i:]))
	}
	d.inputFrames += n

	// One STFT frame per 128 input frames; learning accumulates per frame.
	hops := d.inputFrames / Hop
	for range hops - d.hopProcessed {
		if d.learning {
			d.learnCount++
			if d.learnCount >= NoiseFrames {
				d.learnCount = NoiseFrames
				d.learning = false
				d.noiseReady = true
				d.ctrl &^= CtrlNoiseLearn
			}
		}
	}
	d.hopProcessed = hops

	avail := OutputFramesAvailable(d.inputFrames)
	wantOut := avail - d.outProduced
	if wantOut < 0 {
		wantOut = 0
	}
	outN := outBytes / 4
	if outBytes == 0 && wantOut == 0 {
		// MM2S-only block (nothing released yet).
		d.outProduced = avail
		return true
	}
	if outN != wantOut {
		return false
	}
	for i := range outN {
		binary.LittleEndian.PutUint32(mem[dst+4*i:], d.inQueue[d.outProduced+i])
	}
	d.outProduced = avail
	for range outN {
		d.spectrumCount++
		if d.spectrumCount%2400 == 0 && d.ctrl&CtrlSpectrum != 0 {
			d.seq++
			for k := range d.spectrum {
				d.spectrum[k] = d.seq*1000 + uint32(k)
			}
		}
	}
	return true
}

// fakeDMA emulates the Xilinx AXI DMA simple-mode registers and copies
// between coherent slots through fakeDSP.
type fakeDMA struct {
	dsp      *fakeDSP
	coherent *fakeCoherent

	mmSR, s2SR uint32
	mmAddr     uint64
	s2Addr     uint64
	mmLen      uint32
	s2Len      uint32

	stalled   bool
	errorBeat bool
	transfers int
}

func (d *fakeDMA) Read32(off uint32) uint32 {
	switch off {
	case dmaMM2SBase + dmaRegSR:
		return d.mmSR
	case dmaS2MMBase + dmaRegSR:
		return d.s2SR
	case dmaMM2SBase + dmaRegCR, dmaS2MMBase + dmaRegCR:
		return dmaCRRunStop
	case dmaMM2SBase + dmaRegLength:
		return d.mmLen
	case dmaS2MMBase + dmaRegLength:
		return d.s2Len
	}
	return 0
}

func (d *fakeDMA) Write32(off uint32, v uint32) {
	switch off {
	case dmaMM2SBase + dmaRegCR:
		if v&dmaCRReset != 0 {
			d.mmSR = dmaSRHalted
			d.mmLen = 0
		} else if v&dmaCRRunStop != 0 {
			d.mmSR &^= dmaSRHalted
		}
	case dmaS2MMBase + dmaRegCR:
		if v&dmaCRReset != 0 {
			d.s2SR = dmaSRHalted
			d.s2Len = 0
		} else if v&dmaCRRunStop != 0 {
			d.s2SR &^= dmaSRHalted
		}
	case dmaMM2SBase + dmaRegSR:
		d.mmSR &^= v
	case dmaS2MMBase + dmaRegSR:
		d.s2SR &^= v
	case dmaMM2SBase + dmaRegAddr:
		d.mmAddr = uint64(v)
	case dmaMM2SBase + dmaRegAddrHi:
		d.mmAddr = d.mmAddr&0xFFFFFFFF | uint64(v)<<32
	case dmaS2MMBase + dmaRegAddr:
		d.s2Addr = uint64(v)
	case dmaS2MMBase + dmaRegAddrHi:
		d.s2Addr = d.s2Addr&0xFFFFFFFF | uint64(v)<<32
	case dmaMM2SBase + dmaRegLength:
		d.mmLen = v
		d.run()
	case dmaS2MMBase + dmaRegLength:
		d.s2Len = v
	}
}

// run executes when MM2S length is written (S2MM, when used, was armed
// before). The fake has no separate clock, so the transfer completes as soon
// as both sides are programmed.
func (d *fakeDMA) run() {
	inLen := int(d.mmLen)
	outLen := int(d.s2Len)
	d.mmLen, d.s2Len = 0, 0
	if inLen <= 0 || inLen%4 != 0 || outLen%4 != 0 {
		d.mmSR |= dmaSRError
		d.s2SR |= dmaSRError
		return
	}
	rel := func(addr uint64) int { return int(addr - d.coherent.phys) }
	src := rel(d.mmAddr)
	dst := rel(d.s2Addr)
	if src < 0 || src+inLen > len(d.coherent.mem) {
		d.mmSR |= dmaSRError
		d.s2SR |= dmaSRError
		return
	}
	if outLen > 0 && (dst < 0 || dst+outLen > len(d.coherent.mem)) {
		d.mmSR |= dmaSRError
		d.s2SR |= dmaSRError
		return
	}
	if !d.dsp.transfer(d.coherent.mem, src, dst, inLen, outLen) {
		d.mmSR |= dmaSRError
		d.s2SR |= dmaSRError
		return
	}
	d.transfers++
	if d.stalled {
		return
	}
	if d.errorBeat {
		d.mmSR |= dmaSRError
		d.s2SR |= dmaSRError
		return
	}
	d.mmSR |= dmaSRIOC
	if outLen > 0 {
		d.s2SR |= dmaSRIOC
	}
}

type hwHarness struct {
	dsp *fakeDSP
	dma *fakeDMA
	buf *fakeCoherent
	dev *Device
}

func newHWHarness(t *testing.T) *hwHarness {
	t.Helper()
	dsp := newFakeDSP()
	buf := newFakeCoherent(16*SlotSize, 0x1F000000)
	dma := &fakeDMA{dsp: dsp, coherent: buf}
	dev := NewDevice(dsp, dma, buf)
	if !dev.Ready() {
		t.Fatalf("fresh device not ready: id=0x%08x version=0x%08x", dev.ID(), dev.Version())
	}
	return &hwHarness{dsp: dsp, dma: dma, buf: buf, dev: dev}
}

func TestOutputFramesAvailable(t *testing.T) {
	cases := []struct{ n, want int }{
		{0, 0}, {127, 0}, {240, 0}, {384, 0}, {511, 0},
		{512, 128}, {640, 256}, {720, 256}, {960, 512},
		{1920, 1536}, {2160, 1664}, {48000, 47616},
	}
	for _, tc := range cases {
		if got := OutputFramesAvailable(tc.n); got != tc.want {
			t.Errorf("OutputFramesAvailable(%d) = %d, want %d", tc.n, got, tc.want)
		}
	}
}

func TestProbeIDVersion(t *testing.T) {
	dsp := newFakeDSP()
	buf := newFakeCoherent(16*SlotSize, 0x1000)
	dma := &fakeDMA{dsp: dsp, coherent: buf}
	dev := NewDevice(dsp, dma, buf)
	if !dev.Ready() || dev.ID() != ExpectedID || dev.Version() != ExpectedVersion {
		t.Fatalf("probe ok failed: ready=%v id=0x%08x ver=0x%08x", dev.Ready(), dev.ID(), dev.Version())
	}
	if dev.Capabilities() != 0 {
		t.Fatalf("caps = 0x%x, want 0 (no ASR tap context)", dev.Capabilities())
	}
	// ID mismatch -> not ready, BeginSession fails.
	dsp.id = 0xDEADBEEF
	dev2 := NewDevice(dsp, dma, buf)
	if dev2.Ready() {
		t.Fatal("ID mismatch reported ready")
	}
	if err := dev2.BeginSession(protocol.DefaultConfig()); !errors.Is(err, ErrNotReady) {
		t.Fatalf("BeginSession err = %v, want ErrNotReady", err)
	}
	// Version mismatch -> not ready.
	dsp.id = ExpectedID
	dsp.version = 0x00020000
	dev3 := NewDevice(dsp, dma, buf)
	if dev3.Ready() {
		t.Fatal("VERSION mismatch reported ready")
	}
	// Reprobe recovers once registers match again.
	dsp.version = ExpectedVersion
	if !dev3.Reprobe() || !dev3.Ready() {
		t.Fatal("Reprobe did not recover after registers match")
	}
}

func TestConfigMapping(t *testing.T) {
	h := newHWHarness(t)
	cfg := protocol.Config{
		Version:         protocol.ConfigVersion,
		VocalEnabled:    true,
		DenoiseEnabled:  true,
		DenoiseStrength: 60,
		Stages: []protocol.Stage{
			{Enabled: false, Type: protocol.StageLowpass, FcHz: 1000, Q: 0.707},
			{Enabled: true, Type: protocol.StageLowpass, FcHz: 1000, Q: 0.707},
			{Enabled: true, Type: protocol.StageHighpass, FcHz: 150, Q: 0.707},
		},
	}
	if err := h.dev.BeginSession(cfg); err != nil {
		t.Fatal(err)
	}
	wantCtrl := CtrlEnable | CtrlSpectrum | CtrlVocal | CtrlDenoise | CtrlBiquad
	if got := h.dsp.ctrl; got != wantCtrl {
		t.Fatalf("CTRL = 0x%02x, want 0x%02x", got, wantCtrl)
	}
	gotStrength := h.dsp.strength
	if want := DenoiseStrengthQ15(60); gotStrength != want {
		t.Fatalf("DENOISE_STRENGTH = %d, want %d", gotStrength, want)
	}
	if want := (uint32(60)*32768 + 50) / 100; gotStrength != want || want != 19661 {
		t.Fatalf("DenoiseStrengthQ15(60) = %d, want %d", gotStrength, want)
	}
	if h.dsp.blockFrames != ChunkFrames {
		t.Fatalf("BLOCK_FRAMES = %d, want %d", h.dsp.blockFrames, ChunkFrames)
	}
	// Enabled stages are packed in order; disabled stages are skipped.
	enabled := []protocol.Stage{cfg.Stages[1], cfg.Stages[2]}
	for s, st := range enabled {
		c := biquadCoeffs(st)
		for i, v := range c {
			idx := s*CoefsPerStage + i
			want := uint32(FloatToCoef(v))
			if h.dsp.coefs[idx] != want {
				t.Fatalf("stage %d coef %d = 0x%08x, want 0x%08x", s, i, h.dsp.coefs[idx], want)
			}
		}
	}
	for s := len(enabled); s < MaxStages; s++ {
		idx := s * CoefsPerStage
		if h.dsp.coefs[idx] != uint32(FloatToCoef(1)) {
			t.Fatalf("unused stage %d b0 = 0x%08x, want unity", s, h.dsp.coefs[idx])
		}
		for i := 1; i < CoefsPerStage; i++ {
			if h.dsp.coefs[idx+i] != 0 {
				t.Fatalf("unused stage %d coef %d = 0x%08x", s, i, h.dsp.coefs[idx+i])
			}
		}
	}

	// ApplyConfig updates CTRL without soft-resetting streaming state.
	if err := h.dev.Process(make([]int16, ChunkSamples), make([]int16, ChunkSamples)); err != nil {
		t.Fatal(err)
	}
	h.dsp.inputFrames = 77
	cfg2 := cfg
	cfg2.VocalEnabled = false
	cfg2.DenoiseEnabled = false
	cfg2.Stages = nil
	if err := h.dev.ApplyConfig(cfg2); err != nil {
		t.Fatal(err)
	}
	if want := CtrlEnable | CtrlSpectrum; h.dsp.ctrl != want {
		t.Fatalf("CTRL after ApplyConfig = 0x%02x, want 0x%02x", h.dsp.ctrl, want)
	}
	if h.dsp.inputFrames != 77 {
		t.Fatalf("ApplyConfig reset streaming state (inputFrames=%d)", h.dsp.inputFrames)
	}
	if h.dsp.coefs[0] != uint32(FloatToCoef(1)) {
		t.Fatalf("stages cleared but stage 0 b0 = 0x%08x", h.dsp.coefs[0])
	}
}

func TestLatencyAlignment512(t *testing.T) {
	h := newHWHarness(t)
	if err := h.dev.BeginSession(protocol.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	const blocks = 20
	inFrames := make([]int16, blocks*ChunkFrames)
	for f := range inFrames {
		inFrames[f] = int16((f*37)%20000 - 10000)
	}
	outFrames := make([]int16, 0, len(inFrames))
	in := make([]int16, ChunkSamples)
	out := make([]int16, ChunkSamples)
	for b := range blocks {
		for i := range ChunkFrames {
			in[2*i] = inFrames[b*ChunkFrames+i]
			in[2*i+1] = -inFrames[b*ChunkFrames+i]
		}
		if err := h.dev.Process(in, out); err != nil {
			t.Fatalf("block %d: %v", b, err)
		}
		for i := range ChunkFrames {
			outFrames = append(outFrames, out[2*i])
		}
	}
	for f := range LatencyFrames {
		if outFrames[f] != 0 {
			t.Fatalf("output not silent during latency at frame %d: %d", f, outFrames[f])
		}
	}
	for f := LatencyFrames; f < len(outFrames); f++ {
		want := inFrames[f-LatencyFrames]
		if outFrames[f] != want {
			t.Fatalf("latency alignment mismatch at frame %d: got %d want %d", f, outFrames[f], want)
		}
	}
	if h.dma.transfers != blocks {
		t.Fatalf("DMA transfers = %d, want %d", h.dma.transfers, blocks)
	}
}

func TestFallbackOnTimeoutAndErrors(t *testing.T) {
	t.Run("dma timeout", func(t *testing.T) {
		h := newHWHarness(t)
		h.dev.SetTimeout(3 * time.Millisecond)
		h.dma.stalled = true
		if err := h.dev.BeginSession(protocol.DefaultConfig()); err != nil {
			t.Fatal(err)
		}
		err := h.dev.Process(make([]int16, ChunkSamples), make([]int16, ChunkSamples))
		if err == nil || !contains(err.Error(), "timeout") {
			t.Fatalf("err = %v, want timeout", err)
		}
		if h.dev.Ready() {
			t.Fatal("device still Ready after DMA timeout")
		}
	})
	t.Run("dma error", func(t *testing.T) {
		h := newHWHarness(t)
		h.dma.errorBeat = true
		if err := h.dev.BeginSession(protocol.DefaultConfig()); err != nil {
			t.Fatal(err)
		}
		err := h.dev.Process(make([]int16, ChunkSamples), make([]int16, ChunkSamples))
		if err == nil || !contains(err.Error(), "DMA") {
			t.Fatalf("err = %v, want DMA error", err)
		}
		if h.dev.Ready() {
			t.Fatal("device still Ready after DMA error")
		}
	})
	t.Run("dsp overflow status", func(t *testing.T) {
		h := newHWHarness(t)
		if err := h.dev.BeginSession(protocol.DefaultConfig()); err != nil {
			t.Fatal(err)
		}
		h.dsp.statusErr = true
		err := h.dev.Process(make([]int16, ChunkSamples), make([]int16, ChunkSamples))
		if err == nil || !contains(err.Error(), "overflow") {
			t.Fatalf("err = %v, want overflow", err)
		}
		if h.dev.Ready() {
			t.Fatal("device still Ready after overflow")
		}
	})
	t.Run("recover next session", func(t *testing.T) {
		h := newHWHarness(t)
		h.dev.SetTimeout(3 * time.Millisecond)
		h.dma.stalled = true
		if err := h.dev.BeginSession(protocol.DefaultConfig()); err != nil {
			t.Fatal(err)
		}
		_ = h.dev.Process(make([]int16, ChunkSamples), make([]int16, ChunkSamples))
		if h.dev.Ready() {
			t.Fatal("Ready after timeout")
		}
		h.dma.stalled = false
		if !h.dev.Reprobe() || !h.dev.Ready() {
			t.Fatal("Reprobe did not recover")
		}
		if err := h.dev.BeginSession(protocol.DefaultConfig()); err != nil {
			t.Fatalf("BeginSession after recovery: %v", err)
		}
		if err := h.dev.Process(make([]int16, ChunkSamples), make([]int16, ChunkSamples)); err != nil {
			t.Fatalf("Process after recovery: %v", err)
		}
	})
}

func TestNoiseLearnAndStatus(t *testing.T) {
	h := newHWHarness(t)
	if err := h.dev.BeginSession(protocol.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	if err := h.dev.StartNoiseLearn(); err != nil {
		t.Fatal(err)
	}
	if h.dsp.ctrl&CtrlNoiseLearn == 0 {
		t.Fatal("CTRL noise_learn bit not set")
	}
	in := make([]int16, ChunkSamples)
	out := make([]int16, ChunkSamples)
	if err := h.dev.Process(in, out); err != nil {
		t.Fatal(err)
	}
	if got := h.dev.LearnProgress(); got != 1 {
		t.Fatalf("progress after 1 chunk (240 frames = 1 hop) = %d, want 1", got)
	}
	st, err := h.dev.Status()
	if err != nil {
		t.Fatal(err)
	}
	if st&StatusNoiseLearning == 0 || st&StatusNoiseReady != 0 {
		t.Fatalf("status during learning = 0x%08x", st)
	}
	// 375 STFT frames = 375 * 128 = 48000 input frames = 200 chunks of 240.
	for b := 1; b < 200; b++ {
		if err := h.dev.Process(in, out); err != nil {
			t.Fatalf("chunk %d: %v", b, err)
		}
	}
	if got := h.dev.LearnProgress(); got != NoiseFrames {
		t.Fatalf("progress after 200 chunks = %d, want %d", got, NoiseFrames)
	}
	st, err = h.dev.Status()
	if err != nil {
		t.Fatal(err)
	}
	if st&StatusNoiseReady == 0 || st&StatusNoiseLearning != 0 {
		t.Fatalf("status after learning = 0x%08x", st)
	}
	if h.dsp.ctrl&CtrlNoiseLearn != 0 {
		t.Fatal("hardware did not auto-clear CTRL noise_learn")
	}
}

func TestSpectrumSeqPolling(t *testing.T) {
	h := newHWHarness(t)
	if err := h.dev.BeginSession(protocol.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	dst := make([]uint16, SpectrumBins)
	// First call always reports changed (cache invalidated by BeginSession).
	seq, changed, err := h.dev.ReadSpectrum(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !changed || seq != 0 {
		t.Fatalf("first poll: seq=%d changed=%v", seq, changed)
	}
	h.dsp.mu.Lock()
	h.dsp.seq = 5
	for k := range h.dsp.spectrum {
		h.dsp.spectrum[k] = uint32(5000 + k)
	}
	h.dsp.mu.Unlock()
	seq, changed, err = h.dev.ReadSpectrum(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !changed || seq != 5 || dst[0] != 5000 || dst[511] != 5511 {
		t.Fatalf("changed poll: seq=%d changed=%v dst[0]=%d dst[511]=%d", seq, changed, dst[0], dst[511])
	}
	// Same sequence: no register reads, changed=false, dst untouched.
	dst[0] = 1
	seq, changed, err = h.dev.ReadSpectrum(dst)
	if err != nil {
		t.Fatal(err)
	}
	if changed || seq != 5 || dst[0] != 1 {
		t.Fatalf("repeat poll: seq=%d changed=%v dst[0]=%d", seq, changed, dst[0])
	}
	if err := h.dev.Close(); err != nil {
		t.Fatal(err)
	}
	if h.dev.Ready() {
		t.Fatal("closed device Ready")
	}
}

// shiftingBus swaps the spectrum snapshot during a 512-word SPECTRUM register
// scan, emulating a 20 Hz snapshot swap landing mid-transfer.
type shiftingBus struct {
	*fakeDSP
	swapAt     int // swap once before this 1-based SPECTRUM word read; 0 = off
	alwaysSwap bool
	words      int
	swaps      int
}

func (b *shiftingBus) Read32(off uint32) uint32 {
	if off >= RegSpectrum && off < RegSpectrum+SpectrumBins*4 && off%4 == 0 {
		b.words++
		if b.alwaysSwap || (b.swapAt > 0 && b.words == b.swapAt) {
			b.swaps++
			b.fakeDSP.mu.Lock()
			b.fakeDSP.seq++
			base := uint32(9000 + b.swaps*100)
			for k := range b.fakeDSP.spectrum {
				b.fakeDSP.spectrum[k] = base + uint32(k)
			}
			b.fakeDSP.mu.Unlock()
		}
	}
	return b.fakeDSP.Read32(off)
}

func TestReadSpectrumRetriesOnSnapshotSwap(t *testing.T) {
	dsp := newFakeDSP()
	buf := newFakeCoherent(16*SlotSize, 0x1F000000)
	dma := &fakeDMA{dsp: dsp, coherent: buf}
	bus := &shiftingBus{fakeDSP: dsp, swapAt: 100}
	dev := NewDevice(bus, dma, buf)
	if err := dev.BeginSession(protocol.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	// Seed snapshot seq 7 after the session soft reset (which clears the
	// fake's spectrum state and seq back to 0).
	dsp.mu.Lock()
	dsp.seq = 7
	for k := range dsp.spectrum {
		dsp.spectrum[k] = uint32(1000 + k)
	}
	dsp.mu.Unlock()
	dst := make([]uint16, SpectrumBins)
	seq, changed, err := dev.ReadSpectrum(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !changed || seq != 8 {
		t.Fatalf("seq=%d changed=%v, want 8/true", seq, changed)
	}
	for k := range SpectrumBins {
		if want := uint16(9100 + k); dst[k] != want {
			t.Fatalf("bin %d = %d, want %d (torn snapshot returned)", k, dst[k], want)
		}
	}
	if bus.words != 2*SpectrumBins {
		t.Fatalf("spectrum words read = %d, want 2 full scans", bus.words)
	}
}

func TestReadSpectrumFailsWhenSnapshotKeepsChanging(t *testing.T) {
	dsp := newFakeDSP()
	buf := newFakeCoherent(16*SlotSize, 0x1F000000)
	dma := &fakeDMA{dsp: dsp, coherent: buf}
	bus := &shiftingBus{fakeDSP: dsp, alwaysSwap: true}
	dev := NewDevice(bus, dma, buf)
	if err := dev.BeginSession(protocol.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	dst := make([]uint16, SpectrumBins)
	seq, changed, err := dev.ReadSpectrum(dst)
	if err == nil || changed || seq != 0 {
		t.Fatalf("seq=%d changed=%v err=%v, want error", seq, changed, err)
	}
	if !dev.Ready() {
		t.Fatal("unstable spectrum read faulted the device")
	}
}

func TestDenoiseStrengthAndCoefScaling(t *testing.T) {
	cases := []struct {
		in   uint8
		want uint32
	}{
		{0, 0}, {50, 16384}, {100, 32768}, {101, 32768},
	}
	for _, tc := range cases {
		if got := DenoiseStrengthQ15(tc.in); got != tc.want {
			t.Errorf("DenoiseStrengthQ15(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
	// Q5.23 signed 28-bit payload sign-extended into 32 bits.
	if got := FloatToCoef(1.0); got != 1<<23 {
		t.Errorf("FloatToCoef(1.0) = %d, want %d", got, 1<<23)
	}
	if got := FloatToCoef(-2.0); got != -(2 << 23) {
		t.Errorf("FloatToCoef(-2.0) = %d", got)
	}
	if got := FloatToCoef(100.0); got != CoefSatMax {
		t.Errorf("FloatToCoef(100) = %d, want %d", got, CoefSatMax)
	}
	if got := FloatToCoef(-100.0); got != CoefSatMin {
		t.Errorf("FloatToCoef(-100) = %d, want %d", got, CoefSatMin)
	}
	// Negative coefficients sign-extend into bits 31..28.
	if got := uint32(FloatToCoef(-0.5)); got != 0xFFC00000 {
		t.Errorf("FloatToCoef(-0.5) = 0x%08x, want 0xFFC00000", got)
	}
	if CoefSatMax != math.MaxInt32>>4 || CoefSatMin != -(1<<27) {
		t.Errorf("coef saturation bounds wrong: %d..%d", CoefSatMin, CoefSatMax)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
