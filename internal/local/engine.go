// Package local implements the PC-only playback mode: decoded 48 kHz stereo
// blocks are processed in-process with the same DSP chain as the board daemon
// (STFT vocal extraction, spectral-subtraction denoise, biquad EQ, spectrum)
// and sent straight to the Windows audio output; subtitles come from calling
// the local ASR HTTP service directly. No board or UDP traffic is involved.
package local

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/userzbb/undergraduate_design/internal/asr"
	"github.com/userzbb/undergraduate_design/internal/client"
	"github.com/userzbb/undergraduate_design/internal/dsp"
	"github.com/userzbb/undergraduate_design/internal/protocol"
)

const (
	blockFrames      = protocol.AudioFrames // 240
	blockSamples     = blockFrames * 2
	blockBytes       = protocol.AudioBytes // 960
	stftSize         = 512
	stftHop          = 128
	noiseLearnFrames = 375 // 1 s at 48 kHz with hop 128
	endZeroBlocks    = 6   // 30 ms of silence to flush the STFT/player
	// Rolling recognition: a 10 s window every 2 s (overlap 8 s) gives Whisper
	// enough context for complete sentences; the rolling merge below removes
	// the repeated overlap so history does not fill with duplicates.
	asrWindowFrames   = 480000 // 10 s at 48 kHz
	asrStepFrames     = 96000  // 2 s at 48 kHz
	asrWindowMs       = 10000
	asrFramesPerMs    = 48
	asrHistoryMax     = 20
	asrLiveMaxRunes   = 96
	asrRollMaxRunes   = 600
	asrRollKeepRunes  = 300
	asrRecentKeyMax   = 32
	procWindow        = 200
	defaultTickPeriod = 5 * time.Millisecond
)

// Options configures a local Engine.
type Options struct {
	// Output receives each processed 48 kHz stereo S16LE block (960 bytes),
	// typically audio.Player.WriteBlock. A nil sink discards the audio.
	Output func(block []byte) error
	// Tick is the block pacing period. Zero uses the real-time 5 ms block
	// period; tests may pass a shorter period to run faster than real time.
	Tick time.Duration
	// NowMs is an optional millisecond clock; nil counts from construction.
	NowMs func() uint32
}

// Engine runs one local playback session at a time.
type Engine struct {
	mu sync.Mutex

	out   func([]byte) error
	tick  time.Duration
	nowFn func() uint32

	asrClient *asr.Client
	asrReady  bool

	phase         string
	paused        bool
	session       uint32
	input         [][]byte
	inputIndex    int
	zeroRemaining int
	stopCh        chan struct{}
	doneCh        chan struct{}

	cfg           protocol.Config
	nextConfigSeq uint32
	ackedSeq      uint32
	lastAck       client.AckInfo
	haveAck       bool

	stft         *dsp.StereoSTFT
	vocal        *dsp.VocalExtractor
	denoise      *dsp.DenoiseProcessor
	spectrum     *dsp.SpectrumAnalyzer
	chain        *dsp.Chain
	asrStft      *dsp.StereoSTFT
	asrVocal     *dsp.VocalExtractor
	asrDenoise   *dsp.DenoiseProcessor
	fifoL, fifoR []float64
	asrFifoL     []float64
	asrFifoR     []float64
	noiseReady   bool
	noiseLearn   bool
	learnCount   int
	clipBase     uint64
	spectrumBuf  []uint16
	spectrumIdx  uint32
	haveSpectrum bool
	procSum      uint64
	procCount    int
	procMax      uint32
	packets      uint32
	dataBlocks   uint32
	zeroBlocks   uint32
	underruns    uint32
	sendErrors   uint32
	estimatedMs  float64
	frames       int // input frames consumed in this session
	levels       client.Levels
	lastErr      string

	asrGen          uint64
	asrTap          []int16
	asrTapPos       int
	asrTapCount     int
	asrTapFrames    int
	asrTapStart     int
	asrNextAtFrames int
	asrResultSeq    uint32
	asr             client.ASRRecord
	haveASR         bool
	asrHistory      []client.ASRRecord
	asrError        bool
	rollText        string   // merged transcript used as merge context for the next window
	emittedText     string   // prefix of rollText already finalized as history records
	liveSeq         uint32   // ResultSeq of the live (trailing fragment) caption, 0 if none
	liveStartMs     uint32   // window start of the live caption
	recentFinalKeys []string // token keys of recently finalized sentences (duplicate guard)

	blkL, blkR       []float64
	preL, preR       []float64
	asrPreL, asrPreR []float64
	asrMono          []int16
	outPCM           []int16
	outBytes         []byte
	inPCM            []int16
	zeroBytes        []byte
	tapBytes         []byte
}

