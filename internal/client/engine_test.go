package client

import (
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/userzbb/undergraduate_design/internal/protocol"
)

type parsedPacket struct {
	h       protocol.Header
	payload []byte
}

type fakeBoard struct {
	t        *testing.T
	now      uint32
	eng      *Engine
	sent     [][]byte
	audio    [][]byte
	acks     []AckInfo
	errs     []string
	statuses []protocol.Status
	asr      []protocol.ASRResult
	spectra  int
}

func newFakeBoard(t *testing.T, session uint32) *fakeBoard {
	t.Helper()
	f := &fakeBoard{t: t}
	f.eng = NewEngine(Options{
		Session: session,
		Now:     func() uint32 { return f.now },
		Send: func(p []byte) error {
			f.sent = append(f.sent, append([]byte(nil), p...))
			return nil
		},
		OnAudio: func(b []byte) {
			f.audio = append(f.audio, append([]byte(nil), b...))
		},
		OnAck:      func(a AckInfo) { f.acks = append(f.acks, a) },
		OnError:    func(m string) { f.errs = append(f.errs, m) },
		OnStatus:   func(s protocol.Status) { f.statuses = append(f.statuses, s) },
		OnASR:      func(r protocol.ASRResult) { f.asr = append(f.asr, r) },
		OnSpectrum: func(uint32, []uint16) { f.spectra++ },
	})
	return f
}

func parseAll(t *testing.T, pkts [][]byte) []parsedPacket {
	t.Helper()
	out := make([]parsedPacket, 0, len(pkts))
	for i, raw := range pkts {
		h, payload, err := protocol.DecodePacket(raw)
		if err != nil {
			t.Fatalf("sent packet %d decode: %v", i, err)
		}
		out = append(out, parsedPacket{h: h, payload: payload})
	}
	return out
}

func filterType(pkts []parsedPacket, typ protocol.PacketType) []parsedPacket {
	var out []parsedPacket
	for _, p := range pkts {
		if p.h.Type == typ {
			out = append(out, p)
		}
	}
	return out
}

func makeBlock(tag byte) []byte {
	b := make([]byte, protocol.AudioBytes)
	b[0] = tag
	b[1] = tag ^ 0x5A
	return b
}

func audioDatagram(t *testing.T, session, seq uint32, tag byte) []byte {
	t.Helper()
	pkt, err := protocol.EncodePacket(protocol.TypeAudioBoard2PC, 0, session, seq, 0, makeBlock(tag))
	if err != nil {
		t.Fatalf("EncodePacket audio: %v", err)
	}
	return pkt
}

func statusDatagram(t *testing.T, session uint32, s protocol.Status) []byte {
	t.Helper()
	pkt, err := protocol.EncodePacket(protocol.TypeStatus, 0, session, 0, 0, protocol.EncodeStatus(s))
	if err != nil {
		t.Fatalf("EncodePacket status: %v", err)
	}
	return pkt
}

func ackDatagram(t *testing.T, session uint32, a protocol.Ack) []byte {
	t.Helper()
	pkt, err := protocol.EncodePacket(protocol.TypeAck, 0, session, 0, 0, protocol.EncodeAck(a))
	if err != nil {
		t.Fatalf("EncodePacket ack: %v", err)
	}
	return pkt
}

func TestStartControlAndPacing(t *testing.T) {
	const sess = 0x12345678
	f := newFakeBoard(t, sess)
	blocks := [][]byte{makeBlock(1), makeBlock(2), makeBlock(3)}
	if err := f.eng.SetInput(blocks); err != nil {
		t.Fatalf("SetInput: %v", err)
	}

	f.now = 0
	f.eng.Start()

	// Immediate sends: CONTROL START #1 and PING #1.
	initial := parseAll(t, f.sent)
	if len(initial) < 2 {
		t.Fatalf("initial packets = %d, want >=2", len(initial))
	}
	if initial[0].h.Type != protocol.TypeControl {
		t.Fatalf("first packet = %s, want CONTROL", initial[0].h.Type)
	}
	if cmd, err := protocol.DecodeControl(initial[0].payload); err != nil || cmd != protocol.CmdStart {
		t.Fatalf("control payload = %v, %v", cmd, err)
	}
	if initial[1].h.Type != protocol.TypePing {
		t.Fatalf("second packet = %s, want PING", initial[1].h.Type)
	}
	for _, p := range initial {
		if p.h.Session != sess {
			t.Fatalf("session = %#x, want %#x", p.h.Session, sess)
		}
	}

	// Clean run: tick every 5 ms from t=0. A tick at t=4 must not send audio.
	f = newFakeBoard(t, sess)
	if err := f.eng.SetInput(blocks); err != nil {
		t.Fatalf("SetInput: %v", err)
	}
	f.now = 0
	f.eng.Start()
	f.now = 4
	f.eng.Tick()
	if got := len(filterType(parseAll(t, f.sent), protocol.TypeAudioPC2Board)); got != 0 {
		t.Fatalf("audio at t=4 = %d, want 0 (START settle before audio)", got)
	}
	for tc := uint32(5); tc <= 250; tc += 5 {
		f.now = tc
		f.eng.Tick()
	}
	parsed := parseAll(t, f.sent)

	starts := filterType(parsed, protocol.TypeControl)
	// All CONTROL packets include START x3 and STOP x3.
	var startCmds, stopCmds []parsedPacket
	for _, p := range starts {
		cmd, err := protocol.DecodeControl(p.payload)
		if err != nil {
			t.Fatalf("control decode: %v", err)
		}
		switch cmd {
		case protocol.CmdStart:
			startCmds = append(startCmds, p)
		case protocol.CmdStop:
			stopCmds = append(stopCmds, p)
		}
	}
	if len(startCmds) != 3 {
		t.Fatalf("START packets = %d, want 3", len(startCmds))
	}
	wantStartTimes := []uint32{0, 50, 100}
	for i, p := range startCmds {
		if p.h.TimestampMs != wantStartTimes[i] {
			t.Fatalf("START[%d] t=%d, want %d", i, p.h.TimestampMs, wantStartTimes[i])
		}
		if p.h.Session != sess {
			t.Fatalf("START session mismatch")
		}
	}
	if len(stopCmds) != 3 {
		t.Fatalf("STOP packets = %d, want 3", len(stopCmds))
	}
	wantStopTimes := []uint32{140, 190, 240}
	for i, p := range stopCmds {
		if p.h.TimestampMs != wantStopTimes[i] {
			t.Fatalf("STOP[%d] t=%d, want %d", i, p.h.TimestampMs, wantStopTimes[i])
		}
	}

	audios := filterType(parsed, protocol.TypeAudioPC2Board)
	if len(audios) != 9 {
		t.Fatalf("audio packets = %d, want 9 (3 data + 6 zero)", len(audios))
	}
	for i, p := range audios {
		if p.h.Seq != uint32(i) {
			t.Fatalf("audio seq[%d] = %d", i, p.h.Seq)
		}
		if p.h.TimestampMs != uint32(100+i*5) {
			t.Fatalf("audio t[%d] = %d, want %d", i, p.h.TimestampMs, 100+i*5)
		}
		if i < 3 {
			if p.payload[0] != blocks[i][0] || p.payload[1] != blocks[i][1] {
				t.Fatalf("data block %d payload mismatch", i)
			}
		} else {
			for _, b := range p.payload {
				if b != 0 {
					t.Fatalf("zero block %d not silent", i)
				}
			}
		}
	}
	snap := f.eng.Snapshot()
	if snap.Phase != PhaseFinishing {
		t.Fatalf("phase = %s, want finishing", snap.Phase)
	}
	if snap.TxDataBlocks != 3 || snap.TxZeroBlocks != 6 || snap.TxAudioPackets != 9 || snap.TotalTxAudio != 9 {
		t.Fatalf("tx counters = %+v", snap)
	}
	if snap.InputBlocksTotal != 3 || snap.InputBlocksSent != 3 {
		t.Fatalf("input counters = %d/%d", snap.InputBlocksSent, snap.InputBlocksTotal)
	}
}

