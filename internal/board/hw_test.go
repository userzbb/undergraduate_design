package board

import (
	"errors"
	"sync"
	"testing"

	"github.com/userzbb/undergraduate_design/internal/hwdsp"
	"github.com/userzbb/undergraduate_design/internal/protocol"
)

// fakeHW is an in-memory hwdsp.Backend emulating the hardware DSP pipeline:
// bypass identity with the contract's fixed 512-frame output delay, config
// register capture, noise learning progress, spectrum telemetry and fault
// injection.
type fakeHW struct {
	mu sync.Mutex

	ready bool
	caps  uint32

	beginCalls int
	beginCfg   protocol.Config
	applyCalls int
	applyCfg   protocol.Config
	learnStart int

	beginErr   error
	applyErr   error
	processErr error
	statusErr  error
	statusVal  uint32

	learning   bool
	progress   int
	noiseReady bool

	delay    [hwdsp.LatencyFrames]uint32
	delayPos int
	frames   int

	processCalls int

	seq      uint32
	lastSeq  uint32
	haveSeq  bool
	spectrum [hwdsp.SpectrumBins]uint16
	readSpec int

	spectrumErr error
}

func newFakeHW(ready bool) *fakeHW {
	return &fakeHW{ready: ready, caps: hwdsp.CapASRTap}
}

func (f *fakeHW) Reprobe() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ready
}

func (f *fakeHW) Ready() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ready
}

func (f *fakeHW) ID() uint32      { return hwdsp.ExpectedID }
func (f *fakeHW) Version() uint32 { return hwdsp.ExpectedVersion }

func (f *fakeHW) Capabilities() uint32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.caps
}

func (f *fakeHW) BeginSession(cfg protocol.Config) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.ready {
		return hwdsp.ErrNotReady
	}
	if f.beginErr != nil {
		return f.beginErr
	}
	f.beginCalls++
	f.beginCfg = cfg
	f.delay = [hwdsp.LatencyFrames]uint32{}
	f.delayPos = 0
	f.frames = 0
	f.learning = false
	f.progress = 0
	f.noiseReady = false
	f.seq = 0
	f.haveSeq = false
	return nil
}

func (f *fakeHW) ApplyConfig(cfg protocol.Config) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.ready {
		return hwdsp.ErrNotReady
	}
	if f.applyErr != nil {
		return f.applyErr
	}
	f.applyCalls++
	f.applyCfg = cfg
	return nil
}

func (f *fakeHW) StartNoiseLearn() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.ready {
		return hwdsp.ErrNotReady
	}
	f.learnStart++
	f.learning = true
	f.progress = 0
	f.noiseReady = false
	return nil
}

func (f *fakeHW) Status() (uint32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.statusErr != nil {
		return 0, f.statusErr
	}
	st := f.statusVal
	if f.noiseReady {
		st |= hwdsp.StatusNoiseReady
	}
	if f.learning {
		st |= hwdsp.StatusNoiseLearning
	}
	return st, nil
}

func (f *fakeHW) LearnProgress() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.progress
}

func (f *fakeHW) ReadSpectrum(dst []uint16) (uint32, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.readSpec++
	if f.spectrumErr != nil {
		return 0, false, f.spectrumErr
	}
	if f.haveSeq && f.seq == f.lastSeq {
		return f.seq, false, nil
	}
	for k := range dst {
		dst[k] = f.spectrum[k]
	}
	f.lastSeq = f.seq
	f.haveSeq = true
	return f.seq, true, nil
}

func (f *fakeHW) Process(in, out []int16) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.ready {
		return hwdsp.ErrNotReady
	}
	if f.processErr != nil {
		// Like Device.fault: a transfer error makes the hardware unavailable.
		f.ready = false
		return f.processErr
	}
	f.processCalls++
	for i := range hwdsp.ChunkFrames {
		frame := uint32(uint16(in[2*i])) | uint32(uint16(in[2*i+1]))<<16
		delayed := f.delay[f.delayPos]
		f.delay[f.delayPos] = frame
		f.delayPos++
		if f.delayPos == hwdsp.LatencyFrames {
			f.delayPos = 0
		}
		out[2*i] = int16(uint16(delayed))
		out[2*i+1] = int16(uint16(delayed >> 16))
		if f.learning {
			f.progress += 4 // one STFT frame per 128 frames -> 4 per 512? keep simple
			if f.progress >= hwdsp.NoiseFrames {
				f.progress = hwdsp.NoiseFrames
				f.learning = false
				f.noiseReady = true
			}
		}
		f.frames++
		if f.frames%hwdsp.ChunkFrames == 0 {
			f.seq++
			for k := range f.spectrum {
				f.spectrum[k] = uint16(f.seq*100 + uint32(k))
			}
		}
	}
	return nil
}

