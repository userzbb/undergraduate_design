package board

import (
	"encoding/binary"
	"io"
	"log"
	"math"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/userzbb/undergraduate_design/internal/asr"
	"github.com/userzbb/undergraduate_design/internal/pl"
	"github.com/userzbb/undergraduate_design/internal/protocol"
)

type fakeClock struct {
	mu sync.Mutex
	ms uint32
}

func (c *fakeClock) NowMs() uint32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ms
}

func (c *fakeClock) Set(v uint32) {
	c.mu.Lock()
	c.ms = v
	c.mu.Unlock()
}

func (c *fakeClock) Add(v uint32) {
	c.mu.Lock()
	c.ms += v
	c.mu.Unlock()
}

type sentPacket struct {
	data []byte
	to   *net.UDPAddr
}

type decodedPacket struct {
	hdr     protocol.Header
	payload []byte
	to      *net.UDPAddr
}

type testEnv struct {
	t     *testing.T
	clock *fakeClock
	pl    *pl.Mock
	srv   *Server

	mu   sync.Mutex
	sent []sentPacket
	from *net.UDPAddr
}

func newEnv(t *testing.T, configure func(o *Options)) *testEnv {
	t.Helper()
	clk := &fakeClock{}
	mock := pl.NewMock()
	e := &testEnv{
		t:     t,
		clock: clk,
		pl:    mock,
		from:  &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 9101},
	}
	opt := Options{
		PL:     mock,
		Clock:  clk,
		Logger: log.New(io.Discard, "", 0),
	}
	if configure != nil {
		configure(&opt)
	}
	e.srv = New(opt)
	e.srv.send = func(pkt []byte, to *net.UDPAddr) error {
		cp := append([]byte(nil), pkt...)
		addr := &net.UDPAddr{IP: append(net.IP(nil), to.IP...), Port: to.Port}
		e.mu.Lock()
		e.sent = append(e.sent, sentPacket{data: cp, to: addr})
		e.mu.Unlock()
		return nil
	}
	return e
}

func newASRClient(t *testing.T, url, lang string, timeout time.Duration) *asr.Client {
	t.Helper()
	c, err := asr.NewClient(url, lang, timeout)
	if err != nil {
		t.Fatalf("asr.NewClient: %v", err)
	}
	return c
}

func (e *testEnv) rawSend(typ protocol.PacketType, session, seq uint32, payload []byte) {
	e.t.Helper()
	pkt, err := protocol.EncodePacket(typ, 0, session, seq, e.clock.NowMs(), payload)
	if err != nil {
		e.t.Fatalf("EncodePacket(%s): %v", typ, err)
	}
	e.srv.HandlePacket(pkt, e.from)
}

func (e *testEnv) ping(session, seq, clientMs uint32) {
	e.rawSend(protocol.TypePing, session, seq, protocol.EncodePing(protocol.Ping{ClientMs: clientMs}))
}

func (e *testEnv) control(session, seq uint32, cmd protocol.ControlCmd) {
	e.t.Helper()
	payload, err := protocol.EncodeControl(cmd)
	if err != nil {
		e.t.Fatal(err)
	}
	e.rawSend(protocol.TypeControl, session, seq, payload)
}

func (e *testEnv) config(session, seq uint32, cfg protocol.Config) {
	e.t.Helper()
	payload, err := protocol.EncodeConfig(cfg)
	if err != nil {
		e.t.Fatal(err)
	}
	e.rawSend(protocol.TypeConfig, session, seq, payload)
}

func (e *testEnv) sendConfigRaw(session, seq uint32, payload []byte) {
	e.rawSend(protocol.TypeConfig, session, seq, payload)
}

func audioPayload(pcm []int16) []byte {
	b := make([]byte, protocol.AudioBytes)
	for i, v := range pcm {
		b[i*2] = byte(uint16(v))
		b[i*2+1] = byte(uint16(v) >> 8)
	}
	return b
}

func decodePCM(payload []byte) []int16 {
	out := make([]int16, protocol.AudioBytes/2)
	for i := range out {
		out[i] = int16(binary.LittleEndian.Uint16(payload[2*i : 2*i+2]))
	}
	return out
}

func (e *testEnv) audio(session, seq uint32, pcm []int16) {
	e.t.Helper()
	e.rawSend(protocol.TypeAudioPC2Board, session, seq, audioPayload(pcm))
}

func stereoBlock(freqL, ampL, freqR, ampR float64, startFrame int) []int16 {
	out := make([]int16, audioBlockSamples)
	for i := range audioBlockFrames {
		f := float64(startFrame + i)
		phaseL := 2 * math.Pi * freqL * f / 48000
		phaseR := 2 * math.Pi * freqR * f / 48000
		out[2*i] = int16(ampL * 32767 * math.Sin(phaseL))
		out[2*i+1] = int16(ampR * 32767 * math.Sin(phaseR))
	}
	return out
}

func (e *testEnv) snapshot() []sentPacket {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]sentPacket, len(e.sent))
	copy(out, e.sent)
	return out
}

func (e *testEnv) resetCaptured() {
	e.mu.Lock()
	e.sent = nil
	e.mu.Unlock()
}

func (e *testEnv) packets(typ protocol.PacketType) []decodedPacket {
	e.t.Helper()
	var out []decodedPacket
	for _, sp := range e.snapshot() {
		hdr, payload, err := protocol.DecodePacket(sp.data)
		if err != nil {
			e.t.Fatalf("decode sent packet: %v", err)
		}
		if hdr.Type == typ {
			out = append(out, decodedPacket{hdr: hdr, payload: payload, to: sp.to})
		}
	}
	return out
}

func (e *testEnv) lastPacket(typ protocol.PacketType) decodedPacket {
	e.t.Helper()
	ps := e.packets(typ)
	if len(ps) == 0 {
		e.t.Fatalf("no sent packet of type %s", typ)
	}
	return ps[len(ps)-1]
}

func (e *testEnv) waitPackets(typ protocol.PacketType, count int, timeout time.Duration) []decodedPacket {
	e.t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		ps := e.packets(typ)
		if len(ps) >= count {
			return ps
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("timed out waiting for %d %s packets (got %d)", count, typ, len(ps))
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// feedAudio sends n contiguous audio blocks starting at startSeq and returns
// the next sequence number. gen(blockIndex) produces the 480-sample block.
func (e *testEnv) feedAudio(session, startSeq uint32, n int, gen func(i int) []int16) uint32 {
	seq := startSeq
	for i := range n {
		e.audio(session, seq, gen(i))
		seq++
	}
	return seq
}
