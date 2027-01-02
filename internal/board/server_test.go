package board

import (
	"context"
	"errors"
	"math"
	"net"
	"testing"
	"time"

	"github.com/userzbb/undergraduate_design/internal/dsp"
	"github.com/userzbb/undergraduate_design/internal/protocol"
)

func TestPingPongAndLastValidSource(t *testing.T) {
	e := newEnv(t, nil)
	e.clock.Set(123)
	e.ping(42, 7, 555)
	ps := e.packets(protocol.TypePong)
	if len(ps) != 1 {
		t.Fatalf("pong count = %d", len(ps))
	}
	p := ps[0]
	if p.hdr.Session != 42 || p.hdr.Seq != 7 || p.hdr.Type != protocol.TypePong {
		t.Fatalf("pong header = %+v", p.hdr)
	}
	pong, err := protocol.DecodePong(p.payload)
	if err != nil {
		t.Fatal(err)
	}
	if pong.ClientMs != 555 || pong.BoardMs != 123 {
		t.Fatalf("pong = %+v", pong)
	}
	if p.to.Port != 9101 {
		t.Fatalf("pong destination = %v", p.to)
	}

	// Malformed packet from another address must not change the reply target.
	other := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 2), Port: 9200}
	e.srv.HandlePacket([]byte("XXXX"), other)
	badMagic := append([]byte(nil), mustPacket(t, protocol.TypePing, 42, 8, 0, protocol.EncodePing(protocol.Ping{ClientMs: 1}))...)
	badMagic[0] = 'X'
	e.srv.HandlePacket(badMagic, other)
	if got := len(e.packets(protocol.TypePong)); got != 1 {
		t.Fatalf("malformed packets produced pong")
	}
	// Tick uses last valid source (original).
	e.clock.Set(123 + 200)
	e.srv.Tick(e.clock.NowMs())
	st := e.packets(protocol.TypeStatus)
	if len(st) != 1 || st[0].to.Port != 9101 {
		t.Fatalf("status destination = %+v", st)
	}

	// A valid ping from the new address moves the reply target.
	e.srv.HandlePacket(mustPacket(t, protocol.TypePing, 42, 9, 0, protocol.EncodePing(protocol.Ping{ClientMs: 2})), other)
	e.clock.Set(123 + 400)
	e.srv.Tick(e.clock.NowMs())
	st = e.packets(protocol.TypeStatus)
	if len(st) != 2 || st[1].to.Port != 9200 || st[1].to.IP.Equal(net.IPv4(127, 0, 0, 2)) == false {
		t.Fatalf("status did not move to new source: %+v", st[len(st)-1].to)
	}
}

func mustPacket(t *testing.T, typ protocol.PacketType, session, seq, ts uint32, payload []byte) []byte {
	t.Helper()
	pkt, err := protocol.EncodePacket(typ, 0, session, seq, ts, payload)
	if err != nil {
		t.Fatalf("EncodePacket: %v", err)
	}
	return pkt
}

func TestMalformedAndIgnoredPackets(t *testing.T) {
	e := newEnv(t, nil)
	e.ping(1, 0, 0)
	before := len(e.snapshot())
	e.srv.HandlePacket([]byte{1, 2, 3}, e.from)
	e.srv.HandlePacket(nil, e.from)
	e.srv.HandlePacket(make([]byte, 32), e.from) // bad magic
	// Session zero is invalid.
	z := mustPacket(t, protocol.TypePing, 0, 1, 0, protocol.EncodePing(protocol.Ping{ClientMs: 1}))
	e.srv.HandlePacket(z, e.from)
	// Wrong payload length for a known type.
	badLen := make([]byte, 32+4)
	copy(badLen, []byte("ZAS1"))
	badLen[4] = byte(protocol.TypePing)
	badLen[6] = 32
	badLen[8] = 1
	badLen[20] = 4
	e.srv.HandlePacket(badLen, e.from)
	// Unknown type (7 reserved).
	unk := make([]byte, 32)
	copy(unk, []byte("ZAS1"))
	unk[4] = 7
	unk[6] = 32
	unk[8] = 1
	e.srv.HandlePacket(unk, e.from)
	if got := len(e.snapshot()); got != before {
		t.Fatalf("malformed/unknown packets produced replies: %d -> %d", before, got)
	}
	if e.srv.invalidPackets < 5 {
		t.Fatalf("invalid packet counter = %d", e.srv.invalidPackets)
	}
}

