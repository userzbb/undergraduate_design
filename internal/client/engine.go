// Package client implements the PC-side ZAS1 UDP session engine and client.
// It does not depend on DSP or board packages; all timing is driven through an
// injectable monotonic millisecond clock so the state machine can be tested
// deterministically with fake clocks and injected packets.
package client

import (
	crand "crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/userzbb/undergraduate_design/internal/protocol"
)

const (
	DefaultBindAddr = "0.0.0.0:9101"
	DefaultTarget   = "192.168.7.2:9100"

	DisconnectMs      = 1000
	PingIntervalMs    = 1000
	ConfigRetryMs     = 50
	ConfigMaxTries    = 3
	ControlSends      = 3
	ControlIntervalMs = 50
	// StartSettleMs is how long to wait after CONTROL START before the first
	// audio block so the three START retries cannot reset output seq mid-stream.
	StartSettleMs     = ControlIntervalMs * (ControlSends - 1)
	LinkEndZeroBlocks = 6 // 30 ms of zeros after the last input block
	FinishTimeoutMs   = 1500

	AckStatusTimeout uint8 = 255
)

// Phase strings exposed in State.
const (
	PhaseIdle         = "idle"
	PhaseStreaming    = "streaming"
	PhasePaused       = "paused"
	PhaseFinishing    = "finishing"
	PhaseFinished     = "finished"
	PhaseDisconnected = "disconnected"
)

// EventKind values delivered through Engine.Events().
type EventKind string

const (
	EventPhase EventKind = "phase"
	EventAck   EventKind = "ack"
	EventError EventKind = "error"
	EventASR   EventKind = "asr"
)

// Event is an asynchronous notification from the engine.
type Event struct {
	Kind    EventKind  `json:"kind"`
	Phase   string     `json:"phase,omitempty"`
	Ack     AckInfo    `json:"ack,omitempty"`
	Message string     `json:"message,omitempty"`
	ASR     ASRRecord  `json:"asr,omitempty"`
	AtMs    uint32     `json:"atMs"`
	Status  StatusView `json:"status,omitempty"`
}

// StatusFlags are decoded STATUS flag bits.
type StatusFlags struct {
	PLReady       bool `json:"plReady"`
	NoiseReady    bool `json:"noiseReady"`
	NoiseLearning bool `json:"noiseLearning"`
	ASRReady      bool `json:"asrReady"`
	StreamActive  bool `json:"streamActive"`
	DenoiseActive bool `json:"denoiseActive"`
	VocalActive   bool `json:"vocalActive"`
	ASRActive     bool `json:"asrActive"`
	HWReady       bool `json:"hwReady"`
	HWActive      bool `json:"hwActive"`
}

func flagsFromStatus(s protocol.Status) StatusFlags {
	return StatusFlags{
		PLReady:       s.HasFlag(protocol.FlagPLReady),
		NoiseReady:    s.HasFlag(protocol.FlagNoiseReady),
		NoiseLearning: s.HasFlag(protocol.FlagNoiseLearning),
		ASRReady:      s.HasFlag(protocol.FlagASRReady),
		StreamActive:  s.HasFlag(protocol.FlagStreamActive),
		DenoiseActive: s.HasFlag(protocol.FlagDenoiseActive),
		VocalActive:   s.HasFlag(protocol.FlagVocalActive),
		ASRActive:     s.HasFlag(protocol.FlagASRActive),
		HWReady:       s.HasFlag(protocol.FlagHWReady),
		HWActive:      s.HasFlag(protocol.FlagHWActive),
	}
}

// StatusView is the JSON-friendly form of a board STATUS snapshot.
type StatusView struct {
	UptimeMs        uint32 `json:"uptimeMs"`
	Session         uint32 `json:"session"`
	RxAudioPackets  uint32 `json:"rxAudioPackets"`
	RxLost          uint32 `json:"rxLost"`
	RxReordered     uint32 `json:"rxReordered"`
	TxAudioPackets  uint32 `json:"txAudioPackets"`
	TxDropped       uint32 `json:"txDropped"`
	ProcessingUsAvg uint32 `json:"processingUsAvg"`
	ProcessingUsMax uint32 `json:"processingUsMax"`
	ClippedSamples  uint32 `json:"clippedSamples"`
	Flags           uint32 `json:"flags"`
	ConfigSeq       uint32 `json:"configSeq"`
	ModelVersion    uint32 `json:"modelVersion"`
}

