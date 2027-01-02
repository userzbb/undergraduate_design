// Package board implements the board-side daemon: UDP ZAS1 server, session
// and reorder handling, DSP pipeline (vocal -> denoise -> biquad), spectrum,
// ASR tap/client, status/telemetry and PL LED control.
package board

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"sync"
	"time"

	"github.com/userzbb/undergraduate_design/internal/asr"
	"github.com/userzbb/undergraduate_design/internal/dsp"
	"github.com/userzbb/undergraduate_design/internal/hwdsp"
	"github.com/userzbb/undergraduate_design/internal/pl"
	"github.com/userzbb/undergraduate_design/internal/protocol"
)

const (
	reorderWindow      = 3
	reorderTimeoutMs   = 15
	streamTimeoutMs    = 10000
	statusIntervalMs   = 200
	spectrumIntervalMs = 50
	noiseLearnFrames   = 375 // 1 s at 48 kHz with hop 128 (48000/128)
	procWindow         = 200
	stftSize           = 512
	stftHop            = 128
	audioBlockFrames   = protocol.AudioFrames // 240
	audioBlockSamples  = audioBlockFrames * 2
)

// Clock supplies monotonic milliseconds.
type Clock interface {
	NowMs() uint32
}

type realClock struct {
	start time.Time
}

func newRealClock() realClock { return realClock{start: time.Now()} }

func (c realClock) NowMs() uint32 {
	return uint32(time.Since(c.start).Milliseconds())
}

// Options configures the board server.
type Options struct {
	Address string // UDP listen address, default ":9100"
	PL      pl.Device
	HW      hwdsp.Backend // optional hardware DSP backend (nil = CPU only)
	ASR     *asr.Client
	Clock   Clock
	Logger  *log.Logger
}

// Server is the board daemon state machine. It is safe for concurrent use by
// the UDP read loop and async ASR result goroutines.
type Server struct {
	opt Options
	now Clock

	mu       sync.Mutex
	conn     net.PacketConn
	send     func(pkt []byte, to *net.UDPAddr) error
	lastAddr *net.UDPAddr
	hasLast  bool

	session      uint32
	streamActive bool
	lastAudioMs  uint32
	inputFrames  uint32 // processed input frames per channel (session)
	outputFrames uint32 // processed output frames per channel (session)

	cfg             protocol.Config
	cfgSeq          uint32
	lastConfigError uint8

	// Last answered CONFIG request (retransmission cache): the client resends
	// the same seq/payload every 50 ms until it sees the ACK, so a duplicate
	// must replay the same ACK status without re-applying side effects such as
	// restarting noise learning.
	lastCfgSeq     uint32
	lastCfgStatus  uint8
	lastCfgSession uint32
	lastCfgPayload []byte
	hasLastCfg     bool

	// dspClean is true after RESET_DSP until a block is processed or the
	// config/session changes; duplicate RESET_DSP retries (client sends the
	// command 3 times) then become a no-op ACK.
	dspClean bool

	outputSeq uint32

	// Reorder buffer.
	nextSeq    uint32
	pending    map[uint32][]int16
	gapStartMs uint32
	hasGap     bool

	// Counters (reset per session).
	rxAudioPackets uint32
	rxLost         uint32
	rxReordered    uint32
	duplicates     uint32
	late           uint32
	txDropped      uint32
	invalidPackets uint32
	txAudioPackets uint32

	// DSP.
	stft       *dsp.StereoSTFT
	vocal      *dsp.VocalExtractor
	denoise    *dsp.DenoiseProcessor
	chain      *dsp.Chain
	clipBase   uint64
	fifoL      []float64
	fifoR      []float64
	spectrum   *dsp.SpectrumAnalyzer
	noiseReady bool
	noiseLearn bool
	learnCount int
	procRing   [procWindow]uint32
	procPos    int
	procCount  int

	// Scratch buffers (240-frame blocks).
	blkL    []float64
	blkR    []float64
	preL    []float64
	preR    []float64
	asrPreL []float64
	asrPreR []float64
	asrMono []int16
	outPCM  []int16
	silence []int16

	// ASR-only vocal path (used when ASRVocalSource && !VocalEnabled).
	asrStft    *dsp.StereoSTFT
	asrVocal   *dsp.VocalExtractor
	asrDenoise *dsp.DenoiseProcessor
	asrFifoL   []float64
	asrFifoR   []float64

	// ASR tap + results.
	asrTap          []int16
	asrTapPos       int
	asrTapCount     int
	asrChannels     int
	asrTapFrames    uint32
	asrTapStart     uint32
	asrNextAtFrames uint32
	asrResultSeq    uint32
	asrError        bool
	asrGen          uint64

	// Periodic scheduling.
	nextStatusMs   uint32
	nextSpectrumMs uint32
	statusSeq      uint32
	spectrumSeq    uint32

	// Hardware DSP accelerator (AXI DMA + audio_dsp). hwActive is true only
	// while the current stream is processed by hardware; any probe failure,
	// DMA timeout or overflow clears it and falls back to the CPU chain.
	hwActive        bool
	hwSpectrum      [hwdsp.SpectrumBins]uint16
	hwSpectrumSeq   uint32
	hwSpectrumValid bool

	// LEDs.
	ledWritten uint8
}