func TestPingAndDisconnect(t *testing.T) {
	const sess = 0x0BADF00D
	f := newFakeBoard(t, sess)
	f.now = 0
	f.eng.Start()

	pings := filterType(parseAll(t, f.sent), protocol.TypePing)
	if len(pings) != 1 {
		t.Fatalf("initial pings = %d, want 1", len(pings))
	}
	pingPayload, err := protocol.DecodePing(pings[0].payload)
	if err != nil || pingPayload.ClientMs != 0 {
		t.Fatalf("ping payload = %+v, %v", pingPayload, err)
	}

	// Next ping is sent 1 s later.
	f.now = 1000
	f.eng.Tick()
	pings = filterType(parseAll(t, f.sent), protocol.TypePing)
	if len(pings) != 2 {
		t.Fatalf("pings at t=1000 = %d, want 2", len(pings))
	}
	p2, _ := protocol.DecodePing(pings[1].payload)
	if p2.ClientMs != 1000 {
		t.Fatalf("ping2 client_ms = %d, want 1000", p2.ClientMs)
	}

	// Reply to ping2 at t=1005 -> RTT 5 ms and connected.
	f.now = 1005
	pongPayload := protocol.EncodePong(protocol.Pong{ClientMs: p2.ClientMs, BoardMs: 4242})
	pkt, _ := protocol.EncodePacket(protocol.TypePong, 0, sess, pings[1].h.Seq, 1005, pongPayload)
	f.eng.HandleDatagram(pkt)
	snap := f.eng.Snapshot()
	if !snap.Connected || snap.RTTMs != 5 || snap.BoardMs != 4242 {
		t.Fatalf("after pong: connected=%v rtt=%d board=%d", snap.Connected, snap.RTTMs, snap.BoardMs)
	}

	// A STATUS at t=1500 also keeps the board alive.
	f.now = 1500
	f.eng.HandleDatagram(statusDatagram(t, sess, protocol.Status{UptimeMs: 1500}))
	f.now = 2499
	f.eng.Tick()
	if f.eng.Snapshot().Phase != PhaseStreaming {
		t.Fatalf("disconnected early at t=2499: %s", f.eng.Snapshot().Phase)
	}

	// No PONG/STATUS for >1 s -> disconnected, sends stop, records error.
	f.now = 2501
	f.eng.Tick()
	snap = f.eng.Snapshot()
	if snap.Phase != PhaseDisconnected {
		t.Fatalf("phase = %s, want disconnected", snap.Phase)
	}
	if snap.Connected {
		t.Fatal("connected flag still true after disconnect")
	}
	if !strings.Contains(snap.LastError, "板子无响应") {
		t.Fatalf("lastError = %q", snap.LastError)
	}
	if len(f.errs) == 0 || !strings.Contains(f.errs[0], "板子无响应") {
		t.Fatalf("OnError = %v", f.errs)
	}
	// No further sends after disconnect.
	before := len(f.sent)
	f.now = 9000
	f.eng.Tick()
	if len(f.sent) != before {
		t.Fatalf("sent %d packets after disconnect", len(f.sent)-before)
	}
}

