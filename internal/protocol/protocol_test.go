package protocol

import (
	"encoding/hex"
	"errors"
	"math"
	"testing"
)

func mustEncode(t *testing.T, typ PacketType, session, seq, ts uint32, payload []byte) []byte {
	t.Helper()
	b, err := EncodePacket(typ, 0, session, seq, ts, payload)
	if err != nil {
		t.Fatalf("EncodePacket(%s): %v", typ, err)
	}
	return b
}

func TestHeaderGolden(t *testing.T) {
	payload := EncodePing(Ping{ClientMs: 0x11223344})
	pkt := mustEncode(t, TypePing, 0x01020304, 5, 0x000004d2, payload)
	const want = "5a415331" + "09" + "00" + "2000" + "04030201" + "05000000" + "d2040000" + "08000000" + "00000000" + "00000000" + "44332211" + "00000000"
	if got := hex.EncodeToString(pkt); got != want {
		t.Fatalf("golden packet mismatch:\n got %s\nwant %s", got, want)
	}
	h, p, err := DecodePacket(pkt)
	if err != nil {
		t.Fatalf("DecodePacket: %v", err)
	}
	if h.Type != TypePing || h.Session != 0x01020304 || h.Seq != 5 || h.TimestampMs != 0x000004d2 || len(p) != PingSize {
		t.Fatalf("decoded header/payload mismatch: %+v len=%d", h, len(p))
	}
}

func TestPacketLengthsAndMax(t *testing.T) {
	cases := map[PacketType]int{
		TypeAudioPC2Board: AudioBytes,
		TypeAudioBoard2PC: AudioBytes,
		TypeConfig:        ConfigSize,
		TypeAck:           AckSize,
		TypeStatus:        StatusSize,
		TypeSpectrum:      SpectrumSize,
		TypeASRResult:     ASRPayloadSize,
		TypeControl:       ControlSize,
		TypePing:          PingSize,
		TypePong:          PongSize,
	}
	for typ, want := range cases {
		got, ok := ExpectedPayloadSize(typ)
		if !ok || got != want {
			t.Errorf("ExpectedPayloadSize(%s) = %d,%v want %d,true", typ, got, ok, want)
		}
		if got > 1472 {
			t.Errorf("%s payload %d exceeds MTU payload", typ, got)
		}
	}
	if MaxPacket != HeaderSize+SpectrumSize || MaxPacket > 1472 {
		t.Fatalf("MaxPacket = %d", MaxPacket)
	}
	if _, ok := ExpectedPayloadSize(PacketType(99)); ok {
		t.Fatal("unknown type reported known")
	}
}

func TestAudioPayloadLength(t *testing.T) {
	payload := make([]byte, AudioBytes)
	if err := ValidateAudioPayload(payload); err != nil {
		t.Fatal(err)
	}
	if err := ValidateAudioPayload(payload[:AudioBytes-1]); err == nil {
		t.Fatal("short audio payload accepted")
	}
	pkt := mustEncode(t, TypeAudioPC2Board, 7, 0, 123, payload)
	if len(pkt) != HeaderSize+AudioBytes {
		t.Fatalf("audio packet len %d", len(pkt))
	}
	if _, err := EncodePacket(TypeAudioPC2Board, 0, 7, 0, 123, payload[:10]); err == nil {
		t.Fatal("wrong audio payload encoded")
	}
}