func statusView(s protocol.Status) StatusView {
	return StatusView{
		UptimeMs:        s.UptimeMs,
		Session:         s.Session,
		RxAudioPackets:  s.RxAudioPackets,
		RxLost:          s.RxLost,
		RxReordered:     s.RxReordered,
		TxAudioPackets:  s.TxAudioPackets,
		TxDropped:       s.TxDropped,
		ProcessingUsAvg: s.ProcessingUsAvg,
		ProcessingUsMax: s.ProcessingUsMax,
		ClippedSamples:  s.ClippedSamples,
		Flags:           s.Flags,
		ConfigSeq:       s.ConfigSeq,
		ModelVersion:    s.ModelVersion,
	}
}

// Levels are smoothed RMS levels of the received audio blocks (0..1).
type Levels struct {
	L float64 `json:"L"`
	R float64 `json:"R"`
	M float64 `json:"M"`
	S float64 `json:"S"`
}

// ASRRecord is one ASR_RESULT subtitle window with its receive timestamp.
type ASRRecord struct {
	ResultSeq     uint32 `json:"resultSeq"`
	WindowStartMs uint32 `json:"windowStartMs"`
	WindowEndMs   uint32 `json:"windowEndMs"`
	TextLen       uint16 `json:"textLen"`
	Status        uint8  `json:"status"`
	Flags         uint8  `json:"flags"`
	Final         bool   `json:"final"`
	Language      string `json:"language"`
	Text          string `json:"text"`
	AtMs          uint32 `json:"atMs"`
}

// AckInfo is the result of a CONFIG or CONTROL acknowledge wait.
type AckInfo struct {
	RefType uint8  `json:"refType"`
	RefSeq  uint32 `json:"refSeq"`
	Status  uint8  `json:"status"`
	OK      bool   `json:"ok"`
	Timeout bool   `json:"timeout"`
	Message string `json:"message"`
	AtMs    uint32 `json:"atMs"`
}

// State is a self-contained UI snapshot.
type State struct {
	Target              string      `json:"target"`
	BindAddr            string      `json:"bindAddr,omitempty"`
	Session             uint32      `json:"session"`
	Phase               string      `json:"phase"`
	Connected           bool        `json:"connected"`
	Paused              bool        `json:"paused"`
	RTTMs               int         `json:"rttMs"`
	BoardMs             uint32      `json:"boardMs"`
	Status              StatusView  `json:"status"`
	HaveStatus          bool        `json:"haveStatus"`
	StatusFlags         StatusFlags `json:"statusFlags"`
	ConfigSeq           uint32      `json:"configSeq"`
	BoardConfigSeq      uint32      `json:"boardConfigSeq"`
	ConfigPending       bool        `json:"configPending"`
	ConfigPendingSeq    uint32      `json:"configPendingSeq"`
	LastAck             AckInfo     `json:"lastAck"`
	HaveAck             bool        `json:"haveAck"`
	SpectrumSampleIndex uint32      `json:"spectrumSampleIndex"`
	Spectrum            []uint16    `json:"spectrum"`
	HaveSpectrum        bool        `json:"haveSpectrum"`
	ASR                 ASRRecord   `json:"asr"`
	HaveASR             bool        `json:"haveASR"`
	ASRHistory          []ASRRecord `json:"asrHistory"`
	Levels              Levels      `json:"levels"`
	TxAudioPackets      uint32      `json:"txAudioPackets"`
	TxDataBlocks        uint32      `json:"txDataBlocks"`
	TxZeroBlocks        uint32      `json:"txZeroBlocks"`
	RxAudioPackets      uint32      `json:"rxAudioPackets"`
	RxBlocks            uint32      `json:"rxBlocks"`
	RxMissing           uint32      `json:"rxMissing"`
	Underruns           uint32      `json:"underruns"`
	Late                uint32      `json:"late"`
	Duplicate           uint32      `json:"duplicate"`
	Reordered           uint32      `json:"reordered"`
	BadPackets          uint32      `json:"badPackets"`
	SessionMismatch     uint32      `json:"sessionMismatch"`
	SendErrors          uint32      `json:"sendErrors"`
	JitterBuffered      int         `json:"jitterBuffered"`
	JitterStarted       bool        `json:"jitterStarted"`
	InputBlocksTotal    int         `json:"inputBlocksTotal"`
	InputBlocksSent     int         `json:"inputBlocksSent"`
	TotalTxAudio        uint32      `json:"totalTxAudio"`
	EstimatedLatencyMs  float64     `json:"estimatedLatencyMs"`
	LastError           string      `json:"lastError"`
}