func TestConfigAckRetryAndErrors(t *testing.T) {
	const sess = 0xCAFEBABE
	f := newFakeBoard(t, sess)
	f.now = 0
	f.eng.Start()
	f.sent = nil // ignore START/PING

	cfg1 := protocol.Config{
		Version: 1,
		Stages:  []protocol.Stage{{Enabled: true, Type: protocol.StageLowpass, FcHz: 1000, Q: 0.70710678, GainDB: 0}},
	}

	seq, err := f.eng.ApplyConfig(cfg1)
	if err != nil || seq != 1 {
		t.Fatalf("ApplyConfig seq=%d err=%v", seq, err)
	}
	configs := filterType(parseAll(t, f.sent), protocol.TypeConfig)
	if len(configs) != 1 || configs[0].h.Seq != 1 {
		t.Fatalf("config sends = %d", len(configs))
	}
	// Retries at +50 and +100 ms, timeout at +150 ms.
	f.now = 50
	f.eng.Tick()
	f.now = 100
	f.eng.Tick()
	configs = filterType(parseAll(t, f.sent), protocol.TypeConfig)
	if len(configs) != 3 {
		t.Fatalf("config tries = %d, want 3", len(configs))
	}
	for i, p := range configs {
		if p.h.Seq != 1 || p.h.Session != sess {
			t.Fatalf("retry %d seq=%d session=%#x", i, p.h.Seq, p.h.Session)
		}
	}
	if snap := f.eng.Snapshot(); !snap.ConfigPending {
		t.Fatal("config pending cleared too early")
	}
	f.now = 149
	f.eng.Tick()
	if snap := f.eng.Snapshot(); !snap.ConfigPending {
		t.Fatal("config timed out before 150 ms")
	}
	f.now = 150
	f.eng.Tick()
	snap := f.eng.Snapshot()
	if snap.ConfigPending {
		t.Fatal("config still pending after timeout")
	}
	if !snap.HaveAck || !snap.LastAck.Timeout || snap.LastAck.OK || snap.LastAck.Status != AckStatusTimeout {
		t.Fatalf("timeout ack = %+v", snap.LastAck)
	}
	if !strings.Contains(snap.LastAck.Message, "超时") {
		t.Fatalf("timeout message = %q", snap.LastAck.Message)
	}
	if _, ok := f.eng.EffectiveConfig(); ok {
		t.Fatal("effective config set by timeout")
	}

	// Successful ACK for seq 2.
	seq, err = f.eng.ApplyConfig(cfg1)
	if err != nil || seq != 2 {
		t.Fatalf("ApplyConfig2 seq=%d err=%v", seq, err)
	}
	f.now = 160
	f.eng.HandleDatagram(ackDatagram(t, sess, protocol.Ack{Version: 1, RefType: uint8(protocol.TypeConfig), Status: protocol.StatusOK, RefSeq: 2}))
	snap = f.eng.Snapshot()
	if !snap.LastAck.OK || snap.LastAck.RefSeq != 2 || snap.ConfigSeq != 2 || snap.ConfigPending {
		t.Fatalf("ack success state = %+v", snap.LastAck)
	}
	eff, ok := f.eng.EffectiveConfig()
	if !ok || len(eff.Stages) != 1 || eff.Stages[0].FcHz != 1000 {
		t.Fatalf("effective config = %+v ok=%v", eff, ok)
	}
	if len(f.acks) == 0 {
		t.Fatal("OnAck not called")
	}

	// ACK error 5 (noise profile not learned) keeps the old config.
	cfgDenoise := protocol.Config{
		Version:         1,
		DenoiseEnabled:  true,
		DenoiseStrength: 80,
		Stages:          cfg1.Stages,
	}
	seq, err = f.eng.ApplyConfig(cfgDenoise)
	if err != nil || seq != 3 {
		t.Fatalf("ApplyConfig3 seq=%d err=%v", seq, err)
	}
	f.now = 170
	f.eng.HandleDatagram(ackDatagram(t, sess, protocol.Ack{Version: 1, RefType: uint8(protocol.TypeConfig), Status: protocol.StatusNoNoiseProfile, RefSeq: 3}))
	snap = f.eng.Snapshot()
	if snap.LastAck.OK || snap.LastAck.Status != protocol.StatusNoNoiseProfile || snap.LastAck.Message != "尚未学习噪声谱" {
		t.Fatalf("noise ack = %+v", snap.LastAck)
	}
	if snap.ConfigSeq != 2 {
		t.Fatalf("config seq = %d, want 2", snap.ConfigSeq)
	}
	eff, _ = f.eng.EffectiveConfig()
	if eff.DenoiseEnabled {
		t.Fatal("rejected config replaced effective config")
	}

	// ACK error 6 (ASR service unavailable) message mapping.
	for status, want := range map[uint8]string{
		protocol.StatusOK:             "成功",
		protocol.StatusBadVersion:     "配置版本不支持",
		protocol.StatusBadStages:      "滤波器级数无效",
		protocol.StatusBadParams:      "配置参数无效",
		protocol.StatusNoStream:       "当前无活动流",
		protocol.StatusNoNoiseProfile: "尚未学习噪声谱",
		protocol.StatusASRUnavailable: "ASR 服务不可用",
	} {
		if got := AckStatusTextCN(status); !strings.Contains(got, want) {
			t.Fatalf("AckStatusTextCN(%d) = %q, want %q", status, got, want)
		}
	}

	// Local validation rejects without sending.
	before := len(filterType(parseAll(t, f.sent), protocol.TypeConfig))
	bad := protocol.Config{Version: 1, DenoiseStrength: 150}
	if _, err := f.eng.ApplyConfig(bad); err == nil {
		t.Fatal("invalid denoise strength accepted")
	}
	badStage := protocol.Config{Version: 1, Stages: []protocol.Stage{{Enabled: true, Type: protocol.StageLowpass, FcHz: 5, Q: 1, GainDB: 0}}}
	if _, err := f.eng.ApplyConfig(badStage); err == nil {
		t.Fatal("invalid fc accepted")
	}
	after := len(filterType(parseAll(t, f.sent), protocol.TypeConfig))
	if after != before {
		t.Fatalf("invalid config sent %d packets", after-before)
	}

	// Superseded request: stale ACK is ignored; new ACK wins.
	seqA, _ := f.eng.ApplyConfig(cfg1)
	seqB, _ := f.eng.ApplyConfig(cfgDenoise)
	if seqA != 4 || seqB != 5 {
		t.Fatalf("seqs = %d,%d want 4,5", seqA, seqB)
	}
	f.eng.HandleDatagram(ackDatagram(t, sess, protocol.Ack{Version: 1, RefType: uint8(protocol.TypeConfig), Status: protocol.StatusOK, RefSeq: seqA}))
	snap = f.eng.Snapshot()
	if !snap.ConfigPending || snap.ConfigPendingSeq != seqB || snap.ConfigSeq != 2 {
		t.Fatalf("stale ACK applied: %+v", snap)
	}
	f.now = 180
	f.eng.HandleDatagram(ackDatagram(t, sess, protocol.Ack{Version: 1, RefType: uint8(protocol.TypeConfig), Status: protocol.StatusOK, RefSeq: seqB}))
	snap = f.eng.Snapshot()
	if snap.ConfigSeq != seqB || snap.ConfigPending {
		t.Fatalf("new ACK not applied: seq=%d pending=%v", snap.ConfigSeq, snap.ConfigPending)
	}
	eff, _ = f.eng.EffectiveConfig()
	if !eff.DenoiseEnabled || eff.DenoiseStrength != 80 {
		t.Fatalf("effective config = %+v", eff)
	}
}