// New creates a board server with DSP engines initialised.
func New(opt Options) *Server {
	if opt.Clock == nil {
		opt.Clock = newRealClock()
	}
	if opt.Logger == nil {
		opt.Logger = log.New(io.Discard, "", 0)
	}
	stft, err := dsp.NewStereoSTFT(stftSize, stftHop)
	if err != nil {
		panic(err)
	}
	asrStft, err := dsp.NewStereoSTFT(stftSize, stftHop)
	if err != nil {
		panic(err)
	}
	s := &Server{
		opt:        opt,
		now:        opt.Clock,
		cfg:        protocol.DefaultConfig(),
		pending:    make(map[uint32][]int16),
		stft:       stft,
		vocal:      dsp.NewVocalExtractor(stftSize),
		denoise:    dsp.NewDenoiseProcessor(stftSize),
		chain:      dsp.NewChain(nil),
		spectrum:   dsp.NewSpectrumAnalyzer(),
		asrStft:    asrStft,
		asrVocal:   dsp.NewVocalExtractor(stftSize),
		asrDenoise: dsp.NewDenoiseProcessor(stftSize),
		// ASR tap ring: 10 s at 48 kHz, up to stereo (480000*2 int16 = 1.92 MB).
		asrTap:  make([]int16, asrWindowFrames*2),
		blkL:    make([]float64, audioBlockFrames),
		blkR:    make([]float64, audioBlockFrames),
		preL:    make([]float64, audioBlockFrames),
		preR:    make([]float64, audioBlockFrames),
		asrPreL: make([]float64, audioBlockFrames),
		asrPreR: make([]float64, audioBlockFrames),
		asrMono: make([]int16, audioBlockFrames),
		outPCM:  make([]int16, audioBlockSamples),
		silence: make([]int16, audioBlockSamples),
	}
	s.fifoL = fillLatency(make([]float64, 0, 1024), stft.Latency())
	s.fifoR = fillLatency(make([]float64, 0, 1024), stft.Latency())
	s.asrFifoL = fillLatency(make([]float64, 0, 1024), asrStft.Latency())
	s.asrFifoR = fillLatency(make([]float64, 0, 1024), asrStft.Latency())
	s.resetASRTapLocked(false)
	return s
}

func fillLatency(buf []float64, n int) []float64 {
	buf = buf[:0]
	if cap(buf) < n {
		buf = make([]float64, n)
		return buf
	}
	buf = buf[:n]
	for i := range buf {
		buf[i] = 0
	}
	return buf
}

func (s *Server) logf(format string, args ...any) {
	s.opt.Logger.Printf(format, args...)
}

// PLReady reports cached PL audio_ctrl readiness.
func (s *Server) PLReady() bool {
	return s.opt.PL != nil && s.opt.PL.Ready()
}

func (s *Server) asrReady() bool {
	return s.opt.ASR != nil && s.opt.ASR.Configured()
}

// ListenAndServe binds the configured UDP address and serves until ctx is done.
func (s *Server) ListenAndServe(ctx context.Context) error {
	addr := s.opt.Address
	if addr == "" {
		addr = ":9100"
	}
	conn, err := net.ListenPacket("udp4", addr)
	if err != nil {
		return err
	}
	s.logf("listening on udp %s (pl_ready=%v asr_ready=%v)", conn.LocalAddr(), s.PLReady(), s.asrReady())
	return s.ServeConn(ctx, conn)
}