func (f *fakeHW) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ready = false
	return nil
}

func (f *fakeHW) snapshot() (processCalls, applyCalls, learnStarts int, applyCfg protocol.Config) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.processCalls, f.applyCalls, f.learnStart, f.applyCfg
}

func hwStatus(t *testing.T, e *testEnv) protocol.Status {
	t.Helper()
	return e.srv.buildStatusLocked(e.clock.NowMs())
}

func TestHWProbeUnavailableKeepsCPU(t *testing.T) {
	hw := newFakeHW(false) // ID/VERSION mismatch
	e := newEnv(t, func(o *Options) { o.HW = hw })
	e.control(21, 1, protocol.CmdStart)
	cfg := protocol.DefaultConfig()
	cfg.HWAccel = true
	e.config(21, 2, cfg)
	if ack := e.lastPacket(protocol.TypeAck); ack.payload[5] != protocol.StatusOK {
		t.Fatalf("config ACK status = %d, want OK", ack.payload[5])
	}
	st := hwStatus(t, e)
	if st.HasFlag(protocol.FlagHWReady) || st.HasFlag(protocol.FlagHWActive) {
		t.Fatalf("status flags = %08b, want no HW flags", st.Flags)
	}
	blk := stereoBlock(1000, 0.5, 1000, 0.5, 0)
	e.audio(21, 0, blk)
	if outs := e.packets(protocol.TypeAudioBoard2PC); len(outs) != 1 {
		t.Fatalf("outputs = %d, want 1", len(outs))
	}
	if calls, _, _, _ := hw.snapshot(); calls != 0 {
		t.Fatalf("hardware Process called %d times while not ready", calls)
	}
}

func TestHWActiveBypassLatencyAndFlags(t *testing.T) {
	hw := newFakeHW(true)
	e := newEnv(t, func(o *Options) { o.HW = hw })
	e.control(22, 1, protocol.CmdStart)
	cfg := protocol.DefaultConfig()
	cfg.HWAccel = true
	e.config(22, 2, cfg)
	if ack := e.lastPacket(protocol.TypeAck); ack.payload[5] != protocol.StatusOK {
		t.Fatalf("config ACK status = %d, want OK", ack.payload[5])
	}
	st := hwStatus(t, e)
	if !st.HasFlag(protocol.FlagHWReady) || !st.HasFlag(protocol.FlagHWActive) {
		t.Fatalf("status flags = %08b, want HWReady|HWActive", st.Flags)
	}
	const blocks = 20
	total := blocks * audioBlockFrames
	inL := make([]int16, total)
	inR := make([]int16, total)
	for f := range total {
		inL[f] = int16((f*37)%20000 - 10000)
		inR[f] = int16(-((f * 53) % 18000) + 9000)
	}
	for b := range blocks {
		blk := make([]int16, audioBlockSamples)
		for i := range audioBlockFrames {
			blk[2*i] = inL[b*audioBlockFrames+i]
			blk[2*i+1] = inR[b*audioBlockFrames+i]
		}
		e.audio(22, uint32(b), blk)
	}
	outs := e.packets(protocol.TypeAudioBoard2PC)
	if len(outs) != blocks {
		t.Fatalf("outputs = %d, want %d", len(outs), blocks)
	}
	outL := make([]int16, 0, total)
	outR := make([]int16, 0, total)
	for _, o := range outs {
		pcm := decodePCM(o.payload)
		for f := range audioBlockFrames {
			outL = append(outL, pcm[2*f])
			outR = append(outR, pcm[2*f+1])
		}
	}
	for f := range hwdsp.LatencyFrames {
		if outL[f] != 0 || outR[f] != 0 {
			t.Fatalf("output not silent during latency at %d: %d/%d", f, outL[f], outR[f])
		}
	}
	for f := hwdsp.LatencyFrames; f < total; f++ {
		if outL[f] != inL[f-hwdsp.LatencyFrames] || outR[f] != inR[f-hwdsp.LatencyFrames] {
			t.Fatalf("HW bypass latency mismatch at %d: got %d/%d want %d/%d",
				f, outL[f], outR[f], inL[f-hwdsp.LatencyFrames], inR[f-hwdsp.LatencyFrames])
		}
	}
	if calls, _, _, _ := hw.snapshot(); calls != blocks {
		t.Fatalf("hardware Process calls = %d, want %d", calls, blocks)
	}
}