func TestConfigASRFlags(t *testing.T) {
	const sess = 0x0A0B0C0D
	f := newFakeBoard(t, sess)
	f.now = 0
	f.eng.Start()
	f.sent = nil

	// ASR + vocal-source flags map to CONFIG bits 2 and 3.
	cfg := protocol.Config{Version: 1, ASREnabled: true, ASRVocalSource: true}
	seq, err := f.eng.ApplyConfig(cfg)
	if err != nil || seq != 1 {
		t.Fatalf("ApplyConfig seq=%d err=%v", seq, err)
	}
	configs := filterType(parseAll(t, f.sent), protocol.TypeConfig)
	if len(configs) != 1 {
		t.Fatalf("config packets = %d", len(configs))
	}
	if got, want := configs[0].payload[2], protocol.FlagASR|protocol.FlagASRVocalSource; got != want {
		t.Fatalf("config flags = 0x%02x, want 0x%02x", got, want)
	}
	decoded, err := protocol.DecodeConfig(configs[0].payload)
	if err != nil {
		t.Fatalf("DecodeConfig: %v", err)
	}
	if !decoded.ASREnabled || !decoded.ASRVocalSource || decoded.VocalEnabled {
		t.Fatalf("decoded config = %+v", decoded)
	}

	// ACK 6 (ASR unavailable) keeps the old effective config.
	f.now = 5
	f.eng.HandleDatagram(ackDatagram(t, sess, protocol.Ack{
		Version: 1, RefType: uint8(protocol.TypeConfig), Status: protocol.StatusASRUnavailable, RefSeq: seq,
	}))
	snap := f.eng.Snapshot()
	if snap.LastAck.OK || snap.LastAck.Status != protocol.StatusASRUnavailable ||
		!strings.Contains(snap.LastAck.Message, "ASR 服务不可用") {
		t.Fatalf("asr unavailable ack = %+v", snap.LastAck)
	}
	if _, ok := f.eng.EffectiveConfig(); ok {
		t.Fatal("rejected ASR config became effective")
	}

	// HW accel bit4 round-trips independently of the other flags.
	cfgHW := protocol.Config{Version: 1, HWAccel: true}
	seqHW, err := f.eng.ApplyConfig(cfgHW)
	if err != nil || seqHW != 2 {
		t.Fatalf("ApplyConfigHW seq=%d err=%v", seqHW, err)
	}
	configs = filterType(parseAll(t, f.sent), protocol.TypeConfig)
	hwLast := configs[len(configs)-1]
	if got, want := hwLast.payload[2], protocol.FlagHWAccel; got != want {
		t.Fatalf("flagsHW = 0x%02x, want 0x%02x", got, want)
	}
	decodedHW, err := protocol.DecodeConfig(hwLast.payload)
	if err != nil || !decodedHW.HWAccel || decodedHW.ASREnabled {
		t.Fatalf("decodedHW = %+v err=%v", decodedHW, err)
	}
	f.now = 8
	f.eng.HandleDatagram(ackDatagram(t, sess, protocol.Ack{
		Version: 1, RefType: uint8(protocol.TypeConfig), Status: protocol.StatusOK, RefSeq: seqHW,
	}))

	// Vocal page and ASR vocal-source checkbox are independent flags.
	cfg2 := protocol.Config{Version: 1, VocalEnabled: true, ASREnabled: true, ASRVocalSource: false}
	seq2, err := f.eng.ApplyConfig(cfg2)
	if err != nil || seq2 != 3 {
		t.Fatalf("ApplyConfig2 seq=%d err=%v", seq2, err)
	}
	configs = filterType(parseAll(t, f.sent), protocol.TypeConfig)
	last := configs[len(configs)-1]
	if got, want := last.payload[2], protocol.FlagVocal|protocol.FlagASR; got != want {
		t.Fatalf("flags2 = 0x%02x, want 0x%02x", got, want)
	}
	if last.payload[2]&protocol.FlagASRVocalSource != 0 {
		t.Fatal("asr_vocal_source set when checkbox disabled")
	}
	f.now = 10
	f.eng.HandleDatagram(ackDatagram(t, sess, protocol.Ack{
		Version: 1, RefType: uint8(protocol.TypeConfig), Status: protocol.StatusOK, RefSeq: seq2,
	}))
	eff, ok := f.eng.EffectiveConfig()
	if !ok || !eff.ASREnabled || !eff.VocalEnabled || eff.ASRVocalSource {
		t.Fatalf("effective config = %+v ok=%v", eff, ok)
	}
}