// ServeConn serves on an existing packet connection (used by tests too).
func (s *Server) ServeConn(ctx context.Context, conn net.PacketConn) error {
	s.mu.Lock()
	s.conn = conn
	s.send = func(pkt []byte, to *net.UDPAddr) error {
		_, err := conn.WriteTo(pkt, to)
		return err
	}
	s.mu.Unlock()
	defer conn.Close()
	buf := make([]byte, 2048)
	for {
		if ctx.Err() != nil {
			return nil
		}
		_ = conn.SetReadDeadline(time.Now().Add(time.Millisecond))
		n, addr, err := conn.ReadFrom(buf)
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				s.Tick(s.now.NowMs())
				continue
			}
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		udpAddr, ok := addr.(*net.UDPAddr)
		if !ok {
			continue
		}
		s.HandlePacket(buf[:n], udpAddr)
		s.Tick(s.now.NowMs())
	}
}

// HandlePacket processes one received UDP datagram.
func (s *Server) HandlePacket(data []byte, from *net.UDPAddr) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now.NowMs()
	hdr, payload, err := protocol.DecodePacket(data)
	if err != nil {
		s.invalidPackets++
		return
	}
	if hdr.Session == 0 {
		s.invalidPackets++
		return
	}
	switch hdr.Type {
	case protocol.TypeAudioPC2Board, protocol.TypeConfig, protocol.TypeControl, protocol.TypePing:
	default:
		// Board->PC types and unknown types are ignored.
		s.invalidPackets++
		return
	}
	if hdr.Session != s.session {
		if !s.streamActive {
			// Idle board adopts the new session for handshake/config packets.
			s.session = hdr.Session
		} else if hdr.Type == protocol.TypeControl {
			cmd, err := protocol.DecodeControl(payload)
			if err != nil || cmd != protocol.CmdStart {
				return
			}
		} else {
			return
		}
	}
	switch hdr.Type {
	case protocol.TypePing:
		s.acceptSourceLocked(from, now)
		s.handlePingLocked(hdr, payload, now)
	case protocol.TypeConfig:
		s.acceptSourceLocked(from, now)
		s.handleConfigLocked(hdr, payload, now)
	case protocol.TypeControl:
		s.handleControlLocked(hdr, payload, from, now)
	case protocol.TypeAudioPC2Board:
		s.acceptSourceLocked(from, now)
		if !s.streamActive || hdr.Session != s.session {
			s.beginSessionLocked(hdr.Session, now)
		}
		s.handleAudioLocked(hdr, payload, now)
	}
}

func (s *Server) acceptSourceLocked(from *net.UDPAddr, now uint32) {
	if from == nil {
		return
	}
	cp := &net.UDPAddr{IP: append(net.IP(nil), from.IP...), Port: from.Port, Zone: from.Zone}
	s.lastAddr = cp
	if !s.hasLast {
		s.hasLast = true
		s.nextStatusMs = now + statusIntervalMs
		s.nextSpectrumMs = now + spectrumIntervalMs
	}
}

func (s *Server) sendPacketLocked(pkt []byte) error {
	if !s.hasLast || s.lastAddr == nil || s.send == nil {
		return errors.New("board: no destination")
	}
	return s.send(pkt, s.lastAddr)
}

func (s *Server) sendTypedLocked(typ protocol.PacketType, seq uint32, now uint32, payload []byte) error {
	pkt, err := protocol.EncodePacket(typ, 0, s.session, seq, now, payload)
	if err != nil {
		return err
	}
	return s.sendPacketLocked(pkt)
}

func (s *Server) handlePingLocked(hdr protocol.Header, payload []byte, now uint32) {
	ping, err := protocol.DecodePing(payload)
	if err != nil {
		s.invalidPackets++
		return
	}
	pong := protocol.EncodePong(protocol.Pong{ClientMs: ping.ClientMs, BoardMs: now})
	_ = s.sendTypedLocked(protocol.TypePong, hdr.Seq, now, pong)
}

func (s *Server) sendControlAckLocked(hdr protocol.Header, status uint8, now uint32) {
	ack := protocol.EncodeAck(protocol.Ack{
		Version: protocol.AckVersion,
		RefType: uint8(protocol.TypeControl),
		Status:  status,
		RefSeq:  hdr.Seq,
	})
	_ = s.sendTypedLocked(protocol.TypeAck, hdr.Seq, now, ack)
}

func (s *Server) sendConfigAckLocked(hdr protocol.Header, status uint8, now uint32) {
	ack := protocol.EncodeAck(protocol.Ack{
		Version: protocol.AckVersion,
		RefType: uint8(protocol.TypeConfig),
		Status:  status,
		RefSeq:  hdr.Seq,
	})
	_ = s.sendTypedLocked(protocol.TypeAck, hdr.Seq, now, ack)
}