// Options configures an Engine. Callbacks are invoked synchronously from the
// engine goroutine while the engine lock is held; they must not call back
// into the Engine.
type Options struct {
	BindAddr string
	Target   string
	Session  uint32 // fixed non-zero session for tests; 0 = random per Start
	Now      func() uint32
	Send     func(pkt []byte) error

	OnAudio    func(block []byte)
	OnStatus   func(status protocol.Status)
	OnSpectrum func(sampleIndex uint32, mags []uint16)
	OnASR      func(result protocol.ASRResult)
	OnAck      func(info AckInfo)
	OnError    func(message string)
}

type controlBurst struct {
	session   uint32
	payload   []byte
	sendsLeft int
	nextMs    uint32
}

type configPending struct {
	seq     uint32
	cfg     protocol.Config
	payload []byte
	tries   int
	nextMs  uint32
}

// Engine is the deterministic protocol state machine.
type Engine struct {
	mu    sync.Mutex
	opts  Options
	nowFn func() uint32
	send  func([]byte) error

	session    uint32
	phase      string
	active     bool // heartbeat/disconnect supervision active
	paused     bool
	connected  bool
	lastPongMs uint32
	rttMs      int
	boardMs    uint32

	input         [][]byte
	inputSet      bool
	inputIndex    int
	inputTotal    int
	zeroScheduled bool
	zeroRemaining int
	audioSeq      uint32
	totalTxAudio  uint32
	nextAudioMs   uint32
	finishStartMs uint32
	inUnderrun    bool

	bursts     []controlBurst
	controlSeq uint32
	pingSeq    uint32
	pingMs     uint32

	nextConfigSeq  uint32
	ackedConfigSeq uint32
	pending        *configPending
	effective      protocol.Config
	haveEffective  bool
	lastAck        AckInfo
	haveAck        bool

	txAudioPackets  uint32
	txDataBlocks    uint32
	txZeroBlocks    uint32
	rxAudioPackets  uint32
	rxBlocks        uint32
	rxMissing       uint32
	underruns       uint32
	late            uint32
	duplicate       uint32
	reordered       uint32
	badPackets      uint32
	sessionMismatch uint32
	sendErrors      uint32

	status       protocol.Status
	haveStatus   bool
	spectrum     []uint16
	spectrumIdx  uint32
	haveSpectrum bool
	asr          ASRRecord
	haveASR      bool
	asrHistory   []ASRRecord

	jb     jitterBuffer
	levels Levels

	lastError string
	events    chan Event
}

// NewEngine constructs a pure protocol engine.
func NewEngine(opts Options) *Engine {
	if opts.BindAddr == "" {
		opts.BindAddr = DefaultBindAddr
	}
	if opts.Target == "" {
		opts.Target = DefaultTarget
	}
	nowFn := opts.Now
	if nowFn == nil {
		base := time.Now()
		nowFn = func() uint32 { return uint32(time.Since(base).Milliseconds()) }
	}
	e := &Engine{
		opts:   opts,
		nowFn:  nowFn,
		send:   opts.Send,
		phase:  PhaseIdle,
		events: make(chan Event, 128),
	}
	e.jb = newJitterBuffer()
	e.jb.reset(0)
	return e
}

// AckStatusTextCN maps an ACK status code to a Chinese user-facing message.
func AckStatusTextCN(status uint8) string {
	switch status {
	case protocol.StatusOK:
		return "成功"
	case protocol.StatusBadVersion:
		return "配置版本不支持"
	case protocol.StatusBadStages:
		return "滤波器级数无效（最多 6 级）"
	case protocol.StatusBadParams:
		return "配置参数无效"
	case protocol.StatusNoStream:
		return "当前无活动流"
	case protocol.StatusNoNoiseProfile:
		return "尚未学习噪声谱"
	case protocol.StatusASRUnavailable:
		return "ASR 服务不可用"
	default:
		return fmt.Sprintf("未知错误码 %d", status)
	}
}

// NewSessionID returns a random non-zero 32-bit session id.
func NewSessionID() uint32 {
	var b [4]byte
	if _, err := crand.Read(b[:]); err == nil {
		if s := binary.LittleEndian.Uint32(b[:]); s != 0 {
			return s
		}
		return 1
	}
	s := uint32(time.Now().UnixNano()) ^ uint32(time.Now().Unix())
	if s == 0 {
		s = 0x5A415331
	}
	return s
}