func TestJitterReorderLossDuplicateLate(t *testing.T) {
	const sess = 0x22334455
	f := newFakeBoard(t, sess)
	blocks := make([][]byte, 12)
	for i := range blocks {
		blocks[i] = make([]byte, protocol.AudioBytes)
		blocks[i][0] = byte(0x80 + i)
	}
	if err := f.eng.SetInput(blocks); err != nil {
		t.Fatalf("SetInput: %v", err)
	}
	f.now = 0
	f.eng.Start()

	// Buffer 6 packets (0,1,2,3,5,6) -> playout starts at t=0 (target 6).
	for _, pkt := range []struct {
		seq uint32
		tag byte
	}{{0, 10}, {1, 11}, {2, 12}, {3, 13}, {5, 15}, {6, 16}} {
		f.eng.HandleDatagram(audioDatagram(t, sess, pkt.seq, pkt.tag))
	}
	f.eng.Tick() // t=0: sends tx block 0, starts jitter, emits seq 0
	// At t=3: duplicate seq 2, then reordered seq 4 (arrives after 6).
	f.now = 3
	f.eng.HandleDatagram(audioDatagram(t, sess, 2, 99))
	f.eng.HandleDatagram(audioDatagram(t, sess, 4, 14))

	for tc := uint32(5); tc <= 140; tc += 5 {
		f.now = tc
		if tc == 110 {
			// Late: seq 1 was already played at t=105.
			f.eng.HandleDatagram(audioDatagram(t, sess, 1, 98))
		}
		f.eng.Tick()
	}

	if len(f.audio) != 9 {
		t.Fatalf("emitted blocks = %d, want 9 (seq 0..8)", len(f.audio))
	}
	wantTags := []byte{10, 11, 12, 13, 14, 15, 16}
	for i, tag := range wantTags {
		if f.audio[i][0] != tag {
			t.Fatalf("emitted[%d] tag = %d, want %d", i, f.audio[i][0], tag)
		}
	}
	for i := 7; i < 9; i++ {
		if f.audio[i][0] != 0 || f.audio[i][1] != 0 {
			t.Fatalf("missing slot %d not silence: %v", i, f.audio[i][:2])
		}
	}
	snap := f.eng.Snapshot()
	if snap.Reordered != 1 {
		t.Fatalf("reordered = %d, want 1", snap.Reordered)
	}
	if snap.Duplicate != 1 {
		t.Fatalf("duplicate = %d, want 1", snap.Duplicate)
	}
	if snap.Late != 1 {
		t.Fatalf("late = %d, want 1", snap.Late)
	}
	if snap.RxMissing != 2 {
		t.Fatalf("rxMissing = %d, want 2", snap.RxMissing)
	}
	if snap.Underruns != 1 {
		t.Fatalf("underrun episodes = %d, want 1", snap.Underruns)
	}
	if snap.RxBlocks != 7 {
		t.Fatalf("rxBlocks = %d, want 7", snap.RxBlocks)
	}
	if snap.RxAudioPackets != 9 {
		t.Fatalf("rxAudioPackets = %d, want 9", snap.RxAudioPackets)
	}
	if snap.JitterStarted != true {
		t.Fatal("jitter not started")
	}
	// Levels must be nonzero for the tagged blocks (small nonzero L sample).
	if snap.Levels.L <= 0 {
		t.Fatalf("levels = %+v", snap.Levels)
	}
}

func TestJitterStartAfter80ms(t *testing.T) {
	const sess = 0x55667788
	f := newFakeBoard(t, sess)
	blocks := make([][]byte, 20)
	for i := range blocks {
		blocks[i] = make([]byte, protocol.AudioBytes)
	}
	if err := f.eng.SetInput(blocks); err != nil {
		t.Fatalf("SetInput: %v", err)
	}
	f.now = 0
	f.eng.Start()
	for tc := uint32(5); tc <= 200; tc += 5 {
		f.now = tc
		if tc == 100 {
			// First board packets arrive after PC audio starts at t=100.
			for seq, tag := range []byte{31, 32, 33} {
				f.eng.HandleDatagram(audioDatagram(t, sess, uint32(seq), tag))
			}
		}
		f.eng.Tick()
		if tc < 180 && len(f.audio) != 0 {
			t.Fatalf("audio emitted at t=%d before 80 ms wait", tc)
		}
		if tc == 180 && len(f.audio) != 1 {
			t.Fatalf("audio at t=180 = %d, want 1", len(f.audio))
		}
	}
	if len(f.audio) != 5 {
		t.Fatalf("emitted = %d, want 5 (seq 0,1,2 + 2 silence)", len(f.audio))
	}
	if f.audio[0][0] != 31 || f.audio[1][0] != 32 || f.audio[2][0] != 33 {
		t.Fatalf("tags = %d,%d,%d", f.audio[0][0], f.audio[1][0], f.audio[2][0])
	}
	if snap := f.eng.Snapshot(); snap.RxMissing != 2 || snap.Underruns != 1 {
		t.Fatalf("missing=%d underruns=%d", snap.RxMissing, snap.Underruns)
	}
}