func (s *Server) handleControlLocked(hdr protocol.Header, payload []byte, from *net.UDPAddr, now uint32) {
	cmd, err := protocol.DecodeControl(payload)
	if err != nil {
		s.invalidPackets++
		return
	}
	switch cmd {
	case protocol.CmdStart:
		if s.session != hdr.Session || !s.streamActive {
			s.beginSessionLocked(hdr.Session, now)
		}
		s.acceptSourceLocked(from, now)
		s.sendControlAckLocked(hdr, protocol.StatusOK, now)
	case protocol.CmdStop:
		s.acceptSourceLocked(from, now)
		if s.streamActive {
			s.stopStreamLocked(now)
		}
		s.sendControlAckLocked(hdr, protocol.StatusOK, now)
	case protocol.CmdResetDSP:
		s.acceptSourceLocked(from, now)
		if !s.streamActive {
			s.sendControlAckLocked(hdr, protocol.StatusNoStream, now)
			break
		}
		if !s.dspClean {
			s.resetDSPLocked()
			s.dspClean = true
		}
		s.sendControlAckLocked(hdr, protocol.StatusOK, now)
	}
	s.updateLEDsLocked()
}

// rememberConfigLocked caches the ACK for a CONFIG request so retransmissions
// of the same request replay it instead of being applied again.
func (s *Server) rememberConfigLocked(hdr protocol.Header, payload []byte, status uint8) {
	if cap(s.lastCfgPayload) < len(payload) {
		s.lastCfgPayload = make([]byte, 0, len(payload))
	}
	s.lastCfgPayload = append(s.lastCfgPayload[:0], payload...)
	s.lastCfgSeq = hdr.Seq
	s.lastCfgStatus = status
	s.lastCfgSession = hdr.Session
	s.hasLastCfg = true
}

func (s *Server) handleConfigLocked(hdr protocol.Header, payload []byte, now uint32) {
	if s.hasLastCfg && hdr.Session == s.session && hdr.Session == s.lastCfgSession &&
		hdr.Seq == s.lastCfgSeq && bytes.Equal(payload, s.lastCfgPayload) {
		s.sendConfigAckLocked(hdr, s.lastCfgStatus, now)
		return
	}
	cfg, err := protocol.DecodeConfig(payload)
	if err != nil {
		status := protocol.StatusCode(err)
		s.lastConfigError = status
		s.rememberConfigLocked(hdr, payload, status)
		s.sendConfigAckLocked(hdr, status, now)
		s.updateLEDsLocked()
		return
	}
	reject := func(status uint8) {
		s.lastConfigError = status
		s.rememberConfigLocked(hdr, payload, status)
		s.sendConfigAckLocked(hdr, status, now)
		s.updateLEDsLocked()
	}
	if cfg.NoiseLearn && !s.streamActive {
		reject(protocol.StatusNoStream)
		return
	}
	if cfg.DenoiseEnabled && !s.noiseReady {
		reject(protocol.StatusNoNoiseProfile)
		return
	}
	if cfg.ASREnabled && !s.asrReady() {
		reject(protocol.StatusASRUnavailable)
		return
	}
	old := s.cfg
	s.cfg = cfg
	s.cfg.NoiseLearn = false
	s.cfgSeq = hdr.Seq

	// Rebuild the biquad chain, keeping the session's clipping total.
	s.clipBase += s.chain.Clipped()
	s.chain = newChainFromConfig(cfg)

	if cfg.VocalEnabled && !old.VocalEnabled {
		s.vocal.Reset()
	}
	if cfg.VocalEnabled != old.VocalEnabled {
		s.denoise.ResetSmoothing()
	}
	s.syncHWConfigLocked()
	if cfg.NoiseLearn {
		s.startNoiseLearningLocked()
	}
	tapAffected := cfg.ASREnabled != old.ASREnabled ||
		cfg.ASRVocalSource != old.ASRVocalSource ||
		(cfg.ASRVocalSource && cfg.VocalEnabled != old.VocalEnabled)
	if tapAffected {
		s.resetASRTapLocked(false)
	}
	if cfg.VocalEnabled != old.VocalEnabled || cfg.ASRVocalSource != old.ASRVocalSource || cfg.ASREnabled != old.ASREnabled {
		s.resetASRVocalPathLocked()
	}
	if !cfg.ASREnabled {
		s.asrError = false
	}
	// A successful CONFIG ACK clears attention flags per contract.
	s.lastConfigError = 0
	s.asrError = false
	s.dspClean = false
	s.rememberConfigLocked(hdr, payload, protocol.StatusOK)
	s.sendConfigAckLocked(hdr, protocol.StatusOK, now)
	s.updateLEDsLocked()
}