// New creates a local engine with the DSP chain initialised for bypass.
func New(opts Options) (*Engine, error) {
	stft, err := dsp.NewStereoSTFT(stftSize, stftHop)
	if err != nil {
		return nil, err
	}
	asrStft, err := dsp.NewStereoSTFT(stftSize, stftHop)
	if err != nil {
		return nil, err
	}
	tick := opts.Tick
	if tick <= 0 {
		tick = defaultTickPeriod
	}
	start := time.Now()
	nowFn := opts.NowMs
	if nowFn == nil {
		nowFn = func() uint32 { return uint32(time.Since(start).Milliseconds()) }
	}
	e := &Engine{
		out:         opts.Output,
		tick:        tick,
		nowFn:       nowFn,
		phase:       client.PhaseIdle,
		cfg:         protocol.DefaultConfig(),
		stft:        stft,
		vocal:       dsp.NewVocalExtractor(stftSize),
		denoise:     dsp.NewDenoiseProcessor(stftSize),
		spectrum:    dsp.NewSpectrumAnalyzer(),
		chain:       dsp.NewChain(nil),
		asrStft:     asrStft,
		asrVocal:    dsp.NewVocalExtractor(stftSize),
		asrDenoise:  dsp.NewDenoiseProcessor(stftSize),
		asrTap:      make([]int16, asrWindowFrames*2),
		spectrumBuf: make([]uint16, protocol.SpectrumBins),
		blkL:        make([]float64, blockFrames),
		blkR:        make([]float64, blockFrames),
		preL:        make([]float64, blockFrames),
		preR:        make([]float64, blockFrames),
		asrPreL:     make([]float64, blockFrames),
		asrPreR:     make([]float64, blockFrames),
		asrMono:     make([]int16, blockFrames),
		outPCM:      make([]int16, blockSamples),
		outBytes:    make([]byte, blockBytes),
		inPCM:       make([]int16, blockSamples),
		zeroBytes:   make([]byte, blockBytes),
		estimatedMs: float64(stftSize) / asrFramesPerMs,
	}
	e.fifoL = fillLatency(e.fifoL, stft.Latency())
	e.fifoR = fillLatency(e.fifoR, stft.Latency())
	e.asrFifoL = fillLatency(e.asrFifoL, asrStft.Latency())
	e.asrFifoR = fillLatency(e.asrFifoR, asrStft.Latency())
	e.resetASRTapLocked()
	return e, nil
}

func fillLatency(buf []float64, n int) []float64 {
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

// SetOutput replaces the sink that receives processed 960-byte blocks.
func (e *Engine) SetOutput(out func(block []byte) error) {
	e.mu.Lock()
	e.out = out
	e.mu.Unlock()
}

// SetASR swaps the ASR client and readiness flag (health check result).
func (e *Engine) SetASR(c *asr.Client, ready bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	was := e.asrReadyLocked()
	e.asrClient = c
	e.asrReady = ready && c != nil && c.Configured()
	if e.asrReadyLocked() != was {
		e.resetASRTapLocked()
	}
}

func (e *Engine) asrReadyLocked() bool {
	return e.asrReady && e.asrClient != nil && e.asrClient.Configured()
}

func (e *Engine) activeLocked() bool {
	return e.phase == client.PhaseStreaming || e.phase == client.PhasePaused || e.phase == client.PhaseFinishing
}

// Start begins a new local session from the given 960-byte blocks.
func (e *Engine) Start(blocks [][]byte) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(blocks) == 0 {
		return errors.New("请先选择音频文件")
	}
	if e.activeLocked() {
		return errors.New("正在播放中，请先停止")
	}
	e.session++
	e.input = blocks
	e.inputIndex = 0
	e.zeroRemaining = 0
	e.frames = 0
	e.packets = 0
	e.dataBlocks = 0
	e.zeroBlocks = 0
	e.underruns = 0
	e.sendErrors = 0
	e.lastErr = ""
	e.procSum = 0
	e.procCount = 0
	e.procMax = 0
	e.levels = client.Levels{}
	e.haveSpectrum = false
	e.spectrumIdx = 0
	e.spectrum.Reset()
	e.haveASR = false
	e.asr = client.ASRRecord{}
	e.asrHistory = nil
	e.asrResultSeq = 0
	e.asrError = false
	// A new session always starts on a clean DSP state; the board resets the
	// noise profile on session start as well, so denoise must be re-learned.
	e.cfg.DenoiseEnabled = false
	e.cfg.NoiseLearn = false
	e.noiseReady = false
	e.noiseLearn = false
	e.learnCount = 0
	e.clipBase = 0
	e.chain = newChainFromConfig(e.cfg)
	e.stft.Reset()
	e.vocal.Reset()
	e.denoise.ResetProfile()
	e.denoise.ResetSmoothing()
	e.spectrum.Reset()
	e.fifoL = fillLatency(e.fifoL, e.stft.Latency())
	e.fifoR = fillLatency(e.fifoR, e.stft.Latency())
	e.resetASRVocalPathLocked()
	e.resetASRTapLocked()
	e.paused = false
	e.phase = client.PhaseStreaming
	e.stopCh = make(chan struct{})
	e.doneCh = make(chan struct{})
	go e.runLoop(e.stopCh, e.doneCh)
	return nil
}

// Pause freezes block processing without ending the session.
func (e *Engine) Pause() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.phase != client.PhaseStreaming {
		return errors.New("当前未在播放")
	}
	e.phase = client.PhasePaused
	e.paused = true
	e.levels = client.Levels{}
	return nil
}

