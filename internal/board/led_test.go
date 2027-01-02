package board

import (
	"testing"
	"time"

	"github.com/userzbb/undergraduate_design/internal/protocol"
)

func TestBoardLEDPatterns(t *testing.T) {
	// Fresh idle board: 0000 (LEDS register default/reset 0; no write needed).
	e := newEnv(t, func(o *Options) {
		o.ASR = newASRClient(t, "http://127.0.0.1:1", "auto", time.Second)
	})
	if got := e.pl.LEDs(); got != 0x0000 {
		t.Fatalf("initial LEDs = %04b, want 0000", got)
	}

	// 0001: stream active, bypass.
	e.control(100, 1, protocol.CmdStart)
	if got := e.pl.LEDs(); got != 0x0001 {
		t.Fatalf("stream bypass LEDs = %04b, want 0001", got)
	}

	// 0011: stream + processing (enabled EQ stage).
	e.config(100, 2, protocol.Config{Version: 1, Stages: []protocol.Stage{
		{Enabled: true, Type: protocol.StageLowpass, FcHz: 1000, Q: 0.70710678},
	}})
	if got := e.pl.LEDs(); got != 0x0003 {
		t.Fatalf("stream+eq LEDs = %04b, want 0011", got)
	}

	// 0111: stream + processing + ASR.
	e.config(100, 3, protocol.Config{Version: 1, ASREnabled: true, Stages: []protocol.Stage{
		{Enabled: true, Type: protocol.StageLowpass, FcHz: 1000, Q: 0.70710678},
	}})
	if got := e.pl.LEDs(); got != 0x0007 {
		t.Fatalf("stream+eq+asr LEDs = %04b, want 0111", got)
	}

	// 1111: invalid CONFIG sets attention while everything else stays on.
	badPayload, _ := protocol.EncodeConfig(protocol.Config{Version: 1})
	badPayload[0] = 9 // bad version
	e.resetCaptured()
	e.sendConfigRaw(100, 4, badPayload)
	if ack := decodeAck(t, e.lastPacket(protocol.TypeAck)); ack.Status != protocol.StatusBadVersion {
		t.Fatalf("bad config ack = %+v", ack)
	}
	if got := e.pl.LEDs(); got != 0x000F {
		t.Fatalf("all+attention LEDs = %04b, want 1111", got)
	}

	// Successful CONFIG ACK clears attention -> 0111.
	e.config(100, 5, protocol.Config{Version: 1, ASREnabled: true, Stages: []protocol.Stage{
		{Enabled: true, Type: protocol.StageLowpass, FcHz: 1000, Q: 0.70710678},
	}})
	if got := e.pl.LEDs(); got != 0x0007 {
		t.Fatalf("LEDs after recovery = %04b, want 0111", got)
	}

	// 0110: stop stream; processing (enabled EQ) and ASR stay configured.
	e.control(100, 6, protocol.CmdStop)
	if got := e.pl.LEDs(); got != 0x0006 {
		t.Fatalf("idle processing+ASR LEDs = %04b, want 0110", got)
	}

	// 1110: invalid config while stopped sets attention.
	e.resetCaptured()
	e.sendConfigRaw(100, 7, badPayload)
	if ack := decodeAck(t, e.lastPacket(protocol.TypeAck)); ack.Status == 0 {
		t.Fatal("invalid config accepted")
	}
	if got := e.pl.LEDs(); got != 0x000E {
		t.Fatalf("idle processing+ASR+attention LEDs = %04b, want 1110", got)
	}

	// 0100: fresh board, ASR enabled while idle, no processing, no stream.
	e2 := newEnv(t, func(o *Options) {
		o.ASR = newASRClient(t, "http://127.0.0.1:1", "auto", time.Second)
	})
	e2.config(200, 1, protocol.Config{Version: 1, ASREnabled: true})
	if ack := decodeAck(t, e2.lastPacket(protocol.TypeAck)); ack.Status != 0 {
		t.Fatalf("idle ASR config ack = %+v", ack)
	}
	if got := e2.pl.LEDs(); got != 0x0004 {
		t.Fatalf("idle ASR LEDs = %04b, want 0100", got)
	}

	// 1000: idle + attention (bad config on fresh board).
	e3 := newEnv(t, nil)
	e3.resetCaptured()
	e3.sendConfigRaw(300, 1, badPayload)
	if ack := decodeAck(t, e3.lastPacket(protocol.TypeAck)); ack.Status == 0 {
		t.Fatal("invalid config accepted on fresh board")
	}
	if got := e3.pl.LEDs(); got != 0x0008 {
		t.Fatalf("idle attention LEDs = %04b, want 1000", got)
	}

	// 1011: stream + processing + attention, no ASR.
	e4 := newEnv(t, nil)
	e4.control(400, 1, protocol.CmdStart)
	e4.config(400, 2, protocol.Config{Version: 1, VocalEnabled: true})
	if got := e4.pl.LEDs(); got != 0x0003 {
		t.Fatalf("stream+vocal LEDs = %04b, want 0011", got)
	}
	e4.resetCaptured()
	e4.sendConfigRaw(400, 3, badPayload)
	if ack := decodeAck(t, e4.lastPacket(protocol.TypeAck)); ack.Status == 0 {
		t.Fatal("invalid config accepted")
	}
	if got := e4.pl.LEDs(); got != 0x000B {
		t.Fatalf("stream+processing+attention LEDs = %04b, want 1011", got)
	}
}

func TestBoardLEDSkipsWritesWhenPLNotReady(t *testing.T) {
	e := newEnv(t, nil)
	e.pl.SetVersion(0)                   // audio_ctrl not programmed
	e.control(101, 1, protocol.CmdStart) // stream active
	if got := e.pl.LEDs(); got != 0 {
		t.Fatalf("LEDS written while PL not ready: %04b", got)
	}
	if e.pl.LEDWriteCount() != 0 {
		t.Fatalf("WriteLEDs calls = %d, want 0", e.pl.LEDWriteCount())
	}
	// pl_ready flag in STATUS must report 0.
	e.clock.Set(200)
	e.srv.Tick(200)
	st, err := protocol.DecodeStatus(e.lastPacket(protocol.TypeStatus).payload)
	if err != nil {
		t.Fatal(err)
	}
	if st.HasFlag(protocol.FlagPLReady) {
		t.Fatal("pl_ready set while audio_ctrl version mismatch")
	}
	// Audio still works without PL.
	e.audio(101, 0, make([]int16, audioBlockSamples))
	if len(e.packets(protocol.TypeAudioBoard2PC)) != 1 {
		t.Fatal("audio blocked without PL")
	}
}