func newChainFromConfig(cfg protocol.Config) *dsp.Chain {
	specs := make([]dsp.StageSpec, 0, len(cfg.Stages))
	for _, st := range cfg.Stages {
		if !st.Enabled {
			continue
		}
		specs = append(specs, dsp.StageSpec{
			Type:   dsp.FilterType(st.Type),
			FcHz:   float64(st.FcHz),
			Q:      float64(st.Q),
			GainDB: float64(st.GainDB),
		})
	}
	return dsp.NewChain(specs)
}

func hasEnabledStage(cfg protocol.Config) bool {
	for _, st := range cfg.Stages {
		if st.Enabled {
			return true
		}
	}
	return false
}

func (s *Server) startNoiseLearningLocked() {
	s.noiseReady = false
	s.noiseLearn = true
	s.learnCount = 0
	s.denoise.ResetProfile()
	s.denoise.ResetSmoothing()
	s.asrDenoise.ResetProfile()
	s.asrDenoise.ResetSmoothing()
	if s.hwActive {
		if err := s.opt.HW.StartNoiseLearn(); err != nil {
			s.fallbackToCPULocked("noise learn start: " + err.Error())
		}
	}
}

func (s *Server) cancelNoiseLearningLocked() {
	if s.noiseLearn {
		s.noiseLearn = false
		s.learnCount = 0
		s.noiseReady = false
		s.denoise.ResetProfile()
		s.asrDenoise.ResetProfile()
	}
}

func (s *Server) finishNoiseLearningLocked() bool {
	if !s.denoise.FinishLearning() {
		s.noiseLearn = false
		s.learnCount = 0
		return false
	}
	s.noiseLearn = false
	s.learnCount = 0
	s.noiseReady = true
	if prof := s.denoise.Profile(); len(prof[0]) > 0 {
		_ = s.asrDenoise.SetProfile(prof)
	}
	s.lastConfigError = 0 // recovered state clears attention
	return true
}

func (s *Server) beginSessionLocked(session uint32, now uint32) {
	s.session = session
	s.streamActive = true
	s.lastAudioMs = now
	s.outputSeq = 0
	s.inputFrames = 0
	s.outputFrames = 0
	s.nextSeq = 0
	s.pending = make(map[uint32][]int16)
	s.hasGap = false
	s.gapStartMs = 0
	s.rxAudioPackets = 0
	s.rxLost = 0
	s.rxReordered = 0
	s.duplicates = 0
	s.late = 0
	s.txDropped = 0
	s.txAudioPackets = 0
	s.clipBase = 0
	s.chain = newChainFromConfig(s.cfg)
	s.stft.Reset()
	s.vocal.Reset()
	s.denoise.ResetProfile()
	s.denoise.ResetSmoothing()
	s.noiseReady = false
	s.noiseLearn = false
	s.learnCount = 0
	s.asrError = false
	s.fifoL = fillLatency(s.fifoL, s.stft.Latency())
	s.fifoR = fillLatency(s.fifoR, s.stft.Latency())
	s.spectrum.Reset()
	s.procPos = 0
	s.procCount = 0
	s.hasLastCfg = false
	s.dspClean = false
	s.resetASRVocalPathLocked()
	s.resetASRTapLocked(true)
	s.hwActive = false
	s.hwSpectrumValid = false
	if s.cfg.HWAccel && s.opt.HW != nil {
		if !s.opt.HW.Ready() {
			s.opt.HW.Reprobe()
		}
		if s.opt.HW.Ready() {
			s.startHWHardwareLocked()
		}
	}
	s.updateLEDsLocked()
}

func (s *Server) stopStreamLocked(now uint32) {
	if !s.streamActive {
		return
	}
	s.streamActive = false
	s.pending = make(map[uint32][]int16)
	s.hasGap = false
	s.hasLastCfg = false
	s.dspClean = false
	s.hwActive = false
	s.hwSpectrumValid = false
	s.cancelNoiseLearningLocked()
	s.asrGen++ // discard in-flight ASR results for the stopped stream
	s.updateLEDsLocked()
}