// Resume continues a paused session.
func (e *Engine) Resume() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.phase != client.PhasePaused {
		return errors.New("当前未在播放")
	}
	e.phase = client.PhaseStreaming
	e.paused = false
	return nil
}

// Stop ends the session and waits for the processing goroutine to exit.
func (e *Engine) Stop() {
	e.mu.Lock()
	ch := e.stopCh
	e.stopCh = nil
	if ch != nil {
		close(ch)
	}
	done := e.doneCh
	e.mu.Unlock()
	if done != nil {
		<-done
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.phase = client.PhaseIdle
	e.paused = false
	e.zeroRemaining = 0
	e.noiseLearn = false
	e.learnCount = 0
	e.asrGen++
	e.levels = client.Levels{}
	e.doneCh = nil
}

// ApplyConfig validates and applies a configuration to the running session.
// Like the board, a rejected configuration keeps the previous one active.
func (e *Engine) ApplyConfig(cfg protocol.Config) (uint32, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if cfg.Version == 0 {
		cfg.Version = protocol.ConfigVersion
	}
	if err := protocol.ValidateConfig(cfg); err != nil {
		return 0, err
	}
	if !e.activeLocked() {
		return 0, errors.New("当前未在播放，无法应用配置")
	}
	if cfg.DenoiseEnabled && !e.noiseReady {
		e.nextConfigSeq++
		e.recordRejectedAckLocked(e.nextConfigSeq, protocol.StatusNoNoiseProfile, "噪声谱尚未学习")
		return e.nextConfigSeq, errors.New("噪声谱尚未学习：请先播放并点击“学习噪声”")
	}
	// ASR is optional and must never block EQ, vocal extraction, denoise or
	// playback: when the ASR service is not ready the rest of the config
	// applies normally and ASR simply stays off until it is applied again
	// with a ready service.
	if cfg.ASREnabled && !e.asrReadyLocked() {
		cfg.ASREnabled = false
	}
	prev := e.cfg
	e.cfg = cloneConfig(cfg)
	e.cfg.NoiseLearn = false
	e.clipBase += e.chain.Clipped()
	e.chain = newChainFromConfig(e.cfg)
	if prev.VocalEnabled != cfg.VocalEnabled || prev.ASRVocalSource != cfg.ASRVocalSource || prev.ASREnabled != cfg.ASREnabled {
		e.resetASRVocalPathLocked()
		e.resetASRTapLocked()
	}
	if !cfg.ASREnabled {
		e.asrError = false
	}
	e.nextConfigSeq++
	seq := e.nextConfigSeq
	e.ackedSeq = seq
	e.lastAck = client.AckInfo{
		RefType: uint8(protocol.TypeConfig),
		RefSeq:  seq,
		Status:  protocol.StatusOK,
		OK:      true,
		Message: "ok",
		AtMs:    e.nowFn(),
	}
	e.haveAck = true
	e.lastErr = ""
	return seq, nil
}

func (e *Engine) recordRejectedAckLocked(seq uint32, status uint8, msg string) {
	e.lastAck = client.AckInfo{
		RefType: uint8(protocol.TypeConfig),
		RefSeq:  seq,
		Status:  status,
		OK:      false,
		Message: msg,
		AtMs:    e.nowFn(),
	}
	e.haveAck = true
}

// LearnNoise starts the 1 s noise-profile learning pulse on the active stream.
func (e *Engine) LearnNoise() (uint32, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.activeLocked() {
		return 0, errors.New("请先开始播放再学习噪声")
	}
	if e.noiseLearn {
		return 0, errors.New("噪声学习已在进行中")
	}
	e.noiseLearn = true
	e.learnCount = 0
	e.nextConfigSeq++
	seq := e.nextConfigSeq
	e.ackedSeq = seq
	e.lastAck = client.AckInfo{
		RefType: uint8(protocol.TypeConfig),
		RefSeq:  seq,
		Status:  protocol.StatusOK,
		OK:      true,
		Message: "ok",
		AtMs:    e.nowFn(),
	}
	e.haveAck = true
	return seq, nil
}

func (e *Engine) resetASRVocalPathLocked() {
	e.asrStft.Reset()
	e.asrVocal.Reset()
	e.asrDenoise.ResetSmoothing()
	e.asrDenoise.ResetProfile()
	if e.noiseReady {
		if prof := e.denoise.Profile(); len(prof[0]) > 0 {
			_ = e.asrDenoise.SetProfile(prof)
		}
	}
	e.asrFifoL = fillLatency(e.asrFifoL, e.asrStft.Latency())
	e.asrFifoR = fillLatency(e.asrFifoR, e.asrStft.Latency())
}

func (e *Engine) resetASRTapLocked() {
	e.asrGen++
	e.asrTapPos = 0
	e.asrTapCount = 0
	e.asrTapFrames = 0
	e.asrTapStart = e.frames
	e.asrNextAtFrames = asrWindowFrames
	e.rollText = ""
	e.emittedText = ""
	e.liveSeq = 0
	e.liveStartMs = 0
	e.recentFinalKeys = e.recentFinalKeys[:0]
}

func (e *Engine) runLoop(stopCh chan struct{}, doneCh chan struct{}) {
	defer close(doneCh)
	ticker := time.NewTicker(e.tick)
	defer ticker.Stop()
	for {
		select {
		case <-stopCh:
			return
		case <-ticker.C:
			e.mu.Lock()
			if e.stopCh != stopCh {
				e.mu.Unlock()
				return
			}
			switch e.phase {
			case client.PhaseStreaming:
				e.tickStreamingLocked()
			case client.PhaseFinishing:
				e.tickFinishingLocked()
			case client.PhasePaused:
				// frozen: no processing while paused
			default:
				e.mu.Unlock()
				return
			}
			finished := e.phase == client.PhaseFinished
			e.mu.Unlock()
			if finished {
				return
			}
		}
	}
}

func (e *Engine) tickStreamingLocked() {
	if e.inputIndex >= len(e.input) {
		e.phase = client.PhaseFinishing
		e.zeroRemaining = endZeroBlocks
		return
	}
	block := e.input[e.inputIndex]
	e.inputIndex++
	e.processBlockLocked(block, false)
	if e.inputIndex >= len(e.input) {
		e.phase = client.PhaseFinishing
		e.zeroRemaining = endZeroBlocks
	}
}

func (e *Engine) tickFinishingLocked() {
	if e.zeroRemaining <= 0 {
		e.finishSessionLocked()
		return
	}
	e.zeroRemaining--
	e.processBlockLocked(e.zeroBytes, true)
	if e.zeroRemaining == 0 {
		e.finishSessionLocked()
	}
}

func (e *Engine) finishSessionLocked() {
	e.phase = client.PhaseFinished
	e.paused = false
	e.noiseLearn = false
	e.asrGen++
	e.levels = client.Levels{}
}

func (e *Engine) processBlockLocked(block []byte, zero bool) {
	started := time.Now()
	for i := range blockSamples {
		e.inPCM[i] = int16(binary.LittleEndian.Uint16(block[2*i : 2*i+2]))
	}
	for i := range blockFrames {
		e.blkL[i] = float64(e.inPCM[2*i])
		e.blkR[i] = float64(e.inPCM[2*i+1])
	}

	// Main STFT path: vocal (if enabled) -> noise learning / denoise.
	fn := func(lRe, lIm, rRe, rIm []float64) {
		if e.cfg.VocalEnabled {
			e.vocal.ProcessFrame(lRe, lIm, rRe, rIm)
		}
		if e.noiseLearn {
			e.denoise.AccumulateFrame(lRe, lIm, rRe, rIm)
			e.learnCount++
			if e.learnCount >= noiseLearnFrames {
				e.finishNoiseLearningLocked()
			}
		} else if e.cfg.DenoiseEnabled && e.noiseReady {
			e.denoise.ProcessFrame(lRe, lIm, rRe, rIm, e.cfg.DenoiseStrength)
		}
	}
	outL, outR := e.stft.Process(e.blkL, e.blkR, fn)
	e.fifoL = append(e.fifoL, outL...)
	e.fifoR = append(e.fifoR, outR...)
	if len(e.fifoL) < blockFrames {
		e.fifoL = append(e.fifoL, make([]float64, blockFrames-len(e.fifoL))...)
		e.fifoR = append(e.fifoR, make([]float64, blockFrames-len(e.fifoR))...)
	}
	copy(e.preL, e.fifoL[:blockFrames])
	copy(e.preR, e.fifoR[:blockFrames])
	e.dropFIFO(blockFrames)

	// Dedicated ASR vocal/denoise path when vocal playback is off but
	// "filter accompaniment before ASR" is on.
	needVocalOnly := e.cfg.ASREnabled && e.asrReadyLocked() && e.cfg.ASRVocalSource && !e.cfg.VocalEnabled
	if needVocalOnly {
		fn2 := func(lRe, lIm, rRe, rIm []float64) {
			e.asrVocal.ProcessFrame(lRe, lIm, rRe, rIm)
			if e.cfg.DenoiseEnabled && e.noiseReady {
				e.asrDenoise.ProcessFrame(lRe, lIm, rRe, rIm, e.cfg.DenoiseStrength)
			}
		}
		aL, aR := e.asrStft.Process(e.blkL, e.blkR, fn2)
		e.asrFifoL = append(e.asrFifoL, aL...)
		e.asrFifoR = append(e.asrFifoR, aR...)
		if len(e.asrFifoL) < blockFrames {
			e.asrFifoL = append(e.asrFifoL, make([]float64, blockFrames-len(e.asrFifoL))...)
			e.asrFifoR = append(e.asrFifoR, make([]float64, blockFrames-len(e.asrFifoR))...)
		}
		copy(e.asrPreL, e.asrFifoL[:blockFrames])
		copy(e.asrPreR, e.asrFifoR[:blockFrames])
		e.dropASRFIFO(blockFrames)
	}

	// Biquad EQ and final int16 clamp.
	for i := range blockFrames {
		fl, fr := e.chain.ProcessStereoFloat(e.preL[i], e.preR[i])
		e.outPCM[2*i] = e.chain.ClampInt16(fl)
		e.outPCM[2*i+1] = e.chain.ClampInt16(fr)
	}

	// Spectrum from the final output.
	e.spectrum.PushInterleaved(e.outPCM)
	mags := e.spectrum.Magnitudes(e.spectrumBuf)
	copy(e.spectrumBuf, mags)
	e.spectrumIdx += blockFrames
	e.haveSpectrum = true

	if !zero {
		e.frames += blockFrames
	}

	// ASR tap.
	if e.cfg.ASREnabled && e.asrReadyLocked() {
		if e.cfg.ASRVocalSource {
			if e.cfg.VocalEnabled {
				for i := range blockFrames {
					e.asrMono[i] = clampSample(0.5 * (e.preL[i] + e.preR[i]))
				}
			} else {
				for i := range blockFrames {
					e.asrMono[i] = clampSample(0.5 * (e.asrPreL[i] + e.asrPreR[i]))
				}
			}
			e.appendASRTapLocked(nil, e.asrMono)
		} else {
			e.appendASRTapLocked(e.inPCM, nil)
		}
	}

	// Levels from the processed output.
	e.updateLevelsLocked()

	// Write processed block to the output sink.
	for i := range blockSamples {
		binary.LittleEndian.PutUint16(e.outBytes[2*i:2*i+2], uint16(e.outPCM[i]))
	}
	if !zero {
		e.dataBlocks++
	} else {
		e.zeroBlocks++
	}
	e.packets++
	if e.out != nil {
		if err := e.out(e.outBytes); err != nil {
			e.sendErrors++
			e.lastErr = "音频输出失败：" + err.Error()
		}
	}

	elapsed := time.Since(started).Microseconds()
	if elapsed < 0 {
		elapsed = 0
	}
	if elapsed > math.MaxUint32 {
		elapsed = math.MaxUint32
	}
	us := uint32(elapsed)
	if us > e.procMax {
		e.procMax = us
	}
	e.procSum += uint64(us)
	e.procCount++
	if e.procCount > procWindow {
		e.procSum -= e.procSum / uint64(e.procCount)
		e.procCount = procWindow
	}
}

func (e *Engine) updateLevelsLocked() {
	var sumL, sumR, sumM, sumS float64
	for i := range blockFrames {
		l := float64(e.outPCM[2*i]) / 32768.0
		r := float64(e.outPCM[2*i+1]) / 32768.0
		sumL += l * l
		sumR += r * r
		m := 0.5 * (l + r)
		se := 0.5 * (l - r)
		sumM += m * m
		sumS += se * se
	}
	scale := 1 / float64(blockFrames)
	smooth := func(prev, sum float64) float64 {
		inst := math.Sqrt(sum * scale)
		return 0.72*prev + 0.28*inst
	}
	e.levels = client.Levels{
		L: smooth(e.levels.L, sumL),
		R: smooth(e.levels.R, sumR),
		M: smooth(e.levels.M, sumM),
		S: smooth(e.levels.S, sumS),
	}
}

func (e *Engine) finishNoiseLearningLocked() {
	e.noiseLearn = false
	e.learnCount = 0
	if e.denoise.FinishLearning() {
		e.noiseReady = true
		if prof := e.denoise.Profile(); len(prof[0]) > 0 {
			e.asrDenoise.ResetProfile()
			_ = e.asrDenoise.SetProfile(prof)
		}
		return
	}
	e.noiseReady = false
	e.lastErr = "噪声学习失败：没有采集到足够的音频帧"
}

func (e *Engine) dropFIFO(n int) {
	remain := len(e.fifoL) - n
	copy(e.fifoL, e.fifoL[n:])
	e.fifoL = e.fifoL[:remain]
	copy(e.fifoR, e.fifoR[n:])
	e.fifoR = e.fifoR[:remain]
}

func (e *Engine) dropASRFIFO(n int) {
	remain := len(e.asrFifoL) - n
	copy(e.asrFifoL, e.asrFifoL[n:])
	e.asrFifoL = e.asrFifoL[:remain]
	copy(e.asrFifoR, e.asrFifoR[n:])
	e.asrFifoR = e.asrFifoR[:remain]
}

func (e *Engine) appendASRTapLocked(raw []int16, mono []int16) {
	channels := 2
	if e.cfg.ASRVocalSource {
		channels = 1
	}
	if channels == 2 {
		if len(raw) < blockSamples {
			return
		}
		for i := range blockFrames {
			base := e.asrTapPos * 2
			e.asrTap[base] = raw[2*i]
			e.asrTap[base+1] = raw[2*i+1]
			e.asrTapPos++
			if e.asrTapPos == asrWindowFrames {
				e.asrTapPos = 0
			}
			if e.asrTapCount < asrWindowFrames {
				e.asrTapCount++
			}
		}
	} else {
		if len(mono) < blockFrames {
			return
		}
		for i := range blockFrames {
			e.asrTap[e.asrTapPos] = mono[i]
			e.asrTapPos++
			if e.asrTapPos == asrWindowFrames {
				e.asrTapPos = 0
			}
			if e.asrTapCount < asrWindowFrames {
				e.asrTapCount++
			}
		}
	}
	e.asrTapFrames += blockFrames
	if e.asrTapFrames < asrWindowFrames || e.asrTapFrames < e.asrNextAtFrames {
		return
	}
	winEndFrame := e.asrTapStart + e.asrTapFrames
	winStartFrame := winEndFrame - asrWindowFrames
	body := e.snapshotASRWindowLocked(channels)
	client := e.asrClient
	gen := e.asrGen
	lang := client.Language()
	startMs := uint32(winStartFrame / asrFramesPerMs)
	endMs := uint32(winEndFrame / asrFramesPerMs)
	req := asr.Request{
		StartMs:  startMs,
		WindowMs: asrWindowMs,
		Rate:     protocol.AudioRate,
		Channels: channels,
		PCM:      body,
	}
	e.asrNextAtFrames += asrStepFrames
	go func() {
		resp, err := client.Transcribe(context.Background(), req)
		e.mu.Lock()
		defer e.mu.Unlock()
		e.handleASRResponseLocked(gen, startMs, endMs, lang, resp, err)
	}()
}

func (e *Engine) snapshotASRWindowLocked(channels int) []byte {
	frames := asrWindowFrames
	need := frames * channels * 2
	if cap(e.tapBytes) < need {
		e.tapBytes = make([]byte, need)
	}
	body := e.tapBytes[:need]
	out := 0
	missing := frames - e.asrTapCount
	for range missing * channels * 2 {
		body[out] = 0
		out++
	}
	start := e.asrTapPos - e.asrTapCount
	if start < 0 {
		start += frames
	}
	for i := range e.asrTapCount {
		fr := start + i
		if fr >= frames {
			fr -= frames
		}
		for c := range channels {
			v := uint16(e.asrTap[fr*channels+c])
			body[out] = byte(v)
			body[out+1] = byte(v >> 8)
			out += 2
		}
	}
	return body
}

func (e *Engine) handleASRResponseLocked(gen uint64, startMs, endMs uint32, langFallback string, resp asr.Response, err error) {
	if gen != e.asrGen || !e.cfg.ASREnabled || !e.asrReadyLocked() {
		return
	}
	if e.phase != client.PhaseStreaming && e.phase != client.PhaseFinishing && e.phase != client.PhasePaused {
		return
	}
	rec := client.ASRRecord{
		WindowStartMs: startMs,
		WindowEndMs:   endMs,
		Flags:         protocol.ASRFlagFinal,
		Final:         true,
		AtMs:          e.nowFn(),
	}
	lang := "unknown"
	switch {
	case err != nil:
		rec.Status = protocol.ASRStatusError
		rec.Text = truncateUTF8(asrErrorText(err), protocol.ASRTextMax)
		e.asrError = true
	case resp.Status != 0:
		text := resp.Text
		if strings.TrimSpace(text) == "" {
			text = resp.Error
		}
		if strings.TrimSpace(text) == "" {
			text = "ASR 服务返回错误"
		}
		rec.Status = protocol.ASRStatusError
		rec.Text = truncateUTF8(strings.ToValidUTF8(text, ""), protocol.ASRTextMax)
		lang = normalizeASRLanguage(resp.Language, langFallback)
		e.asrError = true
	default:
		text := strings.TrimSpace(strings.ToValidUTF8(resp.Text, ""))
		lang = normalizeASRLanguage(resp.Language, langFallback)
		if text == "" {
			rec.Status = protocol.ASRStatusEmpty
		} else {
			rec.Status = protocol.ASRStatusOK
			rec.Text = truncateUTF8(text, protocol.ASRTextMax)
		}
		e.asrError = false
	}
	rec.Language = lang
	rec.TextLen = uint16(len(rec.Text))
	if rec.Status == protocol.ASRStatusOK {
		e.pushTranscriptLocked(rec)
		return
	}
	if rec.Status == protocol.ASRStatusEmpty {
		// Silence windows must not spam history once a caption exists; keep the
		// last subtitle visible. The first empty window is still reported.
		if len(e.asrHistory) > 0 {
			return
		}
	}
	// Errors (and the first empty window) are shown as their own record.
	rec.ResultSeq = e.asrResultSeq
	e.asrResultSeq++
	e.appendRecordLocked(rec)
	e.asr = rec
	e.haveASR = true
}

// pushTranscriptLocked folds a successful window result into the rolling
// caption. Consecutive 10 s windows overlap by 8 s, so the new text is merged
// against the accumulated transcript: complete sentences are finalized as
// history records (deduplicated against earlier ones), and the trailing
// fragment stays as a single live caption that is updated in place instead of
// appending duplicate history entries every step.
func (e *Engine) pushTranscriptLocked(next client.ASRRecord) {
	merged := MergeTranscript(e.rollText, next.Text)
	if merged == "" {
		return
	}
	rest := PendingTranscript(e.emittedText, merged)
	sentences, tail, tailStart := SplitSentences(rest)
	complete := strings.TrimSpace(rest[:tailStart])
	emittedLen := len(merged) - len(rest) + tailStart
	if complete != "" {
		// The previous live caption is part of the finalized prefix now.
		e.removeLiveRecordLocked()
		for _, sentence := range sentences {
			e.appendFinalSentenceLocked(next, sentence, next.WindowStartMs, next.WindowEndMs)
		}
	}
	if tail != "" {
		if head, remainder := CapLiveTail(tail, asrLiveMaxRunes); head != "" {
			if complete == "" {
				e.removeLiveRecordLocked()
			}
			e.appendFinalSentenceLocked(next, head, next.WindowStartMs, next.WindowEndMs)
			tail = remainder
			if tail == "" {
				emittedLen = len(merged)
			} else if idx := strings.LastIndex(merged, tail); idx >= 0 {
				emittedLen = idx
			} else {
				emittedLen = len(merged) - len(tail)
			}
		}
	}
	if tail != "" {
		if !e.updateLiveRecordLocked(tail, next.WindowEndMs) {
			e.createLiveRecordLocked(next, tail, next.WindowStartMs, next.WindowEndMs)
		}
	}
	if emittedLen > len(merged) {
		emittedLen = len(merged)
	}
	e.emittedText = merged[:emittedLen]
	if runeCount(merged) > asrRollMaxRunes {
		kept, cutBytes := trimRunesFromFront(merged, asrRollKeepRunes)
		if cutBytes >= len(e.emittedText) {
			e.emittedText = ""
		} else {
			e.emittedText = e.emittedText[cutBytes:]
		}
		e.rollText = kept
	} else {
		e.rollText = merged
	}
}

func (e *Engine) findRecordIndexLocked(seq uint32) int {
	for i := range e.asrHistory {
		if e.asrHistory[i].ResultSeq == seq {
			return i
		}
	}
	return -1
}

func (e *Engine) appendRecordLocked(rec client.ASRRecord) {
	e.asrHistory = append(e.asrHistory, rec)
	if len(e.asrHistory) > asrHistoryMax {
		e.asrHistory = append([]client.ASRRecord(nil), e.asrHistory[len(e.asrHistory)-asrHistoryMax:]...)
	}
}

func (e *Engine) removeLiveRecordLocked() {
	if e.liveSeq == 0 {
		return
	}
	if idx := e.findRecordIndexLocked(e.liveSeq); idx >= 0 {
		e.asrHistory = append(e.asrHistory[:idx], e.asrHistory[idx+1:]...)
	}
	e.liveSeq = 0
	e.liveStartMs = 0
}

func (e *Engine) updateLiveRecordLocked(text string, endMs uint32) bool {
	if e.liveSeq == 0 {
		return false
	}
	idx := e.findRecordIndexLocked(e.liveSeq)
	if idx < 0 {
		e.liveSeq = 0
		return false
	}
	rec := e.asrHistory[idx]
	rec.Text = truncateUTF8(strings.ToValidUTF8(text, ""), protocol.ASRTextMax)
	rec.TextLen = uint16(len(rec.Text))
	if endMs > rec.WindowEndMs {
		rec.WindowEndMs = endMs
	}
	rec.AtMs = e.nowFn()
	e.asrHistory[idx] = rec
	e.asr = rec
	e.haveASR = true
	return true
}

func (e *Engine) createLiveRecordLocked(base client.ASRRecord, text string, startMs, endMs uint32) {
	rec := base
	rec.ResultSeq = e.asrResultSeq
	e.asrResultSeq++
	rec.Status = protocol.ASRStatusOK
	rec.Text = truncateUTF8(strings.ToValidUTF8(text, ""), protocol.ASRTextMax)
	rec.TextLen = uint16(len(rec.Text))
	rec.WindowStartMs = startMs
	rec.WindowEndMs = endMs
	rec.AtMs = e.nowFn()
	rec.Flags = protocol.ASRFlagFinal
	rec.Final = true
	e.liveSeq = rec.ResultSeq
	e.liveStartMs = startMs
	e.appendRecordLocked(rec)
	e.asr = rec
	e.haveASR = true
}

func (e *Engine) appendFinalSentenceLocked(base client.ASRRecord, text string, startMs, endMs uint32) {
	key := captionKey(text)
	if key == "" {
		return
	}
	for _, prev := range e.recentFinalKeys {
		if captionsNearDuplicate(prev, key) {
			return
		}
	}
	e.recentFinalKeys = append(e.recentFinalKeys, key)
	if len(e.recentFinalKeys) > asrRecentKeyMax {
		e.recentFinalKeys = append([]string(nil), e.recentFinalKeys[len(e.recentFinalKeys)-asrRecentKeyMax:]...)
	}
	rec := base
	rec.ResultSeq = e.asrResultSeq
	e.asrResultSeq++
	rec.Status = protocol.ASRStatusOK
	rec.Text = truncateUTF8(strings.ToValidUTF8(text, ""), protocol.ASRTextMax)
	rec.TextLen = uint16(len(rec.Text))
	rec.WindowStartMs = startMs
	rec.WindowEndMs = endMs
	rec.AtMs = e.nowFn()
	rec.Flags = protocol.ASRFlagFinal
	rec.Final = true
	e.appendRecordLocked(rec)
	e.asr = rec
	e.haveASR = true
}

// Snapshot returns the full state in the same shape as client.State.
func (e *Engine) Snapshot() client.State {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.nowFn()
	active := e.activeLocked()
	ready := e.asrReadyLocked()
	flags := client.StatusFlags{
		PLReady:       true,
		NoiseReady:    e.noiseReady,
		NoiseLearning: e.noiseLearn,
		ASRReady:      ready,
		StreamActive:  active,
		DenoiseActive: e.cfg.DenoiseEnabled && e.noiseReady && active,
		VocalActive:   e.cfg.VocalEnabled && active,
		ASRActive:     e.cfg.ASREnabled && ready && active,
	}
	var bitFlags uint32
	if flags.PLReady {
		bitFlags |= protocol.FlagPLReady
	}
	if flags.NoiseReady {
		bitFlags |= protocol.FlagNoiseReady
	}
	if flags.NoiseLearning {
		bitFlags |= protocol.FlagNoiseLearning
	}
	if flags.ASRReady {
		bitFlags |= protocol.FlagASRReady
	}
	if flags.StreamActive {
		bitFlags |= protocol.FlagStreamActive
	}
	if flags.DenoiseActive {
		bitFlags |= protocol.FlagDenoiseActive
	}
	if flags.VocalActive {
		bitFlags |= protocol.FlagVocalActive
	}
	if flags.ASRActive {
		bitFlags |= protocol.FlagASRActive
	}
	avg := uint32(0)
	if e.procCount > 0 {
		avg = uint32(e.procSum / uint64(e.procCount))
	}
	st := client.State{
		Target:              "local",
		Session:             e.session,
		Phase:               e.phase,
		Connected:           active,
		Paused:              e.phase == client.PhasePaused,
		Status:              client.StatusView{UptimeMs: now, Session: e.session, RxAudioPackets: e.packets, TxAudioPackets: e.packets, ProcessingUsAvg: avg, ProcessingUsMax: e.procMax, ClippedSamples: uint32(e.clipBase + e.chain.Clipped()), Flags: bitFlags, ConfigSeq: e.ackedSeq},
		HaveStatus:          true,
		StatusFlags:         flags,
		ConfigSeq:           e.nextConfigSeq,
		BoardConfigSeq:      e.ackedSeq,
		ConfigPending:       false,
		LastAck:             e.lastAck,
		HaveAck:             e.haveAck,
		SpectrumSampleIndex: e.spectrumIdx,
		HaveSpectrum:        e.haveSpectrum,
		ASR:                 e.asr,
		HaveASR:             e.haveASR,
		Levels:              e.levels,
		TxAudioPackets:      e.packets,
		TxDataBlocks:        e.dataBlocks,
		TxZeroBlocks:        e.zeroBlocks,
		RxAudioPackets:      e.packets,
		RxBlocks:            e.packets,
		Underruns:           e.underruns,
		SendErrors:          e.sendErrors,
		InputBlocksTotal:    len(e.input),
		InputBlocksSent:     e.inputIndex,
		TotalTxAudio:        e.packets,
		EstimatedLatencyMs:  e.estimatedMs,
		LastError:           e.lastErr,
		ASRHistory:          nil,
		Spectrum:            nil,
	}
	if e.haveSpectrum {
		st.Spectrum = append([]uint16(nil), e.spectrumBuf...)
	}
	if len(e.asrHistory) > 0 {
		st.ASRHistory = append([]client.ASRRecord(nil), e.asrHistory...)
	}
	return st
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

func cloneConfig(c protocol.Config) protocol.Config {
	out := c
	out.Stages = append([]protocol.Stage(nil), c.Stages...)
	return out
}

func clampSample(v float64) int16 {
	r := math.Round(v)
	if r > math.MaxInt16 {
		return math.MaxInt16
	}
	if r < math.MinInt16 {
		return math.MinInt16
	}
	return int16(r)
}

func asrErrorText(err error) string {
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline") {
		return "ASR 请求超时"
	}
	return "ASR 服务请求失败：" + trimMessage(err.Error())
}

func trimMessage(msg string) string {
	msg = strings.TrimSpace(msg)
	if len(msg) > 160 {
		msg = msg[:160]
	}
	return msg
}

func normalizeASRLanguage(raw, configured string) string {
	l := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.HasPrefix(l, "zh"), l == "chinese", l == "cmn", l == "mandarin":
		return "zh"
	case strings.HasPrefix(l, "en"), l == "english":
		return "en"
	case l == "":
		if configured == "zh" || configured == "en" {
			return configured
		}
		return "unknown"
	default:
		return "unknown"
	}
}

// truncateUTF8 validifies and truncates s to at most max bytes without
// splitting a multi-byte UTF-8 sequence.
func truncateUTF8(s string, max int) string {
	s = strings.ToValidUTF8(s, "")
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