func TestFinishDrainCompletes(t *testing.T) {
	const sess = 0x89ABCDEF
	f := newFakeBoard(t, sess)
	blocks := [][]byte{makeBlock(0xA1), makeBlock(0xA2)}
	if err := f.eng.SetInput(blocks); err != nil {
		t.Fatalf("SetInput: %v", err)
	}
	f.now = 0
	f.eng.Start()

	for tc := uint32(100); tc <= 250; tc += 5 {
		f.now = tc
		f.eng.Tick()
		// Echo PC audio packet seq k back to the client at the same time slot.
		sentAudio := filterType(parseAll(t, f.sent), protocol.TypeAudioPC2Board)
		k := (tc - 100) / 5
		if int(k) < len(sentAudio) {
			p := sentAudio[k]
			if p.h.Seq != k {
				t.Fatalf("pc audio seq %d = %d", k, p.h.Seq)
			}
			f.eng.HandleDatagram(audioDatagram(t, sess, p.h.Seq, byte(0x40+k)))
		}
		if tc == 170 {
			if snap := f.eng.Snapshot(); snap.Phase != PhaseFinished {
				t.Fatalf("phase at t=170 = %s, want finished", snap.Phase)
			}
		}
	}
	snap := f.eng.Snapshot()
	if snap.Phase != PhaseFinished {
		t.Fatalf("phase = %s, want finished", snap.Phase)
	}
	if len(f.audio) != 8 {
		t.Fatalf("emitted blocks = %d, want 8", len(f.audio))
	}
	for i := range 8 {
		if want := byte(0x40 + i); f.audio[i][0] != want {
			t.Fatalf("emitted[%d] tag = %#x, want %#x", i, f.audio[i][0], want)
		}
	}
	if snap.RxMissing != 0 || snap.RxBlocks != 8 || snap.TotalTxAudio != 8 {
		t.Fatalf("drain stats = %+v", snap)
	}
	if snap.TxDataBlocks != 2 || snap.TxZeroBlocks != 6 {
		t.Fatalf("tx = data %d zero %d", snap.TxDataBlocks, snap.TxZeroBlocks)
	}
	var stopTimes []uint32
	for _, p := range filterType(parseAll(t, f.sent), protocol.TypeControl) {
		if cmd, _ := protocol.DecodeControl(p.payload); cmd == protocol.CmdStop {
			stopTimes = append(stopTimes, p.h.TimestampMs)
		}
	}
	if len(stopTimes) != 3 || stopTimes[0] != 135 || stopTimes[1] != 185 || stopTimes[2] != 235 {
		t.Fatalf("stop times = %v", stopTimes)
	}
}