func TestControlAndSessionHandling(t *testing.T) {
	e := newEnv(t, nil)
	block := make([]int16, audioBlockSamples)

	// START establishes the session and resets output sequence.
	e.control(111, 1, protocol.CmdStart)
	ack := decodeAck(t, e.lastPacket(protocol.TypeAck))
	if ack.Status != 0 || ack.RefType != 8 || ack.RefSeq != 1 {
		t.Fatalf("start ack = %+v", ack)
	}
	if !e.srv.streamActive || e.srv.session != 111 {
		t.Fatalf("stream state active=%v session=%d", e.srv.streamActive, e.srv.session)
	}
	e.audio(111, 0, block)
	e.audio(111, 1, block)
	outs := e.packets(protocol.TypeAudioBoard2PC)
	if len(outs) != 2 || outs[0].hdr.Seq != 0 || outs[1].hdr.Seq != 1 || outs[0].hdr.Session != 111 {
		t.Fatalf("audio output seq/session wrong: %+v", outs)
	}

	// Idempotent START on the active same session does not reset state.
	e.control(111, 2, protocol.CmdStart)
	e.audio(111, 2, block)
	outs = e.packets(protocol.TypeAudioBoard2PC)
	if len(outs) != 3 || outs[2].hdr.Seq != 2 {
		t.Fatalf("idempotent start reset output seq: last seq = %d", outs[len(outs)-1].hdr.Seq)
	}

	// Audio with a different session while active is dropped.
	e.resetCaptured()
	e.audio(333, 0, block)
	if len(e.packets(protocol.TypeAudioBoard2PC)) != 0 {
		t.Fatal("session-mismatched audio was processed")
	}
	// Non-audio with mismatched session while active is dropped (no ACK).
	e.control(333, 3, protocol.CmdStop)
	if len(e.packets(protocol.TypeAck)) != 0 {
		t.Fatal("session-mismatched control ACKed")
	}

	// CONTROL START with a new session adopts it and resets output seq to 0.
	e.resetCaptured()
	e.control(222, 1, protocol.CmdStart)
	e.audio(222, 0, block)
	outs = e.packets(protocol.TypeAudioBoard2PC)
	if len(outs) != 1 || outs[0].hdr.Session != 222 || outs[0].hdr.Seq != 0 {
		t.Fatalf("new session output = %+v", outs)
	}
	if e.srv.rxAudioPackets != 1 || e.srv.txAudioPackets != 1 {
		t.Fatalf("counters not reset for new session: rx=%d tx=%d", e.srv.rxAudioPackets, e.srv.txAudioPackets)
	}

	// STOP returns OK, makes stream inactive, is idempotent without stream.
	e.resetCaptured()
	e.control(222, 2, protocol.CmdStop)
	ack = decodeAck(t, e.lastPacket(protocol.TypeAck))
	if ack.Status != 0 || ack.RefType != 8 {
		t.Fatalf("stop ack = %+v", ack)
	}
	if e.srv.streamActive {
		t.Fatal("stream still active after STOP")
	}
	e.resetCaptured()
	e.control(222, 3, protocol.CmdStop)
	ack = decodeAck(t, e.lastPacket(protocol.TypeAck))
	if ack.Status != 0 {
		t.Fatalf("idle stop ack status = %d", ack.Status)
	}

	// RESET_DSP with no active stream returns status 4.
	e.resetCaptured()
	e.control(222, 4, protocol.CmdResetDSP)
	ack = decodeAck(t, e.lastPacket(protocol.TypeAck))
	if ack.Status != protocol.StatusNoStream || ack.RefSeq != 4 {
		t.Fatalf("idle reset ack = %+v", ack)
	}

	// Active RESET_DSP returns OK and resets filter/STFT state.
	e.control(222, 5, protocol.CmdStart)
	e.resetCaptured()
	e.control(222, 6, protocol.CmdResetDSP)
	ack = decodeAck(t, e.lastPacket(protocol.TypeAck))
	if ack.Status != 0 || ack.RefSeq != 6 {
		t.Fatalf("active reset ack = %+v", ack)
	}
	if !e.srv.streamActive {
		t.Fatal("RESET_DSP stopped the stream")
	}

	// New audio session while idle restarts streaming and resets seq.
	e.control(222, 7, protocol.CmdStop)
	e.resetCaptured()
	e.audio(444, 0, block)
	outs = e.packets(protocol.TypeAudioBoard2PC)
	if len(outs) != 1 || outs[0].hdr.Session != 444 || outs[0].hdr.Seq != 0 {
		t.Fatalf("idle new-session audio output = %+v", outs)
	}
}

func decodeAck(t *testing.T, p decodedPacket) protocol.Ack {
	t.Helper()
	ack, err := protocol.DecodeAck(p.payload)
	if err != nil {
		t.Fatalf("DecodeAck: %v", err)
	}
	return ack
}