func TestHWConfigMappingAndNoiseLearn(t *testing.T) {
	hw := newFakeHW(true)
	e := newEnv(t, func(o *Options) { o.HW = hw })
	e.control(23, 1, protocol.CmdStart)
	// Start noise learning on hardware.
	cfg := protocol.DefaultConfig()
	cfg.HWAccel = true
	cfg.NoiseLearn = true
	e.config(23, 2, cfg)
	if ack := e.lastPacket(protocol.TypeAck); ack.payload[5] != protocol.StatusOK {
		t.Fatalf("noise learn ACK = %d", ack.payload[5])
	}
	if _, _, learns, _ := hw.snapshot(); learns != 1 {
		t.Fatalf("StartNoiseLearn calls = %d, want 1", learns)
	}
	st := hwStatus(t, e)
	if !st.HasFlag(protocol.FlagNoiseLearning) || st.HasFlag(protocol.FlagNoiseReady) {
		t.Fatalf("noise flags during learning = %08b", st.Flags)
	}
	// Feed enough blocks for the fake learner to reach 375 frames.
	for b := range 3 {
		e.audio(23, uint32(b), make([]int16, audioBlockSamples))
	}
	st = hwStatus(t, e)
	if !st.HasFlag(protocol.FlagNoiseReady) || st.HasFlag(protocol.FlagNoiseLearning) {
		t.Fatalf("noise flags after learning = %08b", st.Flags)
	}
	// Enable denoise + vocal + EQ with hardware; registers receive the config.
	cfg2 := protocol.Config{
		Version:         protocol.ConfigVersion,
		VocalEnabled:    true,
		DenoiseEnabled:  true,
		DenoiseStrength: 45,
		HWAccel:         true,
		Stages: []protocol.Stage{
			{Enabled: true, Type: protocol.StageBandpass, FcHz: 1200, Q: 1.2, GainDB: 3},
		},
	}
	e.config(23, 9, cfg2)
	if ack := e.lastPacket(protocol.TypeAck); ack.payload[5] != protocol.StatusOK {
		t.Fatalf("config ACK = %d", ack.payload[5])
	}
	_, applies, _, applied := hw.snapshot()
	if applies != 1 {
		t.Fatalf("ApplyConfig calls = %d, want 1", applies)
	}
	if !applied.HWAccel || !applied.VocalEnabled || !applied.DenoiseEnabled ||
		applied.DenoiseStrength != 45 || len(applied.Stages) != 1 ||
		applied.Stages[0].Type != protocol.StageBandpass {
		t.Fatalf("applied config = %+v", applied)
	}
	st = hwStatus(t, e)
	if !st.HasFlag(protocol.FlagHWActive) || !st.HasFlag(protocol.FlagNoiseReady) ||
		!st.HasFlag(protocol.FlagDenoiseActive) || !st.HasFlag(protocol.FlagVocalActive) {
		t.Fatalf("status flags = %08b", st.Flags)
	}
}