func TestConfigRoundTripAndPresets(t *testing.T) {
	presets := Presets()
	if len(presets) < 7 {
		t.Fatalf("presets = %d", len(presets))
	}
	for _, p := range presets {
		if p.ID == "" || p.Name == "" {
			t.Errorf("empty preset field: %+v", p)
		}
		cfg := Config{
			Version:         ConfigVersion,
			VocalEnabled:    true,
			DenoiseEnabled:  true,
			ASREnabled:      true,
			ASRVocalSource:  true,
			DenoiseStrength: 80,
			NoiseLearn:      true,
			Stages:          p.Stages,
		}
		payload, err := EncodeConfig(cfg)
		if err != nil {
			t.Fatalf("preset %s EncodeConfig: %v", p.ID, err)
		}
		if len(payload) != ConfigSize {
			t.Fatalf("config len %d", len(payload))
		}
		got, err := DecodeConfig(payload)
		if err != nil {
			t.Fatalf("preset %s DecodeConfig: %v", p.ID, err)
		}
		if got.VocalEnabled != cfg.VocalEnabled || got.DenoiseEnabled != cfg.DenoiseEnabled ||
			got.ASREnabled != cfg.ASREnabled || got.ASRVocalSource != cfg.ASRVocalSource ||
			got.DenoiseStrength != cfg.DenoiseStrength ||
			got.NoiseLearn != cfg.NoiseLearn || len(got.Stages) != len(cfg.Stages) {
			t.Fatalf("preset %s roundtrip mismatch: %+v vs %+v", p.ID, got, cfg)
		}
		for i := range got.Stages {
			if got.Stages[i] != cfg.Stages[i] {
				t.Fatalf("preset %s stage %d mismatch %+v vs %+v", p.ID, i, got.Stages[i], cfg.Stages[i])
			}
		}
	}
	for _, id := range []string{"bypass", "lowpass_1k", "highpass_200", "telephone", "bass_boost", "vocal_presence", "custom"} {
		if _, ok := PresetByID(id); !ok {
			t.Errorf("missing preset %s", id)
		}
	}
	if _, ok := PresetByID("missing"); ok {
		t.Error("unknown preset found")
	}
}

func TestConfigValidation(t *testing.T) {
	base := func() Config {
		return Config{
			Version:         ConfigVersion,
			DenoiseStrength: 50,
			Stages:          []Stage{{Enabled: true, Type: StageLowpass, FcHz: 1000, Q: 0.707, GainDB: 0}},
		}
	}
	bad := []struct {
		name string
		mut  func(*Config)
		want error
	}{
		{"version", func(c *Config) { c.Version = 2 }, ErrBadVersion},
		{"too many stages", func(c *Config) { c.Stages = make([]Stage, MaxStages+1) }, ErrBadStages},
		{"strength", func(c *Config) { c.DenoiseStrength = 101 }, ErrBadParams},
		{"type", func(c *Config) { c.Stages[0].Type = StageType(6) }, ErrBadParams},
		{"fc low", func(c *Config) { c.Stages[0].FcHz = 19 }, ErrBadParams},
		{"fc high", func(c *Config) { c.Stages[0].FcHz = 20001 }, ErrBadParams},
		{"fc nan", func(c *Config) { c.Stages[0].FcHz = float32(math.NaN()) }, ErrBadParams},
		{"fc inf", func(c *Config) { c.Stages[0].FcHz = float32(math.Inf(1)) }, ErrBadParams},
		{"q low", func(c *Config) { c.Stages[0].Q = 0.099 }, ErrBadParams},
		{"q high", func(c *Config) { c.Stages[0].Q = 20.1 }, ErrBadParams},
		{"gain", func(c *Config) { c.Stages[0].GainDB = 24.1 }, ErrBadParams},
	}
	for _, tc := range bad {
		c := base()
		tc.mut(&c)
		err := ValidateConfig(c)
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: err=%v want %v", tc.name, err, tc.want)
		}
		if _, err := EncodeConfig(c); err == nil {
			t.Errorf("%s: EncodeConfig accepted invalid config", tc.name)
		}
	}
	// Disabled stages still need valid parameters.
	c := base()
	c.Stages[0].Enabled = false
	c.Stages[0].FcHz = 0
	if err := ValidateConfig(c); !errors.Is(err, ErrBadParams) {
		t.Fatalf("disabled invalid stage err=%v", err)
	}
}