func TestConfigAckErrorsKeepOldConfigAndLEDs(t *testing.T) {
	e := newEnv(t, nil)
	e.control(77, 1, protocol.CmdStart)
	stage := protocol.Stage{Enabled: true, Type: protocol.StageLowpass, FcHz: 1000, Q: 0.70710678}
	good := protocol.Config{Version: 1, Stages: []protocol.Stage{stage}}
	e.config(77, 10, good)
	ack := decodeAck(t, e.lastPacket(protocol.TypeAck))
	if ack.Status != protocol.StatusOK || ack.RefType != 3 || ack.RefSeq != 10 {
		t.Fatalf("good config ack = %+v", ack)
	}
	if e.srv.cfgSeq != 10 || len(e.srv.cfg.Stages) != 1 {
		t.Fatalf("config not applied: seq=%d stages=%d", e.srv.cfgSeq, len(e.srv.cfg.Stages))
	}
	// stream bit + processing bit (enabled EQ stage).
	if got := e.pl.LEDs(); got != 0x03 {
		t.Fatalf("LEDs after stream+eq = %04b, want 0011", got)
	}
	basePayload, err := protocol.EncodeConfig(good)
	if err != nil {
		t.Fatal(err)
	}

	// Status 1: bad version.
	badVer := append([]byte(nil), basePayload...)
	badVer[0] = 2
	e.resetCaptured()
	e.sendConfigRaw(77, 11, badVer)
	ack = decodeAck(t, e.lastPacket(protocol.TypeAck))
	if ack.Status != protocol.StatusBadVersion || ack.RefSeq != 11 {
		t.Fatalf("bad version ack = %+v", ack)
	}
	if e.srv.cfgSeq != 10 || len(e.srv.cfg.Stages) != 1 || e.srv.cfg.Stages[0].FcHz != 1000 {
		t.Fatal("bad version changed config")
	}
	if got := e.pl.LEDs(); got != 0x0B {
		t.Fatalf("LEDs after config error = %04b, want 1011", got)
	}

	// Status 2: bad stage count.
	badStages := append([]byte(nil), basePayload...)
	badStages[3] = 7
	e.resetCaptured()
	e.sendConfigRaw(77, 12, badStages)
	ack = decodeAck(t, e.lastPacket(protocol.TypeAck))
	if ack.Status != protocol.StatusBadStages || ack.RefSeq != 12 {
		t.Fatalf("bad stages ack = %+v", ack)
	}
	if e.srv.cfgSeq != 10 {
		t.Fatal("bad stages changed config")
	}

	// Status 3: bad params (fc = 5 Hz in stage 0).
	badParams := append([]byte(nil), basePayload...)
	// 5.0 float32 = 0x40a00000 little-endian: 00 00 a0 40
	badParams[12] = 0x00
	badParams[13] = 0x00
	badParams[14] = 0xA0
	badParams[15] = 0x40
	e.resetCaptured()
	e.sendConfigRaw(77, 13, badParams)
	ack = decodeAck(t, e.lastPacket(protocol.TypeAck))
	if ack.Status != protocol.StatusBadParams || ack.RefSeq != 13 {
		t.Fatalf("bad params ack = %+v", ack)
	}
	if e.srv.cfgSeq != 10 {
		t.Fatal("bad params changed config")
	}

	// Successful CONFIG clears attention bit.
	e.resetCaptured()
	e.config(77, 14, protocol.Config{Version: 1})
	ack = decodeAck(t, e.lastPacket(protocol.TypeAck))
	if ack.Status != 0 || e.srv.cfgSeq != 14 || len(e.srv.cfg.Stages) != 0 {
		t.Fatalf("recovery config ack = %+v seq=%d", ack, e.srv.cfgSeq)
	}
	if got := e.pl.LEDs(); got != 0x01 {
		t.Fatalf("LEDs after recovery = %04b, want 0001", got)
	}

	// Status 5: denoise without a noise profile.
	e.resetCaptured()
	e.config(77, 15, protocol.Config{Version: 1, DenoiseEnabled: true, DenoiseStrength: 80})
	ack = decodeAck(t, e.lastPacket(protocol.TypeAck))
	if ack.Status != protocol.StatusNoNoiseProfile || ack.RefSeq != 15 {
		t.Fatalf("denoise no profile ack = %+v", ack)
	}
	if e.srv.cfg.DenoiseEnabled {
		t.Fatal("denoise enabled despite status 5")
	}

	// Status 6: ASR enabled without configured URL.
	e.resetCaptured()
	e.config(77, 16, protocol.Config{Version: 1, ASREnabled: true})
	ack = decodeAck(t, e.lastPacket(protocol.TypeAck))
	if ack.Status != protocol.StatusASRUnavailable || ack.RefSeq != 16 {
		t.Fatalf("asr unavailable ack = %+v", ack)
	}
	if e.srv.cfg.ASREnabled {
		t.Fatal("asr enabled despite status 6")
	}

	// Status 4: noise_learn without an active stream.
	e.control(77, 2, protocol.CmdStop)
	e.resetCaptured()
	e.config(77, 17, protocol.Config{Version: 1, NoiseLearn: true})
	ack = decodeAck(t, e.lastPacket(protocol.TypeAck))
	if ack.Status != protocol.StatusNoStream || ack.RefSeq != 17 {
		t.Fatalf("noise learn no stream ack = %+v", ack)
	}
	if e.srv.noiseLearn {
		t.Fatal("noise learning started without stream")
	}
}

func TestConfigASRFlagsAndStatus(t *testing.T) {
	e := newEnv(t, func(o *Options) {
		o.ASR = newASRClient(t, "http://127.0.0.1:1", "auto", time.Second)
	})
	e.control(5, 1, protocol.CmdStart)
	e.config(5, 2, protocol.Config{Version: 1, ASREnabled: true, ASRVocalSource: true})
	ack := decodeAck(t, e.lastPacket(protocol.TypeAck))
	if ack.Status != 0 {
		t.Fatalf("asr config ack = %+v", ack)
	}
	if !e.srv.cfg.ASREnabled || !e.srv.cfg.ASRVocalSource {
		t.Fatalf("asr config not applied: %+v", e.srv.cfg)
	}
	e.clock.Set(200)
	e.srv.Tick(200)
	st, err := protocol.DecodeStatus(e.lastPacket(protocol.TypeStatus).payload)
	if err != nil {
		t.Fatal(err)
	}
	if !st.HasFlag(protocol.FlagASRReady) || !st.HasFlag(protocol.FlagASRActive) {
		t.Fatalf("status flags = %08b, want ASR ready+active", st.Flags)
	}
	// LEDs: stream + ASR (vocal source alone does not set processing).
	if got := e.pl.LEDs(); got != 0x05 {
		t.Fatalf("LEDs = %04b, want 0101", got)
	}
	// Unconfigured ASR client (empty URL) also yields status 6.
	e2 := newEnv(t, func(o *Options) {
		o.ASR = newASRClient(t, "", "auto", time.Second)
	})
	e2.control(6, 1, protocol.CmdStart)
	e2.config(6, 2, protocol.Config{Version: 1, ASREnabled: true})
	ack = decodeAck(t, e2.lastPacket(protocol.TypeAck))
	if ack.Status != protocol.StatusASRUnavailable {
		t.Fatalf("empty url asr ack = %+v", ack)
	}
}