// Events returns the engine's asynchronous event channel.
func (e *Engine) Events() <-chan Event {
	return e.events
}

func (e *Engine) nowLocked() uint32 {
	return e.nowFn()
}

func (e *Engine) pushEventLocked(ev Event) {
	if ev.AtMs == 0 {
		ev.AtMs = e.nowLocked()
	}
	select {
	case e.events <- ev:
	default:
	}
}

func (e *Engine) sendPacketLocked(pkt []byte) {
	if e.send == nil {
		return
	}
	if err := e.send(pkt); err != nil {
		e.sendErrors++
	}
}

func (e *Engine) sendControlLocked(b *controlBurst, now uint32) {
	e.controlSeq++
	pkt, err := protocol.EncodePacket(protocol.TypeControl, 0, b.session, e.controlSeq, now, b.payload)
	if err != nil {
		return
	}
	e.sendPacketLocked(pkt)
}

func (e *Engine) enqueueControlLocked(cmd protocol.ControlCmd, now uint32) {
	payload, err := protocol.EncodeControl(cmd)
	if err != nil {
		return
	}
	b := controlBurst{session: e.session, payload: payload, sendsLeft: ControlSends, nextMs: now}
	// First CONTROL packet is sent immediately; two more follow every 50 ms.
	e.sendControlLocked(&b, now)
	b.sendsLeft--
	b.nextMs = now + ControlIntervalMs
	if b.sendsLeft > 0 {
		e.bursts = append(e.bursts, b)
	}
}

func (e *Engine) sendPingLocked(now uint32) {
	e.pingSeq++
	payload := protocol.EncodePing(protocol.Ping{ClientMs: now})
	pkt, err := protocol.EncodePacket(protocol.TypePing, 0, e.session, e.pingSeq, now, payload)
	if err != nil {
		return
	}
	e.sendPacketLocked(pkt)
}

func (e *Engine) sendAudioLocked(block []byte, now uint32) {
	pkt, err := protocol.EncodePacket(protocol.TypeAudioPC2Board, 0, e.session, e.audioSeq, now, block)
	if err != nil {
		return
	}
	e.sendPacketLocked(pkt)
}

func (e *Engine) sendConfigLocked(p *configPending, now uint32) {
	pkt, err := protocol.EncodePacket(protocol.TypeConfig, 0, e.session, p.seq, now, p.payload)
	if err != nil {
		return
	}
	e.sendPacketLocked(pkt)
}

func (e *Engine) setPhaseLocked(phase string, now uint32, message string) {
	e.phase = phase
	ev := Event{Kind: EventPhase, Phase: phase, Message: message, AtMs: now}
	e.pushEventLocked(ev)
	if message != "" {
		e.lastError = message
		e.pushEventLocked(Event{Kind: EventError, Message: message, AtMs: now})
		if e.opts.OnError != nil {
			e.opts.OnError(message)
		}
	}
}

// Start begins a new session, resets counters and telemetry, and sends CONTROL
// START x3 plus the first PING. Input must be supplied with SetInput before or
// after Start (SetInput while streaming is rejected once sending began).
func (e *Engine) Start() {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.nowLocked()

	if e.opts.Session != 0 {
		e.session = e.opts.Session
	} else {
		e.session = NewSessionID()
	}
	e.phase = PhaseStreaming
	e.active = true
	e.paused = false
	e.connected = false
	e.lastPongMs = now
	e.rttMs = 0
	e.boardMs = 0
	e.lastError = ""

	e.inputIndex = 0
	e.zeroScheduled = false
	e.zeroRemaining = 0
	e.audioSeq = 0
	e.totalTxAudio = 0
	e.nextAudioMs = now + StartSettleMs
	e.finishStartMs = 0
	e.inUnderrun = false

	e.bursts = nil
	e.controlSeq = 0
	e.pingSeq = 0
	e.pingMs = now + PingIntervalMs

	e.nextConfigSeq = 0
	e.ackedConfigSeq = 0
	e.pending = nil
	e.effective = protocol.Config{}
	e.haveEffective = false
	e.lastAck = AckInfo{}
	e.haveAck = false

	e.txAudioPackets = 0
	e.txDataBlocks = 0
	e.txZeroBlocks = 0
	e.rxAudioPackets = 0
	e.rxBlocks = 0
	e.rxMissing = 0
	e.underruns = 0
	e.late = 0
	e.duplicate = 0
	e.reordered = 0
	e.badPackets = 0
	e.sessionMismatch = 0
	e.sendErrors = 0

	e.status = protocol.Status{}
	e.haveStatus = false
	e.spectrum = nil
	e.spectrumIdx = 0
	e.haveSpectrum = false
	e.asr = ASRRecord{}
	e.haveASR = false
	e.asrHistory = nil
	e.levels = Levels{}

	e.jb.reset(now)
	e.setPhaseLocked(PhaseStreaming, now, "")
	e.enqueueControlLocked(protocol.CmdStart, now)
	e.sendPingLocked(now)
}