func TestStatusSpectrumASRParsing(t *testing.T) {
	const sess = 0x01020304
	f := newFakeBoard(t, sess)
	f.now = 0
	f.eng.Start()

	st := protocol.Status{
		UptimeMs:        1234,
		Session:         sess,
		RxAudioPackets:  50,
		RxLost:          2,
		RxReordered:     3,
		TxAudioPackets:  49,
		TxDropped:       1,
		ProcessingUsAvg: 1500,
		ProcessingUsMax: 4200,
		ClippedSamples:  7,
		Flags: protocol.FlagPLReady | protocol.FlagNoiseReady | protocol.FlagASRReady |
			protocol.FlagStreamActive | protocol.FlagDenoiseActive | protocol.FlagVocalActive |
			protocol.FlagASRActive | protocol.FlagHWReady | protocol.FlagHWActive,
		ConfigSeq:    9,
		ModelVersion: 3,
	}
	f.now = 10
	f.eng.HandleDatagram(statusDatagram(t, sess, st))
	snap := f.eng.Snapshot()
	if !snap.HaveStatus || !snap.Connected {
		t.Fatal("status not applied")
	}
	if snap.Status.UptimeMs != 1234 || snap.Status.ClippedSamples != 7 || snap.Status.ProcessingUsAvg != 1500 {
		t.Fatalf("status view = %+v", snap.Status)
	}
	if snap.BoardConfigSeq != 9 || snap.Status.ModelVersion != 3 {
		t.Fatalf("board config/model = %d/%d", snap.BoardConfigSeq, snap.Status.ModelVersion)
	}
	if !snap.StatusFlags.PLReady || !snap.StatusFlags.NoiseReady || !snap.StatusFlags.ASRReady ||
		!snap.StatusFlags.StreamActive || !snap.StatusFlags.DenoiseActive || !snap.StatusFlags.VocalActive ||
		!snap.StatusFlags.ASRActive || !snap.StatusFlags.HWReady || !snap.StatusFlags.HWActive {
		t.Fatalf("flags = %+v", snap.StatusFlags)
	}
	if len(f.statuses) != 1 {
		t.Fatalf("OnStatus calls = %d", len(f.statuses))
	}

	// Spectrum.
	mags := make([]uint16, protocol.SpectrumBins)
	mags[0] = 10
	mags[5] = 65535
	payload, err := protocol.EncodeSpectrum(4242, mags)
	if err != nil {
		t.Fatalf("EncodeSpectrum: %v", err)
	}
	spPkt, _ := protocol.EncodePacket(protocol.TypeSpectrum, 0, sess, 0, 10, payload)
	f.now = 20
	f.eng.HandleDatagram(spPkt)
	snap = f.eng.Snapshot()
	if !snap.HaveSpectrum || snap.SpectrumSampleIndex != 4242 || len(snap.Spectrum) != 512 || snap.Spectrum[5] != 65535 {
		t.Fatalf("spectrum snapshot invalid")
	}
	if f.spectra != 1 {
		t.Fatalf("OnSpectrum calls = %d", f.spectra)
	}

	// ASR_RESULT: Chinese and English UTF-8 windows.
	asrDatagram := func(r protocol.ASRResult) []byte {
		payload, err := protocol.EncodeASR(r)
		if err != nil {
			t.Fatalf("EncodeASR: %v", err)
		}
		pkt, err := protocol.EncodePacket(protocol.TypeASRResult, 0, sess, 0, 25, payload)
		if err != nil {
			t.Fatalf("EncodePacket ASR: %v", err)
		}
		return pkt
	}
	var zhLang, enLang [8]byte
	copy(zhLang[:], "zh")
	copy(enLang[:], "en")
	zh := protocol.ASRResult{
		ResultSeq: 0, WindowStartMs: 0, WindowEndMs: 3000, Status: protocol.ASRStatusOK,
		Flags: protocol.ASRFlagFinal, Language: zhLang, Text: "你好，世界！这是歌词字幕。",
	}
	f.now = 25
	f.eng.HandleDatagram(asrDatagram(zh))
	snap = f.eng.Snapshot()
	if !snap.HaveASR || snap.ASR.Text != zh.Text || snap.ASR.Language != "zh" || !snap.ASR.Final ||
		snap.ASR.WindowStartMs != 0 || snap.ASR.WindowEndMs != 3000 || snap.ASR.Status != protocol.ASRStatusOK {
		t.Fatalf("zh asr snapshot = %+v", snap.ASR)
	}
	en := protocol.ASRResult{
		ResultSeq: 1, WindowStartMs: 1000, WindowEndMs: 4000, Status: protocol.ASRStatusOK,
		Flags: 0, Language: enLang, Text: "Hello world, this is a lyric line.",
	}
	f.now = 26
	f.eng.HandleDatagram(asrDatagram(en))
	snap = f.eng.Snapshot()
	if snap.ASR.Text != en.Text || snap.ASR.Language != "en" || snap.ASR.Final || snap.ASR.ResultSeq != 1 {
		t.Fatalf("en asr snapshot = %+v", snap.ASR)
	}

	// Empty (status 2) and error (status 1) windows are preserved with language fallback.
	empty := protocol.ASRResult{ResultSeq: 2, Status: protocol.ASRStatusEmpty, Text: "", Flags: protocol.ASRFlagFinal}
	f.now = 27
	f.eng.HandleDatagram(asrDatagram(empty))
	snap = f.eng.Snapshot()
	if snap.ASR.Status != protocol.ASRStatusEmpty || snap.ASR.Text != "" || snap.ASR.Language != "unknown" {
		t.Fatalf("empty asr snapshot = %+v", snap.ASR)
	}

	// Invalid UTF-8 bytes are replaced rather than breaking the UI.
	bad := protocol.ASRResult{
		ResultSeq: 3, WindowStartMs: 2000, WindowEndMs: 5000, Status: protocol.ASRStatusError,
		Flags: protocol.ASRFlagFinal, Language: [8]byte{'e', 'n'}, Text: string([]byte{0xff, 0xfe, 'o', 'k'}),
	}
	f.now = 28
	f.eng.HandleDatagram(asrDatagram(bad))
	snap = f.eng.Snapshot()
	if strings.ContainsRune(snap.ASR.Text, utf8.RuneError) == false || !strings.Contains(snap.ASR.Text, "ok") {
		t.Fatalf("invalid utf8 not sanitized: %q", snap.ASR.Text)
	}

	// 25 total results (4 above + 21 more) -> history capped at last 20.
	for k := range 21 {
		var lang [8]byte
		if k%2 == 0 {
			copy(lang[:], "zh")
		} else {
			copy(lang[:], "en")
		}
		text := "中文歌词 " + strconv.Itoa(k)
		if k%2 == 1 {
			text = "english lyric " + strconv.Itoa(k)
		}
		r := protocol.ASRResult{
			ResultSeq: uint32(4 + k), WindowStartMs: uint32(k * 1000), WindowEndMs: uint32(k*1000 + 3000),
			Status: protocol.ASRStatusOK, Flags: protocol.ASRFlagFinal, Language: lang, Text: text,
		}
		f.now = uint32(29 + k)
		f.eng.HandleDatagram(asrDatagram(r))
	}
	snap = f.eng.Snapshot()
	if len(snap.ASRHistory) != 20 {
		t.Fatalf("asr history = %d, want 20", len(snap.ASRHistory))
	}
	if snap.ASRHistory[0].ResultSeq != 5 || snap.ASRHistory[19].ResultSeq != 24 {
		t.Fatalf("asr history range = %d..%d", snap.ASRHistory[0].ResultSeq, snap.ASRHistory[19].ResultSeq)
	}
	if snap.ASR.ResultSeq != 24 || snap.ASR.Text != "中文歌词 20" || snap.ASR.Language != "zh" {
		t.Fatalf("latest asr = %+v", snap.ASR)
	}
	seenZh, seenEn := false, false
	for i, r := range snap.ASRHistory {
		if r.Language == "zh" && strings.Contains(r.Text, "中文歌词") {
			seenZh = true
		}
		if r.Language == "en" && strings.Contains(r.Text, "english lyric") {
			seenEn = true
		}
		if r.AtMs != uint32(29+i+1) {
			t.Fatalf("history[%d] AtMs = %d", i, r.AtMs)
		}
	}
	if !seenZh || !seenEn {
		t.Fatalf("asr history missing zh/en: zh=%v en=%v", seenZh, seenEn)
	}
	if len(f.asr) != 25 {
		t.Fatalf("OnASR calls = %d, want 25", len(f.asr))
	}

	// PONG RTT and estimated latency formula.
	f.now = 60
	pongPayload := protocol.EncodePong(protocol.Pong{ClientMs: 50, BoardMs: 99})
	pongPkt, _ := protocol.EncodePacket(protocol.TypePong, 0, sess, 7, 60, pongPayload)
	f.eng.HandleDatagram(pongPkt)
	snap = f.eng.Snapshot()
	if snap.RTTMs != 10 {
		t.Fatalf("rtt = %d, want 10", snap.RTTMs)
	}
	wantLatency := 5.0 + 30.0 + 5.0 + 1.5
	if snap.EstimatedLatencyMs < wantLatency-0.01 || snap.EstimatedLatencyMs > wantLatency+0.01 {
		t.Fatalf("estimated latency = %v, want %v", snap.EstimatedLatencyMs, wantLatency)
	}

	// Session mismatch and malformed packets are counted and ignored.
	otherSession := statusDatagram(t, sess+1, st)
	f.eng.HandleDatagram(otherSession)
	badMagic := append([]byte(nil), otherSession...)
	badMagic[0] = 'X'
	f.eng.HandleDatagram(badMagic)
	unknownPayload := []byte{1, 2, 3}
	unknown, _ := protocol.EncodePacket(protocol.PacketType(99), 0, sess, 0, 30, unknownPayload)
	f.eng.HandleDatagram(unknown)
	snap = f.eng.Snapshot()
	if snap.SessionMismatch != 1 {
		t.Fatalf("session mismatch = %d, want 1", snap.SessionMismatch)
	}
	if snap.BadPackets != 2 {
		t.Fatalf("bad packets = %d, want 2", snap.BadPackets)
	}
	// Status must be unchanged by the rejected packets.
	if snap.Status.UptimeMs != 1234 {
		t.Fatalf("status mutated by mismatched packet: %d", snap.Status.UptimeMs)
	}
}