func TestReorderLossAndCounters(t *testing.T) {
	e := newEnv(t, nil)
	e.control(9, 1, protocol.CmdStart)
	block := make([]int16, audioBlockSamples)

	// Out-of-order seq 1 arrives first: buffered, no output until 15 ms.
	e.audio(9, 1, block)
	if len(e.packets(protocol.TypeAudioBoard2PC)) != 0 {
		t.Fatal("out-of-order packet processed immediately")
	}
	if e.srv.rxReordered != 1 || !e.srv.hasGap {
		t.Fatalf("reordered=%d hasGap=%v", e.srv.rxReordered, e.srv.hasGap)
	}
	e.clock.Set(14)
	e.srv.Tick(14)
	if len(e.packets(protocol.TypeAudioBoard2PC)) != 0 {
		t.Fatal("flushed before 15 ms")
	}
	e.clock.Set(15)
	e.srv.Tick(15)
	outs := e.packets(protocol.TypeAudioBoard2PC)
	if len(outs) != 2 || outs[0].hdr.Seq != 0 || outs[1].hdr.Seq != 1 {
		t.Fatalf("timeout flush outputs = %d, seqs wrong", len(outs))
	}
	if e.srv.rxLost != 1 {
		t.Fatalf("rxLost = %d, want 1", e.srv.rxLost)
	}

	// Duplicate of seq 1 counts as duplicate; old seq counts as late.
	e.audio(9, 1, block)
	if e.srv.duplicates != 1 {
		t.Fatalf("duplicates = %d", e.srv.duplicates)
	}
	// Reorder within window: 4, 3, then 2 drains 2,3,4 in order.
	e.resetCaptured()
	e.audio(9, 4, block)
	e.audio(9, 3, block)
	if len(e.packets(protocol.TypeAudioBoard2PC)) != 0 {
		t.Fatal("pending packets processed before gap filled")
	}
	if e.srv.rxReordered != 3 { // 4, 3 (plus 1 earlier)
		t.Fatalf("rxReordered = %d, want 3", e.srv.rxReordered)
	}
	e.audio(9, 2, block)
	outs = e.packets(protocol.TypeAudioBoard2PC)
	if len(outs) != 3 || outs[0].hdr.Seq != 2 || outs[1].hdr.Seq != 3 || outs[2].hdr.Seq != 4 {
		t.Fatalf("drained outputs wrong: %d", len(outs))
	}
	if e.srv.hasGap {
		t.Fatal("gap not cleared after drain")
	}

	// Window overflow: seq 9 from nextSeq=5 fills 5..8 with silence.
	e.resetCaptured()
	e.clock.Set(100)
	e.audio(9, 9, block)
	outs = e.packets(protocol.TypeAudioBoard2PC)
	if len(outs) != 5 {
		t.Fatalf("overflow outputs = %d, want 5", len(outs))
	}
	for i, o := range outs {
		if o.hdr.Seq != uint32(5+i) {
			t.Fatalf("overflow seq[%d] = %d", i, o.hdr.Seq)
		}
	}
	if e.srv.rxLost != 1+4 {
		t.Fatalf("rxLost = %d, want 5", e.srv.rxLost)
	}

	// Late packet (older than window): nextSeq=10, seq=5 is 5 behind.
	e.audio(9, 5, block)
	if e.srv.late != 1 {
		t.Fatalf("late = %d, want 1", e.srv.late)
	}
	// Window overflow counters did not count as reordered; input frames = 10 blocks.
	if e.srv.inputFrames != 10*audioBlockFrames {
		t.Fatalf("inputFrames = %d", e.srv.inputFrames)
	}
}

func TestStatusAndSpectrumScheduling(t *testing.T) {
	e := newEnv(t, nil)
	e.ping(3, 1, 100) // first packet at t=0 sets schedules
	e.clock.Set(49)
	e.srv.Tick(49)
	if len(e.packets(protocol.TypeSpectrum)) != 0 || len(e.packets(protocol.TypeStatus)) != 0 {
		t.Fatal("early periodic packet")
	}
	e.clock.Set(50)
	e.srv.Tick(50) // spectrum 1
	e.clock.Set(100)
	e.srv.Tick(100) // spectrum 2
	e.clock.Set(150)
	e.srv.Tick(150) // spectrum 3
	e.clock.Set(200)
	e.srv.Tick(200) // status 1 + spectrum 4
	if got := len(e.packets(protocol.TypeSpectrum)); got != 4 {
		t.Fatalf("spectrum count at 200ms = %d, want 4", got)
	}
	if got := len(e.packets(protocol.TypeStatus)); got != 1 {
		t.Fatalf("status count at 200ms = %d, want 1", got)
	}
	// Jump to 500ms: one status (400 due? 500 triggers once at t>=400) and
	// one spectrum, not a catch-up burst.
	e.clock.Set(500)
	e.srv.Tick(500)
	if got := len(e.packets(protocol.TypeStatus)); got != 2 {
		t.Fatalf("status count after jump = %d, want 2", got)
	}
	if got := len(e.packets(protocol.TypeSpectrum)); got != 5 {
		t.Fatalf("spectrum count after jump = %d, want 5", got)
	}
	st, err := protocol.DecodeStatus(e.lastPacket(protocol.TypeStatus).payload)
	if err != nil {
		t.Fatal(err)
	}
	if st.UptimeMs != 500 || st.Session != 3 || st.Flags&protocol.FlagPLReady == 0 {
		t.Fatalf("status = %+v", st)
	}
}