func (s *Server) resetDSPLocked() {
	s.clipBase += s.chain.Clipped()
	s.chain = newChainFromConfig(s.cfg)
	s.stft.Reset()
	s.vocal.Reset()
	s.denoise.ResetSmoothing()
	s.fifoL = fillLatency(s.fifoL, s.stft.Latency())
	s.fifoR = fillLatency(s.fifoR, s.stft.Latency())
	s.spectrum.Reset()
	s.resetASRVocalPathLocked()
	s.resetASRTapLocked(false)
	if s.hwActive {
		if err := s.opt.HW.BeginSession(s.cfg); err != nil {
			s.fallbackToCPULocked("dsp reset: " + err.Error())
			return
		}
		s.hwSpectrumValid = false
		// The hardware soft reset clears the learned noise profile; restart
		// learning so denoise stays available.
		if s.noiseLearn || (s.cfg.DenoiseEnabled && s.noiseReady) {
			s.noiseReady = false
			s.noiseLearn = true
			s.learnCount = 0
			s.denoise.ResetProfile()
			s.asrDenoise.ResetProfile()
			if err := s.opt.HW.StartNoiseLearn(); err != nil {
				s.fallbackToCPULocked("noise learn restart: " + err.Error())
			}
		}
	}
}

// hwAvailableLocked reports whether the hardware backend is probed and not
// faulted. Reprobe is done by callers when a new CONFIG requests HW accel.
func (s *Server) hwAvailableLocked() bool {
	return s.opt.HW != nil && s.opt.HW.Ready()
}

// startHWHardwareLocked begins a hardware DSP session for the current stream.
// On failure the CPU path stays active and the error is logged.
func (s *Server) startHWHardwareLocked() bool {
	if s.opt.HW == nil {
		return false
	}
	if err := s.opt.HW.BeginSession(s.cfg); err != nil {
		s.logf("hw dsp: begin session failed: %v; using CPU DSP", err)
		s.hwActive = false
		s.hwSpectrumValid = false
		return false
	}
	s.hwActive = true
	s.hwSpectrumValid = false
	// A hardware soft reset clears the learned noise profile. If the CPU
	// session already had a profile and denoise is enabled, relearn on the
	// hardware so denoise stays active after the switch.
	if s.cfg.DenoiseEnabled && s.noiseReady {
		if err := s.opt.HW.StartNoiseLearn(); err != nil {
			s.fallbackToCPULocked("noise learn restarted on switch: " + err.Error())
			return false
		}
		s.noiseReady = false
		s.noiseLearn = true
		s.learnCount = 0
	}
	return true
}

// syncHWConfigLocked reconciles the active processing path with s.cfg after a
// CONFIG was accepted. Any hardware failure falls back to the CPU chain.
func (s *Server) syncHWConfigLocked() {
	if s.opt.HW == nil {
		s.hwActive = false
		return
	}
	// Probe at CONFIG time: a faulted device gets one Reprobe attempt.
	if s.cfg.HWAccel && !s.opt.HW.Ready() {
		s.opt.HW.Reprobe()
	}
	wantHW := s.cfg.HWAccel && s.opt.HW.Ready()
	switch {
	case wantHW && !s.hwActive && s.streamActive:
		s.startHWHardwareLocked()
	case wantHW && s.hwActive:
		if err := s.opt.HW.ApplyConfig(s.cfg); err != nil {
			s.fallbackToCPULocked("apply config: " + err.Error())
		}
	case !wantHW && s.hwActive:
		s.fallbackToCPULocked("hardware acceleration disabled or unavailable")
	}
}

// fallbackToCPULocked switches the current session from the hardware path to
// the existing CPU DSP chain. Playback continues with the next block; the CPU
// chain restarts cleanly (512-frame latency FIFO prefilled). A noise profile
// learned on hardware is not readable by the CPU denoiser, so denoise learning
// restarts transparently when it was active.
func (s *Server) fallbackToCPULocked(reason string) {
	if !s.hwActive {
		return
	}
	s.logf("hw dsp fallback to CPU: %s", reason)
	s.hwActive = false
	s.hwSpectrumValid = false

	s.clipBase += s.chain.Clipped()
	s.chain = newChainFromConfig(s.cfg)
	s.stft.Reset()
	s.vocal.Reset()
	s.denoise.ResetSmoothing()
	s.fifoL = fillLatency(s.fifoL, s.stft.Latency())
	s.fifoR = fillLatency(s.fifoR, s.stft.Latency())
	s.spectrum.Reset()
	s.resetASRVocalPathLocked()
	if s.cfg.DenoiseEnabled && s.noiseReady {
		s.noiseReady = false
		s.noiseLearn = true
		s.learnCount = 0
		s.denoise.ResetProfile()
		s.asrDenoise.ResetProfile()
	} else if s.noiseLearn {
		s.learnCount = 0
		s.denoise.ResetProfile()
		s.asrDenoise.ResetProfile()
	}
}