func TestConfigHWAccelFlagRoundTrip(t *testing.T) {
	cfg := DefaultConfig()
	cfg.HWAccel = true
	cfg.VocalEnabled = true
	cfg.Stages = []Stage{{Enabled: true, Type: StageHighpass, FcHz: 120, Q: 0.707, GainDB: 0}}
	payload, err := EncodeConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if payload[2]&FlagHWAccel == 0 {
		t.Fatalf("flags=0x%02x missing FlagHWAccel", payload[2])
	}
	got, err := DecodeConfig(payload)
	if err != nil {
		t.Fatal(err)
	}
	if !got.HWAccel || got.Flags() != cfg.Flags() {
		t.Fatalf("decoded HWAccel=%v flags=0x%02x want 0x%02x", got.HWAccel, got.Flags(), cfg.Flags())
	}
	// Backward compatibility: old client payload (no HW bit) decodes with HWAccel=false.
	old, err := EncodeConfig(DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	old[2] = 0
	gotOld, err := DecodeConfig(old)
	if err != nil {
		t.Fatal(err)
	}
	if gotOld.HWAccel {
		t.Fatal("legacy config decoded with HWAccel=true")
	}
	// Unknown flag bits are still rejected.
	bad := append([]byte(nil), payload...)
	bad[2] |= 0x80
	if _, err := DecodeConfig(bad); err == nil {
		t.Fatal("unknown config flag bit accepted")
	}
}

func TestStatusHWFlags(t *testing.T) {
	s := Status{Flags: FlagHWReady | FlagHWActive}
	got, err := DecodeStatus(EncodeStatus(s))
	if err != nil {
		t.Fatal(err)
	}
	if got.Flags != s.Flags {
		t.Fatalf("flags=0x%x want 0x%x", got.Flags, s.Flags)
	}
	if !got.HasFlag(FlagHWReady) || !got.HasFlag(FlagHWActive) {
		t.Fatal("HW status flag helpers wrong")
	}
	if FlagHWReady == FlagPLReady || FlagHWActive != FlagHWReady<<1 {
		t.Fatalf("HW flag bit positions: ready=0x%x active=0x%x", FlagHWReady, FlagHWActive)
	}
}

func TestDecodeConfigRejectsMalformed(t *testing.T) {
	valid, err := EncodeConfig(DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		mut  func([]byte)
	}{
		{"size", func(b []byte) { _ = b[:ConfigSize-1] }},
		{"version", func(b []byte) { b[0] = 2 }},
		{"flags", func(b []byte) { b[2] = 0x80 }},
		{"stages", func(b []byte) { b[3] = 7 }},
		{"reserved", func(b []byte) { b[6] = 1 }},
	}
	for _, tc := range cases {
		b := append([]byte(nil), valid...)
		tc.mut(b)
		if tc.name == "size" {
			b = b[:ConfigSize-1]
		}
		if _, err := DecodeConfig(b); err == nil {
			t.Errorf("%s: malformed config accepted", tc.name)
		}
	}
	// enabled byte, stage reserved, stage reserved2
	for _, off := range []int{8, 8 + 2, 8 + 16} {
		b := append([]byte(nil), valid...)
		b[3] = 1
		b[off] = 2
		if _, err := DecodeConfig(b); err == nil {
			t.Errorf("malformed stage byte at %d accepted", off)
		}
	}
}

func TestAckControlPingPong(t *testing.T) {
	a := Ack{Version: AckVersion, RefType: byte(TypeConfig), Status: StatusNoNoiseProfile, RefSeq: 42}
	gotA, err := DecodeAck(EncodeAck(a))
	if err != nil || gotA != a {
		t.Fatalf("ack roundtrip: %+v %v", gotA, err)
	}
	badAck := EncodeAck(a)
	badAck[0] = 2
	if _, err := DecodeAck(badAck); err == nil {
		t.Fatal("bad ack version accepted")
	}
	if _, err := DecodeAck(make([]byte, 7)); err == nil {
		t.Fatal("short ack accepted")
	}
	for _, cmd := range []ControlCmd{CmdStart, CmdStop, CmdResetDSP} {
		p, err := EncodeControl(cmd)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecodeControl(p)
		if err != nil || got != cmd {
			t.Fatalf("control roundtrip %d: %d %v", cmd, got, err)
		}
	}
	if _, err := EncodeControl(0); err == nil {
		t.Fatal("invalid control encoded")
	}
	bad := []byte{9, 0, 0, 0}
	if _, err := DecodeControl(bad); err == nil {
		t.Fatal("invalid control decoded")
	}
	ping := Ping{ClientMs: 123456789}
	if got, err := DecodePing(EncodePing(ping)); err != nil || got != ping {
		t.Fatalf("ping roundtrip %+v %v", got, err)
	}
	pong := Pong{ClientMs: 123456789, BoardMs: 987654321}
	if got, err := DecodePong(EncodePong(pong)); err != nil || got != pong {
		t.Fatalf("pong roundtrip %+v %v", got, err)
	}
	if _, err := DecodePing(make([]byte, 7)); err == nil {
		t.Fatal("short ping accepted")
	}
	if _, err := DecodePong(make([]byte, 9)); err == nil {
		t.Fatal("bad pong accepted")
	}
	for status := uint8(0); status <= 6; status++ {
		if AckStatusText(status) == "" {
			t.Errorf("empty status text %d", status)
		}
	}
	if StatusCode(ErrBadVersion) != StatusBadVersion || StatusCode(ErrBadStages) != StatusBadStages ||
		StatusCode(ErrBadParams) != StatusBadParams || StatusCode(nil) != StatusOK {
		t.Fatal("StatusCode mapping wrong")
	}
}

func TestStatusRoundTripAndFlags(t *testing.T) {
	s := Status{
		UptimeMs:        10,
		Session:         0xdeadbeef,
		RxAudioPackets:  11,
		RxLost:          12,
		RxReordered:     13,
		TxAudioPackets:  14,
		TxDropped:       15,
		ProcessingUsAvg: 16,
		ProcessingUsMax: 17,
		ClippedSamples:  18,
		Flags:           FlagPLReady | FlagNoiseReady | FlagASRReady | FlagStreamActive,
		ConfigSeq:       19,
		ModelVersion:    20,
	}
	got, err := DecodeStatus(EncodeStatus(s))
	if err != nil {
		t.Fatal(err)
	}
	if got != s {
		t.Fatalf("status roundtrip mismatch:\n got %+v\nwant %+v", got, s)
	}
	if !got.HasFlag(FlagPLReady) || got.HasFlag(FlagASRActive) {
		t.Fatal("flag helpers wrong")
	}
	if _, err := DecodeStatus(make([]byte, 63)); err == nil {
		t.Fatal("short status accepted")
	}
}

func TestSpectrumRoundTrip(t *testing.T) {
	mags := make([]uint16, SpectrumBins)
	for i := range mags {
		mags[i] = uint16(i * 100)
	}
	payload, err := EncodeSpectrum(12345, mags)
	if err != nil {
		t.Fatal(err)
	}
	if len(payload) != SpectrumSize {
		t.Fatalf("spectrum len %d", len(payload))
	}
	idx, got, err := DecodeSpectrum(payload)
	if err != nil || idx != 12345 || len(got) != SpectrumBins {
		t.Fatalf("spectrum decode %d len=%d err=%v", idx, len(got), err)
	}
	for i := range mags {
		if got[i] != mags[i] {
			t.Fatalf("bin %d = %d want %d", i, got[i], mags[i])
		}
	}
	if _, err := EncodeSpectrum(0, mags[:1]); err == nil {
		t.Fatal("short spectrum encoded")
	}
	bad := append([]byte(nil), payload...)
	bad[5] = 0
	if _, _, err := DecodeSpectrum(bad); err == nil {
		t.Fatal("bad bin count accepted")
	}
	bad = append([]byte(nil), payload...)
	bad[6] = 1
	if _, _, err := DecodeSpectrum(bad); err == nil {
		t.Fatal("nonzero spectrum reserved accepted")
	}
}

func TestASRRoundTrip(t *testing.T) {
	text := "你好世界 hello"
	r := ASRResult{
		ResultSeq:     7,
		WindowStartMs: 1000,
		WindowEndMs:   4000,
		TextLen:       uint16(len([]byte(text))),
		Status:        ASRStatusOK,
		Flags:         ASRFlagFinal,
		Language:      [8]byte{'z', 'h'},
		Text:          text,
	}
	payload, err := EncodeASR(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(payload) != ASRPayloadSize {
		t.Fatalf("asr payload len %d", len(payload))
	}
	got, err := DecodeASR(payload)
	if err != nil {
		t.Fatal(err)
	}
	if got != r {
		t.Fatalf("asr roundtrip:\n got %+v\nwant %+v", got, r)
	}
	if _, err := EncodeASR(ASRResult{Text: string(make([]byte, ASRTextMax+1))}); err == nil {
		t.Fatal("overlong asr text encoded")
	}
	if _, err := EncodeASR(ASRResult{Language: [8]byte{0x01}}); err == nil {
		t.Fatal("bad asr language encoded")
	}
	bad := append([]byte(nil), payload...)
	bad[12] = 0xE9
	bad[13] = 0x03
	if _, err := DecodeASR(bad); err == nil {
		t.Fatal("overlong asr text decoded")
	}
	bad = append([]byte(nil), payload...)
	bad[16] = 0x1f
	if _, err := DecodeASR(bad); err == nil {
		t.Fatal("bad asr language decoded")
	}
	if _, err := DecodeASR(make([]byte, ASRPayloadSize-1)); err == nil {
		t.Fatal("short asr payload accepted")
	}
	empty := ASRResult{ResultSeq: 8, Status: ASRStatusEmpty}
	p, err := EncodeASR(empty)
	if err != nil {
		t.Fatal(err)
	}
	ge, err := DecodeASR(p)
	if err != nil || ge != empty {
		t.Fatalf("empty asr roundtrip %+v %v", ge, err)
	}
}

func TestDecodePacketErrors(t *testing.T) {
	good := mustEncode(t, TypePing, 1, 2, 3, EncodePing(Ping{ClientMs: 4}))
	cases := []struct {
		name string
		buf  []byte
	}{
		{"short", good[:HeaderSize-1]},
		{"magic", func() []byte { b := append([]byte(nil), good...); b[0] = 'X'; return b }()},
		{"header_len", func() []byte { b := append([]byte(nil), good...); b[6] = 33; return b }()},
		{"truncated", good[:len(good)-1]},
		{"extra", append(append([]byte(nil), good...), 0)},
		{"payload_len", func() []byte { b := append([]byte(nil), good...); b[20] = 7; return b }()},
	}
	for _, tc := range cases {
		if _, _, err := DecodePacket(tc.buf); err == nil {
			t.Errorf("%s: DecodePacket accepted bad packet", tc.name)
		}
	}
	// Known type with wrong payload_len: build header manually with 8 bytes payload for PING.
	h := Header{Type: TypePing, Session: 1, Seq: 1, TimestampMs: 1, PayloadLen: 8}
	buf := make([]byte, HeaderSize+8)
	_ = h.Encode(buf)
	if _, _, err := DecodePacket(buf); err != nil {
		t.Fatalf("valid header/payload failed: %v", err)
	}
	h.PayloadLen = 9
	buf2 := make([]byte, HeaderSize+9)
	_ = h.Encode(buf2)
	if _, _, err := DecodePacket(buf2); err == nil {
		t.Fatal("wrong ping payload length accepted")
	}
}