func TestAudioCountersStatusAndProcessingMetrics(t *testing.T) {
	e := newEnv(t, nil)
	e.control(10, 1, protocol.CmdStart)
	e.clock.Set(0)
	// Feed 10 blocks with a live signal.
	feedBlock := func(i int) []int16 {
		return stereoBlock(1000, 0.3, 1000, 0.3, i*audioBlockFrames)
	}
	e.feedAudio(10, 0, 10, feedBlock)
	e.clock.Set(200)
	e.srv.Tick(200)
	st, err := protocol.DecodeStatus(e.lastPacket(protocol.TypeStatus).payload)
	if err != nil {
		t.Fatal(err)
	}
	if st.Session != 10 || st.RxAudioPackets != 10 || st.TxAudioPackets != 10 || st.RxLost != 0 || st.RxReordered != 0 {
		t.Fatalf("status counters = %+v", st)
	}
	if st.Flags&protocol.FlagStreamActive == 0 || st.Flags&protocol.FlagPLReady == 0 {
		t.Fatalf("status flags = %08b", st.Flags)
	}
	if st.Flags&(protocol.FlagNoiseReady|protocol.FlagNoiseLearning|protocol.FlagDenoiseActive|protocol.FlagVocalActive|protocol.FlagASRReady|protocol.FlagASRActive) != 0 {
		t.Fatalf("unexpected status flags = %08b", st.Flags)
	}
	if st.ProcessingUsMax < st.ProcessingUsAvg {
		t.Fatalf("proc max %d < avg %d", st.ProcessingUsMax, st.ProcessingUsAvg)
	}
	if st.ClippedSamples != 0 {
		t.Fatalf("clipped = %d", st.ClippedSamples)
	}
	sp := e.lastPacket(protocol.TypeSpectrum)
	idx, mags, err := protocol.DecodeSpectrum(sp.payload)
	if err != nil {
		t.Fatal(err)
	}
	if idx != 10*audioBlockFrames {
		t.Fatalf("spectrum sample_index = %d, want %d", idx, 10*audioBlockFrames)
	}
	if len(mags) != 512 {
		t.Fatalf("bins = %d", len(mags))
	}
}

func TestOutputLatencyFIFOAlignment(t *testing.T) {
	e := newEnv(t, nil)
	e.control(11, 1, protocol.CmdStart)
	const blocks = 20
	const totalFrames = blocks * audioBlockFrames
	inL := make([]int16, totalFrames)
	inR := make([]int16, totalFrames)
	for f := range totalFrames {
		inL[f] = int16((f*37)%20000 - 10000)
		inR[f] = int16(-((f * 53) % 18000) + 9000)
	}
	for b := range blocks {
		blk := make([]int16, audioBlockSamples)
		for i := range audioBlockFrames {
			blk[2*i] = inL[b*audioBlockFrames+i]
			blk[2*i+1] = inR[b*audioBlockFrames+i]
		}
		e.audio(11, uint32(b), blk)
	}
	outs := e.packets(protocol.TypeAudioBoard2PC)
	if len(outs) != blocks {
		t.Fatalf("outputs = %d, want %d", len(outs), blocks)
	}
	outL := make([]int16, 0, totalFrames)
	outR := make([]int16, 0, totalFrames)
	for i, o := range outs {
		if o.hdr.Seq != uint32(i) {
			t.Fatalf("output seq[%d] = %d", i, o.hdr.Seq)
		}
		pcm := decodePCM(o.payload)
		for f := range audioBlockFrames {
			outL = append(outL, pcm[2*f])
			outR = append(outR, pcm[2*f+1])
		}
	}
	// The STFT latency is 512 samples = 2 blocks + 32 frames.
	const latency = 512
	for f := range latency {
		if outL[f] != 0 || outR[f] != 0 {
			t.Fatalf("output not silent during latency at %d: %d/%d", f, outL[f], outR[f])
		}
	}
	for f := latency; f < totalFrames; f++ {
		if outL[f] != inL[f-latency] || outR[f] != inR[f-latency] {
			t.Fatalf("bypass latency alignment mismatch at output %d: got %d/%d want %d/%d",
				f, outL[f], outR[f], inL[f-latency], inR[f-latency])
		}
	}
}