func (s *Server) handleAudioLocked(hdr protocol.Header, payload []byte, now uint32) {
	if err := protocol.ValidateAudioPayload(payload); err != nil {
		s.invalidPackets++
		return
	}
	s.rxAudioPackets++
	s.lastAudioMs = now
	data := decodeAudio(payload)
	s.enqueueAudioLocked(hdr.Seq, data, now)
}

func decodeAudio(payload []byte) []int16 {
	out := make([]int16, audioBlockSamples)
	for i := range out {
		out[i] = int16(payload[2*i]) | int16(payload[2*i+1])<<8
	}
	return out
}

func encodeAudio(dst []byte, pcm []int16) {
	for i, v := range pcm {
		dst[2*i] = byte(uint16(v))
		dst[2*i+1] = byte(uint16(v) >> 8)
	}
}

// enqueueAudioLocked implements the 3-packet (15 ms) reorder window with
// silence fill and loss/reorder counters.
func (s *Server) enqueueAudioLocked(seq uint32, data []int16, now uint32) {
	if seq < s.nextSeq {
		if s.nextSeq-seq >= reorderWindow {
			s.late++
		} else {
			s.duplicates++
		}
		return
	}
	if seq >= s.nextSeq+reorderWindow {
		// Gap exceeds the window: fill missing blocks with silence now, then
		// process this packet.
		for s.nextSeq < seq {
			if d, ok := s.pending[s.nextSeq]; ok {
				delete(s.pending, s.nextSeq)
				s.processInputBlockLocked(d, now)
			} else {
				s.rxLost++
				s.processInputBlockLocked(s.silence, now)
			}
			s.nextSeq++
		}
		if len(s.pending) > 0 {
			// Remaining pending entries are all below seq and were handled;
			// clear any stragglers (should not happen).
			s.pending = make(map[uint32][]int16)
		}
		s.processInputBlockLocked(data, now)
		s.nextSeq = seq + 1
		s.hasGap = false
		return
	}
	if _, dup := s.pending[seq]; dup {
		s.duplicates++
		return
	}
	if seq == s.nextSeq {
		s.processInputBlockLocked(data, now)
		s.nextSeq++
		for {
			d, ok := s.pending[s.nextSeq]
			if !ok {
				break
			}
			delete(s.pending, s.nextSeq)
			s.processInputBlockLocked(d, now)
			s.nextSeq++
		}
		if len(s.pending) == 0 {
			s.hasGap = false
		} else if !s.hasGap {
			s.hasGap = true
			s.gapStartMs = now
		}
		return
	}
	// nextSeq < seq < nextSeq+window: buffer and count as reordered.
	s.pending[seq] = data
	s.rxReordered++
	if !s.hasGap {
		s.hasGap = true
		s.gapStartMs = now
	}
}

func (s *Server) flushGapTimeoutLocked(now uint32) {
	if len(s.pending) == 0 {
		s.hasGap = false
		return
	}
	var maxSeq uint32
	first := true
	for seq := range s.pending {
		if first || seq > maxSeq {
			maxSeq = seq
			first = false
		}
	}
	for s.nextSeq <= maxSeq {
		if d, ok := s.pending[s.nextSeq]; ok {
			delete(s.pending, s.nextSeq)
			s.processInputBlockLocked(d, now)
		} else {
			s.rxLost++
			s.processInputBlockLocked(s.silence, now)
		}
		s.nextSeq++
	}
	s.hasGap = false
}

// Tick advances timers: reorder timeout, stream timeout, periodic STATUS and
// SPECTRUM. nowMs is the monotonic board clock.
func (s *Server) Tick(nowMs uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.streamActive && nowMs-s.lastAudioMs >= streamTimeoutMs {
		s.logf("stream timeout after %d ms; stopping", nowMs-s.lastAudioMs)
		s.stopStreamLocked(nowMs)
	}
	if s.hasGap && len(s.pending) > 0 && nowMs-s.gapStartMs >= reorderTimeoutMs {
		s.flushGapTimeoutLocked(nowMs)
	}
	if s.hasLast {
		if due(&s.nextStatusMs, statusIntervalMs, nowMs) {
			s.sendStatusLocked(nowMs)
		}
		if due(&s.nextSpectrumMs, spectrumIntervalMs, nowMs) {
			s.sendSpectrumLocked(nowMs)
		}
	}
	s.updateLEDsLocked()
}

func due(next *uint32, interval, now uint32) bool {
	if now < *next {
		return false
	}
	*next += ((now-*next)/interval + 1) * interval
	return true
}