func TestHWFallbackOnErrorMidSession(t *testing.T) {
	t.Run("process error", func(t *testing.T) {
		hw := newFakeHW(true)
		e := newEnv(t, func(o *Options) { o.HW = hw })
		e.control(24, 1, protocol.CmdStart)
		cfg := protocol.DefaultConfig()
		cfg.HWAccel = true
		e.config(24, 2, cfg)
		for b := range 4 {
			e.audio(24, uint32(b), stereoBlock(500, 0.4, 500, 0.4, b*audioBlockFrames))
		}
		hw.mu.Lock()
		hw.processErr = errors.New("AXI DMA done timeout")
		hw.mu.Unlock()
		// Failing block falls back and is processed on CPU; the next block
		// keeps streaming on CPU as well.
		e.audio(24, 4, stereoBlock(500, 0.4, 500, 0.4, 4*audioBlockFrames))
		e.audio(24, 5, stereoBlock(500, 0.4, 500, 0.4, 5*audioBlockFrames))
		outs := e.packets(protocol.TypeAudioBoard2PC)
		if len(outs) != 6 {
			t.Fatalf("outputs after fallback = %d, want 6", len(outs))
		}
		for i, o := range outs {
			if o.hdr.Seq != uint32(i) {
				t.Fatalf("output seq[%d] = %d", i, o.hdr.Seq)
			}
		}
		st := hwStatus(t, e)
		if st.HasFlag(protocol.FlagHWActive) || st.HasFlag(protocol.FlagHWReady) {
			t.Fatalf("status flags after fallback = %08b, want HW flags cleared", st.Flags)
		}
		if st.HasFlag(protocol.FlagStreamActive) == false {
			t.Fatal("stream stopped on hardware fallback")
		}
	})
	t.Run("status error", func(t *testing.T) {
		hw := newFakeHW(true)
		e := newEnv(t, func(o *Options) { o.HW = hw })
		e.control(25, 1, protocol.CmdStart)
		cfg := protocol.DefaultConfig()
		cfg.HWAccel = true
		e.config(25, 2, cfg)
		e.audio(25, 0, stereoBlock(500, 0.4, 500, 0.4, 0))
		hw.mu.Lock()
		hw.statusErr = errors.New("dma status read failed")
		hw.mu.Unlock()
		e.audio(25, 1, stereoBlock(500, 0.4, 500, 0.4, audioBlockFrames))
		e.audio(25, 2, stereoBlock(500, 0.4, 500, 0.4, 2*audioBlockFrames))
		if outs := e.packets(protocol.TypeAudioBoard2PC); len(outs) != 3 {
			t.Fatalf("outputs = %d, want 3", len(outs))
		}
		st := hwStatus(t, e)
		if st.HasFlag(protocol.FlagHWActive) {
			t.Fatalf("HWActive still set after status error: %08b", st.Flags)
		}
	})
	t.Run("begin session error", func(t *testing.T) {
		hw := newFakeHW(true)
		hw.beginErr = errors.New("AXI DMA reset timeout")
		e := newEnv(t, func(o *Options) { o.HW = hw })
		e.control(26, 1, protocol.CmdStart)
		cfg := protocol.DefaultConfig()
		cfg.HWAccel = true
		e.config(26, 2, cfg)
		e.audio(26, 0, stereoBlock(500, 0.4, 500, 0.4, 0))
		if outs := e.packets(protocol.TypeAudioBoard2PC); len(outs) != 1 {
			t.Fatalf("outputs = %d, want 1 (CPU path)", len(outs))
		}
		st := hwStatus(t, e)
		if st.HasFlag(protocol.FlagHWActive) {
			t.Fatalf("HWActive set after BeginSession failure: %08b", st.Flags)
		}
	})
}

func TestHWSwitchOffMidSession(t *testing.T) {
	hw := newFakeHW(true)
	e := newEnv(t, func(o *Options) { o.HW = hw })
	e.control(27, 1, protocol.CmdStart)
	cfg := protocol.DefaultConfig()
	cfg.HWAccel = true
	e.config(27, 2, cfg)
	e.audio(27, 0, stereoBlock(500, 0.4, 500, 0.4, 0))
	calls := 0
	if c, _, _, _ := hw.snapshot(); c != 1 {
		t.Fatalf("process calls = %d, want 1", c)
	}
	// Disable hardware acceleration mid-session: CPU takes over, HWReady
	// remains (device still healthy) but HWActive clears.
	cfg.HWAccel = false
	e.config(27, 3, cfg)
	st := hwStatus(t, e)
	if st.HasFlag(protocol.FlagHWActive) || !st.HasFlag(protocol.FlagHWReady) {
		t.Fatalf("status flags after HW off = %08b, want ready only", st.Flags)
	}
	for b := 1; b < 4; b++ {
		e.audio(27, uint32(b), stereoBlock(500, 0.4, 500, 0.4, b*audioBlockFrames))
	}
	outs := e.packets(protocol.TypeAudioBoard2PC)
	if len(outs) != 4 {
		t.Fatalf("outputs = %d, want 4", len(outs))
	}
	if c, _, _, _ := hw.snapshot(); c != calls+1 {
		t.Fatalf("hardware Process called after HW off: %d", c)
	}
	// Re-enabling HW mid-session starts a new hardware session.
	cfg.HWAccel = true
	e.config(27, 4, cfg)
	st = hwStatus(t, e)
	if !st.HasFlag(protocol.FlagHWActive) {
		t.Fatalf("HWActive not restored: %08b", st.Flags)
	}
	e.audio(27, 4, stereoBlock(500, 0.4, 500, 0.4, 4*audioBlockFrames))
	if c, _, _, _ := hw.snapshot(); c != calls+2 {
		t.Fatalf("hardware Process calls after re-enable = %d, want %d", c, calls+2)
	}
}