func TestBiquadConfigToggleAndClipping(t *testing.T) {
	e := newEnv(t, nil)
	e.control(12, 1, protocol.CmdStart)
	// Measure 10 kHz tone through bypass vs lowpass 1 kHz.
	const blocks = 100
	startFrame := 0
	bypassOut := make([]int16, 0, blocks*audioBlockFrames)
	for b := range blocks {
		blk := stereoBlock(10000, 0.4, 10000, 0.4, startFrame)
		startFrame += audioBlockFrames
		e.audio(12, uint32(b), blk)
	}
	for _, o := range e.packets(protocol.TypeAudioBoard2PC) {
		pcm := decodePCM(o.payload)
		for f := range audioBlockFrames {
			bypassOut = append(bypassOut, pcm[2*f])
		}
	}
	// Switch to LP 1 kHz.
	e.resetCaptured()
	e.config(12, 2, protocol.Config{Version: 1, Stages: []protocol.Stage{
		{Enabled: true, Type: protocol.StageLowpass, FcHz: 1000, Q: 0.70710678},
	}})
	ack := decodeAck(t, e.lastPacket(protocol.TypeAck))
	if ack.Status != 0 || e.srv.chain.Stages() != 1 {
		t.Fatalf("lp config ack=%+v stages=%d", ack, e.srv.chain.Stages())
	}
	// Send more blocks (seq continues from blocks).
	lpOut := make([]int16, 0, blocks*audioBlockFrames)
	e.resetCaptured()
	for b := range blocks {
		blk := stereoBlock(10000, 0.4, 10000, 0.4, startFrame)
		startFrame += audioBlockFrames
		e.audio(12, uint32(blocks+b), blk)
	}
	for _, o := range e.packets(protocol.TypeAudioBoard2PC) {
		pcm := decodePCM(o.payload)
		for f := range audioBlockFrames {
			lpOut = append(lpOut, pcm[2*f])
		}
	}
	// Use the last 0.5 s (integer cycles of 10 kHz) to measure attenuation.
	inAmp := 0.4 * 32767
	inSeg := bypassOut[len(bypassOut)-24000:]
	outSeg := lpOut[len(lpOut)-24000:]
	re, im := dsp.Goertzel(segFloat(inSeg), 10000, 48000)
	inMeas := math.Hypot(re, im)
	re, im = dsp.Goertzel(segFloat(outSeg), 10000, 48000)
	outMeas := math.Hypot(re, im)
	att := 20 * math.Log10(inAmp/(math.Hypot(re, im)+1e-9))
	if math.Abs(20*math.Log10(inMeas/inAmp)) > 0.5 {
		t.Fatalf("bypass 10k amplitude measured %.1f, want %.1f", inMeas, inAmp)
	}
	if att < 30 {
		t.Fatalf("LP 1k attenuation at 10 kHz = %.1f dB < 30 dB (out=%g)", att, outMeas)
	}

	// Clipping: +24 dB high shelf pushes full-scale high-frequency signal over.
	e.config(12, 3, protocol.Config{Version: 1, Stages: []protocol.Stage{
		{Enabled: true, Type: protocol.StageHighShelf, FcHz: 1000, Q: 0.70710678, GainDB: 24},
	}})
	e.clock.Set(300)
	e.srv.Tick(300)
	e.resetCaptured()
	for b := range 10 {
		blk := stereoBlock(12000, 0.99, 12000, 0.99, b*audioBlockFrames)
		e.audio(12, uint32(2*blocks+b), blk)
	}
	e.clock.Set(500)
	e.srv.Tick(500)
	st, err := protocol.DecodeStatus(e.lastPacket(protocol.TypeStatus).payload)
	if err != nil {
		t.Fatal(err)
	}
	if st.ClippedSamples == 0 {
		t.Fatal("clipped_samples = 0 after +24 dB shelf on full-scale signal")
	}
	// Output is clamped to int16 by construction; verify saturation present.
	sat := false
	for _, o := range e.packets(protocol.TypeAudioBoard2PC) {
		for _, v := range decodePCM(o.payload) {
			if v == 32767 || v == -32768 {
				sat = true
			}
		}
	}
	if !sat {
		t.Fatal("no saturated output samples")
	}
}

func TestStreamTimeoutStopsAndCancelsLearning(t *testing.T) {
	e := newEnv(t, nil)
	e.control(16, 1, protocol.CmdStart)
	e.config(16, 2, protocol.Config{Version: 1, NoiseLearn: true, DenoiseStrength: 50})
	if !e.srv.noiseLearn {
		t.Fatal("learning not started")
	}
	for b := range 50 {
		e.audio(16, uint32(b), make([]int16, audioBlockSamples))
	}
	e.clock.Set(5000)
	e.srv.Tick(5000)
	if !e.srv.streamActive {
		t.Fatal("stream stopped before 10 s timeout")
	}
	e.clock.Set(10000)
	e.srv.Tick(10000)
	if e.srv.streamActive {
		t.Fatal("stream still active after 10 s timeout")
	}
	if e.srv.noiseLearn || e.srv.noiseReady {
		t.Fatalf("timeout left learning state: learn=%v ready=%v", e.srv.noiseLearn, e.srv.noiseReady)
	}
	if len(e.srv.pending) != 0 {
		t.Fatal("pending reorder buffer not cleared on timeout")
	}
	e.resetCaptured()
	e.clock.Set(10200)
	e.srv.Tick(10200)
	st, err := protocol.DecodeStatus(e.lastPacket(protocol.TypeStatus).payload)
	if err != nil {
		t.Fatal(err)
	}
	if st.Flags&protocol.FlagStreamActive != 0 || st.Flags&protocol.FlagNoiseLearning != 0 {
		t.Fatalf("flags after timeout = %08b", st.Flags)
	}
	// New audio session restarts streaming.
	e.audio(17, 0, make([]int16, audioBlockSamples))
	if !e.srv.streamActive || e.srv.session != 17 {
		t.Fatalf("new session did not restart stream: active=%v session=%d", e.srv.streamActive, e.srv.session)
	}
}