func (s *Server) sendStatusLocked(now uint32) {
	status := s.buildStatusLocked(now)
	payload := protocol.EncodeStatus(status)
	_ = s.sendTypedLocked(protocol.TypeStatus, s.statusSeq, now, payload)
	s.statusSeq++
}

func (s *Server) buildStatusLocked(now uint32) protocol.Status {
	var flags uint32
	if s.PLReady() {
		flags |= protocol.FlagPLReady
	}
	if s.noiseReady {
		flags |= protocol.FlagNoiseReady
	}
	if s.noiseLearn {
		flags |= protocol.FlagNoiseLearning
	}
	if s.asrReady() {
		flags |= protocol.FlagASRReady
	}
	if s.streamActive {
		flags |= protocol.FlagStreamActive
	}
	if s.cfg.DenoiseEnabled && s.noiseReady {
		flags |= protocol.FlagDenoiseActive
	}
	if s.cfg.VocalEnabled {
		flags |= protocol.FlagVocalActive
	}
	if s.cfg.ASREnabled && s.asrReady() {
		flags |= protocol.FlagASRActive
	}
	if s.hwAvailableLocked() {
		flags |= protocol.FlagHWReady
	}
	if s.hwActive {
		flags |= protocol.FlagHWActive
	}
	return protocol.Status{
		UptimeMs:        now,
		Session:         s.session,
		RxAudioPackets:  s.rxAudioPackets,
		RxLost:          s.rxLost,
		RxReordered:     s.rxReordered,
		TxAudioPackets:  s.txAudioPackets,
		TxDropped:       s.txDropped,
		ProcessingUsAvg: s.procAvg(),
		ProcessingUsMax: s.procMax(),
		ClippedSamples:  uint32(s.clipBase + s.chain.Clipped()),
		Flags:           flags,
		ConfigSeq:       s.cfgSeq,
		ModelVersion:    0,
	}
}

func (s *Server) sendSpectrumLocked(now uint32) {
	var mags []uint16
	if s.hwActive && s.opt.HW != nil {
		// Spectrum is telemetry: a failed or still-changing snapshot read must
		// not drop the audio path to CPU. Fall through to the CPU analyzer
		// bins (kept warm by processHWBlockLocked) for this packet instead.
		if seq, changed, err := s.opt.HW.ReadSpectrum(s.hwSpectrum[:]); err == nil {
			if changed {
				s.hwSpectrumSeq = seq
				s.hwSpectrumValid = true
			}
			if s.hwSpectrumValid {
				mags = s.hwSpectrum[:]
			}
		}
	}
	if mags == nil {
		mags = s.spectrum.Magnitudes(nil)
	}
	payload, err := protocol.EncodeSpectrum(s.outputFrames, mags)
	if err != nil {
		return
	}
	_ = s.sendTypedLocked(protocol.TypeSpectrum, s.spectrumSeq, now, payload)
	s.spectrumSeq++
}

func (s *Server) recordProcLocked(us uint32) {
	s.procRing[s.procPos] = us
	s.procPos++
	if s.procPos == procWindow {
		s.procPos = 0
	}
	if s.procCount < procWindow {
		s.procCount++
	}
}

func (s *Server) procAvg() uint32 {
	if s.procCount == 0 {
		return 0
	}
	var sum uint64
	for i := range s.procCount {
		sum += uint64(s.procRing[i])
	}
	return uint32(sum / uint64(s.procCount))
}

func (s *Server) procMax() uint32 {
	var max uint32
	for i := range s.procCount {
		if s.procRing[i] > max {
			max = s.procRing[i]
		}
	}
	return max
}

func (s *Server) ledBitsLocked() uint8 {
	return pl.LEDBits(pl.LEDState{
		StreamActive:      s.streamActive,
		HasEnabledEQStage: hasEnabledStage(s.cfg),
		VocalEnabled:      s.cfg.VocalEnabled,
		DenoiseEnabled:    s.cfg.DenoiseEnabled,
		NoiseReady:        s.noiseReady,
		ASREnabled:        s.cfg.ASREnabled,
		ASRReady:          s.asrReady(),
		LastConfigError:   s.lastConfigError,
		ASRError:          s.asrError,
	})
}

func (s *Server) updateLEDsLocked() {
	bits := s.ledBitsLocked()
	if bits == s.ledWritten {
		return
	}
	s.ledWritten = bits
	if dev := s.opt.PL; dev != nil && dev.Ready() {
		if err := dev.WriteLEDs(bits); err != nil {
			s.logf("pl: WriteLEDs(0x%x): %v", bits, err)
		}
	}
}