// Stop cancels the stream, sends CONTROL STOP x3, and clears the jitter buffer.
func (e *Engine) Stop() {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.nowLocked()
	if e.phase == PhaseIdle {
		return
	}
	e.active = false
	e.paused = false
	e.pending = nil
	e.bursts = nil
	e.jb.clear()
	e.zeroRemaining = 0
	e.inputIndex = 0
	e.totalTxAudio = 0
	e.inUnderrun = false
	e.setPhaseLocked(PhaseIdle, now, "")
	e.enqueueControlLocked(protocol.CmdStop, now)
}

// Pause stops audio pacing and jitter playout while keeping the session alive.
func (e *Engine) Pause() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.phase != PhaseStreaming {
		return errors.New("当前未在播放")
	}
	e.paused = true
	e.setPhaseLocked(PhasePaused, e.nowLocked(), "")
	return nil
}

// Resume continues a paused stream.
func (e *Engine) Resume() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.phase != PhasePaused {
		return errors.New("当前未处于暂停状态")
	}
	now := e.nowLocked()
	e.paused = false
	e.nextAudioMs = now
	e.jb.nextPlayMs = now
	e.setPhaseLocked(PhaseStreaming, now, "")
	return nil
}

// SetInput supplies 960-byte audio blocks (ownership transfers to the engine).
// It is allowed while idle/finished/disconnected or before any block is sent.
func (e *Engine) SetInput(blocks [][]byte) error {
	for i, b := range blocks {
		if len(b) != protocol.AudioBytes {
			return fmt.Errorf("音频块 %d 长度为 %d，应为 %d", i, len(b), protocol.AudioBytes)
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if (e.phase == PhaseStreaming || e.phase == PhasePaused || e.phase == PhaseFinishing) &&
		(e.inputIndex > 0 || e.txDataBlocks > 0) {
		return errors.New("播放中不能更换音频")
	}
	e.input = blocks
	e.inputSet = true
	e.inputTotal = len(blocks)
	e.inputIndex = 0
	e.zeroScheduled = false
	e.zeroRemaining = 0
	return nil
}

// ApplyConfig validates and sends a CONFIG request. It returns the request seq.
// A rejected config keeps the previous effective config.
func (e *Engine) ApplyConfig(cfg protocol.Config) (uint32, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if cfg.Version == 0 {
		cfg.Version = protocol.ConfigVersion
	}
	if err := protocol.ValidateConfig(cfg); err != nil {
		return 0, fmt.Errorf("%s：%v", AckStatusTextCN(protocol.StatusCode(err)), err)
	}
	if e.session == 0 || e.phase == PhaseIdle || e.phase == PhaseFinished || e.phase == PhaseDisconnected {
		return 0, errors.New("当前未在播放，无法应用配置")
	}
	payload, err := protocol.EncodeConfig(cfg)
	if err != nil {
		return 0, fmt.Errorf("%s：%v", AckStatusTextCN(protocol.StatusCode(err)), err)
	}
	now := e.nowLocked()
	e.nextConfigSeq++
	p := &configPending{
		seq:     e.nextConfigSeq,
		cfg:     cloneConfig(cfg),
		payload: payload,
		tries:   1,
		nextMs:  now + ConfigRetryMs,
	}
	e.pending = p
	e.sendConfigLocked(p, now)
	return p.seq, nil
}

func cloneConfig(c protocol.Config) protocol.Config {
	out := c
	out.Stages = append([]protocol.Stage(nil), c.Stages...)
	return out
}

// EffectiveConfig returns the last ACKed configuration.
func (e *Engine) EffectiveConfig() (protocol.Config, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return cloneConfig(e.effective), e.haveEffective
}

// HandleDatagram processes one inbound UDP datagram.
func (e *Engine) HandleDatagram(data []byte) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.nowLocked()

	h, payload, err := protocol.DecodePacket(data)
	if err != nil {
		e.badPackets++
		return
	}
	if _, known := protocol.ExpectedPayloadSize(h.Type); !known {
		e.badPackets++
		return
	}
	if e.session == 0 || h.Session != e.session {
		e.sessionMismatch++
		return
	}
	if e.phase == PhaseIdle || e.phase == PhaseDisconnected {
		return
	}
	e.connected = true

	switch h.Type {
	case protocol.TypeAudioBoard2PC:
		if err := protocol.ValidateAudioPayload(payload); err != nil {
			e.badPackets++
			return
		}
		e.rxAudioPackets++
		if e.phase == PhaseFinished {
			e.late++
			return
		}
		reordered, dup, late := e.jb.push(h.Seq, payload, now, e.paused)
		if reordered {
			e.reordered++
		}
		if dup {
			e.duplicate++
		}
		if late {
			e.late++
		}

	case protocol.TypeAck:
		ack, err := protocol.DecodeAck(payload)
		if err != nil {
			e.badPackets++
			return
		}
		e.handleAckLocked(ack, now)

	case protocol.TypeStatus:
		st, err := protocol.DecodeStatus(payload)
		if err != nil {
			e.badPackets++
			return
		}
		e.status = st
		e.haveStatus = true
		e.lastPongMs = now
		if e.opts.OnStatus != nil {
			e.opts.OnStatus(st)
		}

	case protocol.TypeSpectrum:
		idx, mags, err := protocol.DecodeSpectrum(payload)
		if err != nil {
			e.badPackets++
			return
		}
		e.spectrum = mags
		e.spectrumIdx = idx
		e.haveSpectrum = true
		if e.opts.OnSpectrum != nil {
			e.opts.OnSpectrum(idx, mags)
		}

	case protocol.TypeASRResult:
		r, err := protocol.DecodeASR(payload)
		if err != nil {
			e.badPackets++
			return
		}
		text := r.Text
		if !utf8.ValidString(text) {
			text = strings.ToValidUTF8(text, "\uFFFD")
		}
		lang := decodeASRLanguage(r.Language)
		rec := ASRRecord{
			ResultSeq:     r.ResultSeq,
			WindowStartMs: r.WindowStartMs,
			WindowEndMs:   r.WindowEndMs,
			TextLen:       r.TextLen,
			Status:        r.Status,
			Flags:         r.Flags,
			Final:         r.Flags&protocol.ASRFlagFinal != 0,
			Language:      lang,
			Text:          text,
			AtMs:          now,
		}
		e.asr = rec
		e.haveASR = true
		e.asrHistory = append(e.asrHistory, rec)
		if len(e.asrHistory) > 20 {
			e.asrHistory = append([]ASRRecord(nil), e.asrHistory[len(e.asrHistory)-20:]...)
		}
		if e.opts.OnASR != nil {
			e.opts.OnASR(r)
		}
		e.pushEventLocked(Event{Kind: EventASR, ASR: rec, AtMs: now})

	case protocol.TypePong:
		p, err := protocol.DecodePong(payload)
		if err != nil {
			e.badPackets++
			return
		}
		e.lastPongMs = now
		e.rttMs = int(now - p.ClientMs)
		e.boardMs = p.BoardMs
	}
}

func decodeASRLanguage(lang [8]byte) string {
	n := len(lang)
	for i, b := range lang {
		if b == 0 {
			n = i
			break
		}
	}
	s := strings.TrimSpace(string(lang[:n]))
	if s == "" {
		return "unknown"
	}
	return s
}

func (e *Engine) handleAckLocked(ack protocol.Ack, now uint32) {
	if ack.RefType == uint8(protocol.TypeConfig) {
		if e.pending == nil || ack.RefSeq != e.pending.seq {
			return // stale ACK for a superseded request
		}
		ok := ack.Status == protocol.StatusOK
		info := AckInfo{
			RefType: ack.RefType,
			RefSeq:  ack.RefSeq,
			Status:  ack.Status,
			OK:      ok,
			Message: AckStatusTextCN(ack.Status),
			AtMs:    now,
		}
		if ok {
			e.effective = cloneConfig(e.pending.cfg)
			e.haveEffective = true
			e.ackedConfigSeq = e.pending.seq
		}
		e.pending = nil
		e.lastAck = info
		e.haveAck = true
		if e.opts.OnAck != nil {
			e.opts.OnAck(info)
		}
		e.pushEventLocked(Event{Kind: EventAck, Ack: info, AtMs: now})
		return
	}
	// CONTROL ACK proves the board is alive; no UI state beyond that.
}

// Tick advances timers: disconnect supervision, CONTROL retries, PING, CONFIG
// retries, 5 ms audio pacing, and jitter-buffer playout.
func (e *Engine) Tick() {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.nowLocked()

	if e.active && now-e.lastPongMs > DisconnectMs {
		e.active = false
		e.paused = false
		e.pending = nil
		e.bursts = nil
		e.jb.clear()
		e.connected = false
		msg := "板子无响应：1 秒内未收到 PONG/STATUS，已停止发送与播放"
		e.setPhaseLocked(PhaseDisconnected, now, msg)
		return
	}

	// CONTROL bursts (START/STOP x3 spaced 50 ms).
	n := 0
	for i := range e.bursts {
		b := e.bursts[i]
		for b.sendsLeft > 0 && now >= b.nextMs {
			e.sendControlLocked(&b, now)
			b.sendsLeft--
			b.nextMs += ControlIntervalMs
		}
		if b.sendsLeft > 0 {
			e.bursts[n] = b
			n++
		}
	}
	e.bursts = e.bursts[:n]

	// PING every 1 s while the session is supervised.
	if e.active && now >= e.pingMs {
		e.sendPingLocked(now)
		e.pingMs = now + PingIntervalMs
	}

	// CONFIG retry/timeout.
	if p := e.pending; p != nil && now >= p.nextMs {
		if p.tries < ConfigMaxTries {
			p.tries++
			p.nextMs += ConfigRetryMs
			e.sendConfigLocked(p, now)
		} else {
			info := AckInfo{
				RefType: uint8(protocol.TypeConfig),
				RefSeq:  p.seq,
				Status:  AckStatusTimeout,
				OK:      false,
				Timeout: true,
				Message: "配置发送超时（未收到 ACK）",
				AtMs:    now,
			}
			e.pending = nil
			e.lastAck = info
			e.haveAck = true
			if e.opts.OnAck != nil {
				e.opts.OnAck(info)
			}
			e.pushEventLocked(Event{Kind: EventAck, Ack: info, AtMs: now})
		}
	}

	// 5 ms audio pacing.
	if e.phase == PhaseStreaming && !e.paused && e.inputSet {
		if now > e.nextAudioMs+100 {
			e.nextAudioMs = now
		}
		for now >= e.nextAudioMs {
			if e.inputIndex < len(e.input) {
				block := e.input[e.inputIndex]
				e.inputIndex++
				e.sendAudioLocked(block, now)
				e.audioSeq++
				e.txDataBlocks++
				e.txAudioPackets++
				e.totalTxAudio++
				e.nextAudioMs += protocol.BlockMillis
				continue
			}
			if !e.zeroScheduled {
				e.zeroScheduled = true
				e.zeroRemaining = LinkEndZeroBlocks
			}
			if e.zeroRemaining > 0 {
				var zero [protocol.AudioBytes]byte
				e.sendAudioLocked(zero[:], now)
				e.audioSeq++
				e.zeroRemaining--
				e.txZeroBlocks++
				e.txAudioPackets++
				e.totalTxAudio++
				e.nextAudioMs += protocol.BlockMillis
				if e.zeroRemaining == 0 {
					e.beginFinishingLocked(now)
					break
				}
				continue
			}
			e.beginFinishingLocked(now)
			break
		}
	}

	// Jitter-buffer playout (never after the session finished draining).
	if (e.phase == PhaseStreaming || e.phase == PhasePaused || e.phase == PhaseFinishing) && !e.paused {
		e.jb.maybeStart(now)
		if e.jb.started {
			if now > e.jb.nextPlayMs && now-e.jb.nextPlayMs > 100 {
				e.jb.nextPlayMs = now
			}
			for e.jb.started && e.jb.expectedSeq < e.totalTxAudio {
				payload, missing, ok := e.jb.popDue(now)
				if !ok {
					break
				}
				e.emitAudioLocked(payload, missing)
			}
		}
	}

	// Finishing drain completes when all expected output slots were played or
	// the drain timeout elapsed.
	if e.phase == PhaseFinishing {
		done := e.jb.started && e.jb.expectedSeq >= e.totalTxAudio
		if !done && now-e.finishStartMs >= FinishTimeoutMs {
			done = true
		}
		// If no output was ever received, do not stall forever.
		if !done && !e.jb.started && e.totalTxAudio == 0 && now-e.finishStartMs >= 300 {
			done = true
		}
		if done {
			e.jb.clear()
			e.active = false
			e.setPhaseLocked(PhaseFinished, now, "")
		}
	}
}

func (e *Engine) beginFinishingLocked(now uint32) {
	if e.phase != PhaseStreaming {
		return
	}
	e.paused = false
	e.finishStartMs = now
	e.setPhaseLocked(PhaseFinishing, now, "")
	e.enqueueControlLocked(protocol.CmdStop, now)
}

func (e *Engine) emitAudioLocked(payload []byte, missing bool) {
	var zero [protocol.AudioBytes]byte
	block := payload
	if missing || len(block) != protocol.AudioBytes {
		block = zero[:]
	}
	if missing {
		e.rxMissing++
		if !e.inUnderrun {
			e.underruns++
			e.inUnderrun = true
		}
	} else {
		e.rxBlocks++
		e.inUnderrun = false
	}
	e.updateLevelsLocked(block)
	if e.opts.OnAudio != nil {
		e.opts.OnAudio(block)
	}
}

func (e *Engine) updateLevelsLocked(block []byte) {
	var sumL, sumR, sumM, sumS float64
	frames := protocol.AudioFrames
	for i := range frames {
		l := float64(int16(binary.LittleEndian.Uint16(block[i*4:i*4+2]))) / 32768.0
		r := float64(int16(binary.LittleEndian.Uint16(block[i*4+2:i*4+4]))) / 32768.0
		m := (l + r) / 2
		s := (l - r) / 2
		sumL += l * l
		sumR += r * r
		sumM += m * m
		sumS += s * s
	}
	rms := func(sum float64) float64 {
		v := math.Sqrt(sum / float64(frames))
		if v > 1 {
			v = 1
		}
		return v
	}
	const smooth = 0.35
	e.levels.L = e.levels.L*(1-smooth) + rms(sumL)*smooth
	e.levels.R = e.levels.R*(1-smooth) + rms(sumR)*smooth
	e.levels.M = e.levels.M*(1-smooth) + rms(sumM)*smooth
	e.levels.S = e.levels.S*(1-smooth) + rms(sumS)*smooth
}

// Snapshot returns a copy of the current state for UI/CLI consumption.
func (e *Engine) Snapshot() State {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := State{
		Target:              e.opts.Target,
		BindAddr:            e.opts.BindAddr,
		Session:             e.session,
		Phase:               e.phase,
		Connected:           e.connected,
		Paused:              e.paused,
		RTTMs:               e.rttMs,
		BoardMs:             e.boardMs,
		Status:              statusView(e.status),
		HaveStatus:          e.haveStatus,
		StatusFlags:         flagsFromStatus(e.status),
		ConfigSeq:           e.ackedConfigSeq,
		BoardConfigSeq:      e.status.ConfigSeq,
		ConfigPending:       e.pending != nil,
		LastAck:             e.lastAck,
		HaveAck:             e.haveAck,
		SpectrumSampleIndex: e.spectrumIdx,
		HaveSpectrum:        e.haveSpectrum,
		HaveASR:             e.haveASR,
		ASR:                 e.asr,
		Levels:              e.levels,
		TxAudioPackets:      e.txAudioPackets,
		TxDataBlocks:        e.txDataBlocks,
		TxZeroBlocks:        e.txZeroBlocks,
		RxAudioPackets:      e.rxAudioPackets,
		RxBlocks:            e.rxBlocks,
		RxMissing:           e.rxMissing,
		Underruns:           e.underruns,
		Late:                e.late,
		Duplicate:           e.duplicate,
		Reordered:           e.reordered,
		BadPackets:          e.badPackets,
		SessionMismatch:     e.sessionMismatch,
		SendErrors:          e.sendErrors,
		JitterBuffered:      e.jb.buffered(),
		JitterStarted:       e.jb.started,
		InputBlocksTotal:    e.inputTotal,
		InputBlocksSent:     e.inputIndex,
		TotalTxAudio:        e.totalTxAudio,
		LastError:           e.lastError,
	}
	if e.pending != nil {
		st.ConfigPendingSeq = e.pending.seq
	}
	if len(e.spectrum) > 0 {
		st.Spectrum = append([]uint16(nil), e.spectrum...)
	}
	if len(e.asrHistory) > 0 {
		st.ASRHistory = append([]ASRRecord(nil), e.asrHistory...)
	}
	latency := float64(e.rttMs)/2 + float64(JitterTargetBlocks*protocol.BlockMillis) + float64(protocol.BlockMillis)
	if e.haveStatus {
		latency += float64(e.status.ProcessingUsAvg) / 1000.0
	}
	st.EstimatedLatencyMs = latency
	return st
}