func TestServeConnLoopbackUDP(t *testing.T) {
	e := newEnv(t, nil)
	serverConn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- e.srv.ServeConn(ctx, serverConn) }()

	client, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	target := serverConn.LocalAddr().(*net.UDPAddr)
	payload := protocol.EncodePing(protocol.Ping{ClientMs: 4242})
	// Need a client session packet first; PING carries session 5.
	pkt := mustPacket(t, protocol.TypePing, 5, 9, 0, payload)
	if _, err := client.WriteTo(pkt, target); err != nil {
		t.Fatal(err)
	}
	_ = client.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 2048)
	n, _, err := client.ReadFrom(buf)
	if err != nil {
		cancel()
		t.Fatalf("read pong: %v", err)
	}
	hdr, body, err := protocol.DecodePacket(buf[:n])
	if err != nil {
		t.Fatal(err)
	}
	if hdr.Type != protocol.TypePong || hdr.Session != 5 || hdr.Seq != 9 {
		t.Fatalf("pong header = %+v", hdr)
	}
	pong, err := protocol.DecodePong(body)
	if err != nil || pong.ClientMs != 4242 {
		t.Fatalf("pong = %+v err=%v", pong, err)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ServeConn returned %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ServeConn did not stop on context cancel")
	}
}

func TestSendFailureCountsTxDropped(t *testing.T) {
	e := newEnv(t, nil)
	e.control(15, 1, protocol.CmdStart)
	e.srv.send = func(pkt []byte, to *net.UDPAddr) error {
		return errors.New("socket down")
	}
	e.audio(15, 0, make([]int16, audioBlockSamples))
	if e.srv.txAudioPackets != 0 || e.srv.txDropped != 1 {
		t.Fatalf("tx counters: sent=%d dropped=%d", e.srv.txAudioPackets, e.srv.txDropped)
	}
}

func segFloat(pcm []int16) []float64 {
	out := make([]float64, len(pcm))
	for i, v := range pcm {
		out[i] = float64(v)
	}
	return out
}

func TestSpectrumPeakBinAndSampleIndex(t *testing.T) {
	e := newEnv(t, nil)
	e.control(13, 1, protocol.CmdStart)
	// 0.2 s of 1 kHz stereo tone (40 blocks).
	for b := range 40 {
		e.audio(13, uint32(b), stereoBlock(1000, 0.6, 1000, 0.6, b*audioBlockFrames))
	}
	e.clock.Set(50)
	e.srv.Tick(50)
	sp := e.lastPacket(protocol.TypeSpectrum)
	idx, mags, err := protocol.DecodeSpectrum(sp.payload)
	if err != nil {
		t.Fatal(err)
	}
	peak := 0
	for k := range mags {
		if mags[k] > mags[peak] {
			peak = k
		}
	}
	want := 1000.0 / (48000.0 / 1024.0) // 21.333 (1024-point FFT, 512 bins)
	if math.Abs(float64(peak)-want) > 1.0 {
		t.Fatalf("spectrum peak bin = %d (%.1f Hz), want ~%.2f", peak, float64(peak)*(48000.0/1024.0), want)
	}
	if idx != 40*audioBlockFrames {
		t.Fatalf("sample_index = %d, want %d", idx, 40*audioBlockFrames)
	}
}

func TestVocalToggleOnBoard(t *testing.T) {
	e := newEnv(t, nil)
	e.control(14, 1, protocol.CmdStart)
	// Stereo: center 1 kHz + side 5 kHz.
	startFrame := 0
	feed := func(baseSeq uint32, blocks int) (outL []int16, nextSeq uint32) {
		e.resetCaptured()
		seq := baseSeq
		for range blocks {
			f := startFrame
			startFrame += audioBlockFrames
			blk := make([]int16, audioBlockSamples)
			for i := range audioBlockFrames {
				tt := float64(f+i) / 48000
				center := 0.4 * math.Sin(2*math.Pi*1000*tt)
				side := 0.4 * math.Sin(2*math.Pi*5000*tt)
				blk[2*i] = int16((center + side) * 32767)
				blk[2*i+1] = int16((center - side) * 32767)
			}
			e.audio(14, seq, blk)
			seq++
		}
		for _, o := range e.packets(protocol.TypeAudioBoard2PC) {
			pcm := decodePCM(o.payload)
			for i := range audioBlockFrames {
				outL = append(outL, pcm[2*i])
			}
		}
		return outL, seq
	}
	const blocks = 100 // 0.5 s
	bypassOut, seq := feed(0, blocks)
	e.config(14, 2, protocol.Config{Version: 1, VocalEnabled: true})
	ack := decodeAck(t, e.lastPacket(protocol.TypeAck))
	if ack.Status != 0 {
		t.Fatalf("vocal config ack = %+v", ack)
	}
	vocalOut, _ := feed(seq, blocks)
	// Measure last 0.25 s (12000 frames = 0.25 s, integer cycles of 1k & 5k).
	seg := func(x []int16) []float64 {
		s := x[len(x)-12000:]
		return segFloat(s)
	}
	re, im := dsp.Goertzel(seg(bypassOut), 5000, 48000)
	bypassSide := math.Hypot(re, im)
	re, im = dsp.Goertzel(seg(vocalOut), 5000, 48000)
	vocalSide := math.Hypot(re, im)
	att := 20 * math.Log10(bypassSide/(vocalSide+1e-9))
	if att < 15 {
		t.Fatalf("board vocal side 5 kHz attenuation = %.1f dB < 15 dB", att)
	}
	re, im = dsp.Goertzel(seg(bypassOut), 1000, 48000)
	bypassCenter := math.Hypot(re, im)
	re, im = dsp.Goertzel(seg(vocalOut), 1000, 48000)
	vocalCenter := math.Hypot(re, im)
	if d := 20 * math.Log10(vocalCenter/bypassCenter); math.Abs(d) > 1 {
		t.Fatalf("board vocal center changed by %.2f dB", d)
	}
}