func TestPauseResumeAndStop(t *testing.T) {
	const sess = 0x66778899
	f := newFakeBoard(t, sess)
	blocks := make([][]byte, 20)
	for i := range blocks {
		blocks[i] = make([]byte, protocol.AudioBytes)
		blocks[i][0] = byte(i + 1)
	}
	if err := f.eng.SetInput(blocks); err != nil {
		t.Fatalf("SetInput: %v", err)
	}
	if err := f.eng.Pause(); err == nil {
		t.Fatal("Pause on idle succeeded")
	}
	f.now = 0
	f.eng.Start()
	for tc := uint32(5); tc <= 100; tc += 5 {
		f.now = tc
		f.eng.Tick()
	}
	if got := len(filterType(parseAll(t, f.sent), protocol.TypeAudioPC2Board)); got != 1 {
		t.Fatalf("audio at t=100 = %d, want 1", got)
	}
	f.now = 102
	if err := f.eng.Pause(); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if snap := f.eng.Snapshot(); snap.Phase != PhasePaused {
		t.Fatalf("phase = %s", snap.Phase)
	}
	for tc := uint32(105); tc <= 195; tc += 5 {
		f.now = tc
		f.eng.Tick()
	}
	if got := len(filterType(parseAll(t, f.sent), protocol.TypeAudioPC2Board)); got != 1 {
		t.Fatalf("audio sent while paused: %d", got)
	}
	f.now = 200
	if err := f.eng.Resume(); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	f.eng.Tick()
	audios := filterType(parseAll(t, f.sent), protocol.TypeAudioPC2Board)
	if len(audios) != 2 || audios[1].h.Seq != 1 || audios[1].payload[0] != 2 {
		t.Fatalf("resume audio = %d", len(audios))
	}

	// Stop sends STOP x3 (immediately, +50 ms, +100 ms) and returns to idle.
	f.now = 205
	f.eng.Stop()
	if snap := f.eng.Snapshot(); snap.Phase != PhaseIdle {
		t.Fatalf("phase after stop = %s", snap.Phase)
	}
	f.now = 255
	f.eng.Tick()
	f.now = 305
	f.eng.Tick()
	var stopTimes []uint32
	for _, p := range filterType(parseAll(t, f.sent), protocol.TypeControl) {
		if cmd, _ := protocol.DecodeControl(p.payload); cmd == protocol.CmdStop {
			stopTimes = append(stopTimes, p.h.TimestampMs)
		}
	}
	if len(stopTimes) != 3 || stopTimes[0] != 205 || stopTimes[1] != 255 || stopTimes[2] != 305 {
		t.Fatalf("stop times = %v", stopTimes)
	}

	// Packets arriving after Stop are ignored and do not change counters.
	before := f.eng.Snapshot()
	f.now = 306
	f.eng.HandleDatagram(audioDatagram(t, sess, 0, 42))
	after := f.eng.Snapshot()
	if after.RxAudioPackets != before.RxAudioPackets || after.Phase != PhaseIdle {
		t.Fatalf("audio after stop was processed: %+v", after)
	}
}

func TestClientUDPStartPingAndPong(t *testing.T) {
	board, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("listen fake board: %v", err)
	}
	defer board.Close()

	const sess = 0x11223344
	c, err := NewClient(Options{
		BindAddr: "127.0.0.1:0",
		Target:   board.LocalAddr().String(),
		Session:  sess,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer c.Close()
	if c.LocalAddr() == "" {
		t.Fatal("LocalAddr empty")
	}
	c.Start()

	if err := board.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	buf := make([]byte, 2048)
	var sawStart, sawPing bool
	var from *net.UDPAddr
	var pingPkt []byte
	for !sawStart || !sawPing {
		n, addr, err := board.ReadFromUDP(buf)
		if err != nil {
			t.Fatalf("fake board read: %v", err)
		}
		from = addr
		h, payload, err := protocol.DecodePacket(buf[:n])
		if err != nil {
			t.Fatalf("decode sent packet: %v", err)
		}
		if h.Session != sess {
			t.Fatalf("session = %#x, want %#x", h.Session, sess)
		}
		switch h.Type {
		case protocol.TypeControl:
			cmd, err := protocol.DecodeControl(payload)
			if err != nil || cmd != protocol.CmdStart {
				t.Fatalf("control cmd = %v, %v", cmd, err)
			}
			sawStart = true
		case protocol.TypePing:
			pingPkt = append([]byte(nil), buf[:n]...)
			sawPing = true
		}
	}

	pingH, pingPayload, err := protocol.DecodePacket(pingPkt)
	if err != nil {
		t.Fatalf("decode ping: %v", err)
	}
	ping, err := protocol.DecodePing(pingPayload)
	if err != nil {
		t.Fatalf("DecodePing: %v", err)
	}
	pongPayload := protocol.EncodePong(protocol.Pong{ClientMs: ping.ClientMs, BoardMs: 777})
	pong, err := protocol.EncodePacket(protocol.TypePong, 0, pingH.Session, pingH.Seq, 0, pongPayload)
	if err != nil {
		t.Fatalf("EncodePacket pong: %v", err)
	}
	if _, err := board.WriteToUDP(pong, from); err != nil {
		t.Fatalf("WriteToUDP pong: %v", err)
	}

	deadline := time.Now().Add(time.Second)
	for {
		snap := c.Snapshot()
		if snap.Connected && snap.BoardMs == 777 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pong not processed: %+v", snap)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