func TestHWSpectrumTelemetry(t *testing.T) {
	hw := newFakeHW(true)
	e := newEnv(t, func(o *Options) { o.HW = hw })
	e.control(28, 1, protocol.CmdStart)
	cfg := protocol.DefaultConfig()
	cfg.HWAccel = true
	e.config(28, 2, cfg)
	e.audio(28, 0, make([]int16, audioBlockSamples))
	e.audio(28, 1, make([]int16, audioBlockSamples))
	e.resetCaptured()
	e.clock.Set(60) // due at nextSpectrumMs=50
	e.srv.Tick(60)
	specs := e.packets(protocol.TypeSpectrum)
	if len(specs) != 1 {
		t.Fatalf("spectrum packets = %d, want 1", len(specs))
	}
	idx, mags, err := protocol.DecodeSpectrum(specs[0].payload)
	if err != nil {
		t.Fatal(err)
	}
	if idx != 2*audioBlockFrames {
		t.Fatalf("sample index = %d, want %d", idx, 2*audioBlockFrames)
	}
	// Fake spectrum after 2 blocks (seq=2): bin k = 200 + k.
	if mags[0] != 200 || mags[511] != 711 {
		t.Fatalf("hardware spectrum bins = [%d..%d], want [200..711]", mags[0], mags[511])
	}
	hw.mu.Lock()
	reads := hw.readSpec
	hw.mu.Unlock()
	if reads == 0 {
		t.Fatal("hardware spectrum was never polled")
	}
	// Next tick without new audio: sequence unchanged -> cached bins reused.
	e.clock.Set(120)
	e.srv.Tick(120)
	specs = e.packets(protocol.TypeSpectrum)
	if len(specs) != 2 {
		t.Fatalf("spectrum packets after 2nd tick = %d, want 2", len(specs))
	}
	_, mags2, _ := protocol.DecodeSpectrum(specs[1].payload)
	if mags2[0] != 200 || mags2[511] != 711 {
		t.Fatalf("cached hardware spectrum = [%d..%d]", mags2[0], mags2[511])
	}
}

func TestHWASRVocalOnlyKeepsCPUVocalPath(t *testing.T) {
	hw := newFakeHW(true)
	e := newEnv(t, func(o *Options) {
		o.HW = hw
		o.ASR = newASRClient(t, "http://127.0.0.1:1", "auto", 50_000_000)
	})
	e.control(29, 1, protocol.CmdStart)
	cfg := protocol.DefaultConfig()
	cfg.HWAccel = true
	cfg.ASREnabled = true
	cfg.ASRVocalSource = true
	cfg.VocalEnabled = false
	e.config(29, 2, cfg)
	if ack := e.lastPacket(protocol.TypeAck); ack.payload[5] != protocol.StatusOK {
		t.Fatalf("config ACK = %d", ack.payload[5])
	}
	for b := range 3 {
		e.audio(29, uint32(b), stereoBlock(1000, 0.4, 1000, 0.4, b*audioBlockFrames))
	}
	if calls, _, _, _ := hw.snapshot(); calls != 3 {
		t.Fatalf("hardware Process calls = %d, want 3", calls)
	}
	if e.srv.asrChannels != 1 || e.srv.asrTapFrames != 3*audioBlockFrames {
		t.Fatalf("ASR tap channels=%d frames=%d, want 1/%d",
			e.srv.asrChannels, e.srv.asrTapFrames, 3*audioBlockFrames)
	}
	// The CPU vocal STFT ran (asrPreL populated with non-zero vocal samples).
	nonZero := false
	for _, v := range e.srv.asrPreL {
		if v != 0 {
			nonZero = true
			break
		}
	}
	if !nonZero {
		t.Fatal("CPU ASR vocal path produced only zeros with HW active")
	}
}