func TestNoiseLearningStateMachine(t *testing.T) {
	e := newEnv(t, nil)
	e.control(20, 1, protocol.CmdStart)
	// Denoise enable without profile fails 5.
	e.config(20, 2, protocol.Config{Version: 1, DenoiseEnabled: true, DenoiseStrength: 80})
	if ack := decodeAck(t, e.lastPacket(protocol.TypeAck)); ack.Status != protocol.StatusNoNoiseProfile {
		t.Fatalf("ack = %+v", ack)
	}
	// Start learning.
	e.resetCaptured()
	e.config(20, 3, protocol.Config{Version: 1, DenoiseStrength: 80, NoiseLearn: true})
	if ack := decodeAck(t, e.lastPacket(protocol.TypeAck)); ack.Status != 0 {
		t.Fatalf("learn ack = %+v", ack)
	}
	if !e.srv.noiseLearn || e.srv.noiseReady {
		t.Fatalf("learning state = %v/%v", e.srv.noiseLearn, e.srv.noiseReady)
	}
	// STATUS exposes noise_learning bit.
	e.clock.Set(200)
	e.srv.Tick(200)
	st, _ := protocol.DecodeStatus(e.lastPacket(protocol.TypeStatus).payload)
	if st.Flags&protocol.FlagNoiseLearning == 0 || st.Flags&protocol.FlagNoiseReady != 0 {
		t.Fatalf("flags during learning = %08b", st.Flags)
	}
	// Feed half of 1 s then STOP: learning is discarded, state unlearned.
	for b := range 100 {
		e.audio(20, uint32(b), make([]int16, audioBlockSamples))
	}
	if !e.srv.noiseLearn || e.srv.learnCount == 0 {
		t.Fatalf("learning did not progress: count=%d", e.srv.learnCount)
	}
	e.control(20, 4, protocol.CmdStop)
	if e.srv.noiseLearn || e.srv.noiseReady {
		t.Fatalf("STOP left learning state: learn=%v ready=%v", e.srv.noiseLearn, e.srv.noiseReady)
	}

	// New session: learn a full second of audio (stationary noise).
	e.control(21, 1, protocol.CmdStart)
	e.resetCaptured()
	e.config(21, 2, protocol.Config{Version: 1, DenoiseStrength: 80, NoiseLearn: true})
	if ack := decodeAck(t, e.lastPacket(protocol.TypeAck)); ack.Status != 0 {
		t.Fatalf("learn ack = %+v", ack)
	}
	for b := range 200 {
		blk := stereoBlock(440, 0.05, 440, 0.05, b*audioBlockFrames)
		// mix in some broadband-ish deterministic content via stereoBlock tones
		e.audio(21, uint32(b), blk)
	}
	if !e.srv.noiseReady || e.srv.noiseLearn {
		t.Fatalf("learning did not complete after 200 blocks: ready=%v learning=%v count=%d",
			e.srv.noiseReady, e.srv.noiseLearn, e.srv.learnCount)
	}
	e.clock.Set(400)
	e.srv.Tick(400)
	st, _ = protocol.DecodeStatus(e.lastPacket(protocol.TypeStatus).payload)
	if st.Flags&protocol.FlagNoiseReady == 0 || st.Flags&protocol.FlagNoiseLearning != 0 {
		t.Fatalf("flags after learning = %08b", st.Flags)
	}
	// Now denoise enable succeeds and sets active flag + processing LED bit.
	e.resetCaptured()
	e.config(21, 3, protocol.Config{Version: 1, DenoiseEnabled: true, DenoiseStrength: 80})
	if ack := decodeAck(t, e.lastPacket(protocol.TypeAck)); ack.Status != 0 {
		t.Fatalf("denoise enable ack = %+v", ack)
	}
	e.clock.Set(600)
	e.srv.Tick(600)
	st, _ = protocol.DecodeStatus(e.lastPacket(protocol.TypeStatus).payload)
	if st.Flags&protocol.FlagDenoiseActive == 0 {
		t.Fatalf("denoise active flag missing: %08b", st.Flags)
	}
	if got := e.pl.LEDs(); got != 0x03 {
		t.Fatalf("LEDs = %04b, want stream+processing 0011", got)
	}
	// Feed blocks through denoise without issue.
	for b := 200; b < 220; b++ {
		e.audio(21, uint32(b), stereoBlock(1000, 0.3, 1000, 0.3, b*audioBlockFrames))
	}
	// New session resets noise profile: denoise learned state lost, alert LED.
	e.control(22, 1, protocol.CmdStart)
	if e.srv.noiseReady {
		t.Fatal("new session kept noise profile")
	}
	if got := e.pl.LEDs(); got != 0x09 {
		t.Fatalf("LEDs after new session with denoise config = %04b, want 1001", got)
	}
	// Enabling denoise again without re-learning returns status 5.
	e.resetCaptured()
	e.config(22, 2, protocol.Config{Version: 1, DenoiseEnabled: true, DenoiseStrength: 80})
	if ack := decodeAck(t, e.lastPacket(protocol.TypeAck)); ack.Status != protocol.StatusNoNoiseProfile {
		t.Fatalf("ack = %+v", ack)
	}
}