func TestHWConfigRetransmitIsIdempotent(t *testing.T) {
	hw := newFakeHW(true)
	e := newEnv(t, func(o *Options) { o.HW = hw })
	e.control(30, 1, protocol.CmdStart)
	cfg := protocol.DefaultConfig()
	cfg.HWAccel = true
	cfg.NoiseLearn = true
	e.config(30, 2, cfg)
	if ack := decodeAck(t, e.lastPacket(protocol.TypeAck)); ack.Status != protocol.StatusOK || ack.RefSeq != 2 {
		t.Fatalf("config ACK = %+v", ack)
	}
	_, applyOnce, learnOnce, _ := hw.snapshot()
	if learnOnce != 1 {
		t.Fatalf("StartNoiseLearn calls = %d, want 1", learnOnce)
	}
	// The client retries the identical CONFIG (same seq and payload) every
	// 50 ms until it sees the ACK; the retries must replay the ACK and must
	// not reapply the request (which would restart noise learning).
	for range 2 {
		e.resetCaptured()
		e.config(30, 2, cfg)
		ack := decodeAck(t, e.lastPacket(protocol.TypeAck))
		if ack.Status != protocol.StatusOK || ack.RefSeq != 2 || ack.RefType != uint8(protocol.TypeConfig) {
			t.Fatalf("retransmit ACK = %+v", ack)
		}
	}
	_, applyAfter, learnAfter, _ := hw.snapshot()
	if applyAfter != applyOnce || learnAfter != learnOnce {
		t.Fatalf("retransmit reapplied config: apply %d->%d learn %d->%d",
			applyOnce, applyAfter, learnOnce, learnAfter)
	}
	// A new request seq is a new CONFIG and is applied again.
	e.config(30, 3, cfg)
	_, _, learnNext, _ := hw.snapshot()
	if learnNext != learnOnce+1 {
		t.Fatalf("new CONFIG seq did not restart learning: %d -> %d", learnOnce, learnNext)
	}
}

func TestHWResetDSPRetransmitIsIdempotent(t *testing.T) {
	hw := newFakeHW(true)
	e := newEnv(t, func(o *Options) { o.HW = hw })
	e.control(31, 1, protocol.CmdStart)
	cfg := protocol.DefaultConfig()
	cfg.HWAccel = true
	e.config(31, 2, cfg)
	beginCalls := func() int {
		hw.mu.Lock()
		defer hw.mu.Unlock()
		return hw.beginCalls
	}
	before := beginCalls()
	// The client sends RESET_DSP three times (50 ms apart, fresh seq each).
	for i := range 3 {
		e.resetCaptured()
		e.control(31, uint32(10+i), protocol.CmdResetDSP)
		if ack := decodeAck(t, e.lastPacket(protocol.TypeAck)); ack.Status != protocol.StatusOK {
			t.Fatalf("reset ACK %d = %+v", i, ack)
		}
	}
	if got := beginCalls() - before; got != 1 {
		t.Fatalf("BeginSession calls for one reset burst = %d, want 1", got)
	}
	// After an audio block the DSP state is no longer the reset state, so a
	// later RESET_DSP resets again.
	e.audio(31, 0, make([]int16, audioBlockSamples))
	afterAudio := beginCalls()
	e.control(31, 20, protocol.CmdResetDSP)
	if ack := decodeAck(t, e.lastPacket(protocol.TypeAck)); ack.Status != protocol.StatusOK {
		t.Fatalf("reset after audio ACK = %+v", ack)
	}
	if got := beginCalls() - afterAudio; got != 1 {
		t.Fatalf("BeginSession calls after audio = %d, want 1", got)
	}
}

func TestHWSpectrumReadErrorKeepsHardwareAudio(t *testing.T) {
	hw := newFakeHW(true)
	hw.spectrumErr = errors.New("spectrum snapshot kept changing during read")
	e := newEnv(t, func(o *Options) { o.HW = hw })
	e.control(32, 1, protocol.CmdStart)
	cfg := protocol.DefaultConfig()
	cfg.HWAccel = true
	e.config(32, 2, cfg)
	e.audio(32, 0, make([]int16, audioBlockSamples))
	e.audio(32, 1, make([]int16, audioBlockSamples))
	e.resetCaptured()
	e.clock.Set(60)
	e.srv.Tick(60)
	if specs := e.packets(protocol.TypeSpectrum); len(specs) != 1 {
		t.Fatalf("spectrum packets = %d, want 1", len(specs))
	}
	if !e.srv.hwActive {
		t.Fatal("spectrum read error dropped hardware audio to CPU")
	}
	st := hwStatus(t, e)
	if !st.HasFlag(protocol.FlagHWActive) {
		t.Fatalf("status flags = %08b, want HWActive", st.Flags)
	}
	// A spectrum read failure is telemetry-only and must not fault the device:
	// the next audio block still goes through hardware.
	e.resetCaptured()
	e.audio(32, 2, make([]int16, audioBlockSamples))
	if outs := e.packets(protocol.TypeAudioBoard2PC); len(outs) != 1 {
		t.Fatalf("audio outputs = %d, want 1", len(outs))
	}
	if calls, _, _, _ := hw.snapshot(); calls != 3 {
		t.Fatalf("hardware Process calls = %d, want 3", calls)
	}
}
