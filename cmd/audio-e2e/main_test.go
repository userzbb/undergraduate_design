package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/userzbb/undergraduate_design/internal/audio"
	"github.com/userzbb/undergraduate_design/internal/protocol"
)

func TestClickLatency(t *testing.T) {
	const frames = 4800
	in := make([]int16, frames*2)
	clickAt := 1000
	in[clickAt*2] = 20000
	in[clickAt*2+1] = 20000
	out := make([]int16, (frames+1200)*2)
	shift := 960 // 20 ms at 48 kHz
	out[(clickAt+shift)*2] = 20000
	out[(clickAt+shift)*2+1] = 20000

	got, ok := clickLatency(in, out)
	if !ok {
		t.Fatal("click not detected")
	}
	if got != shift {
		t.Fatalf("latency frames = %d, want %d", got, shift)
	}
	if ms := float64(got) / 48.0; math.Abs(ms-20.0) > 1e-9 {
		t.Fatalf("latency ms = %v, want 20", ms)
	}

	// Silence input has no transient.
	quiet := make([]int16, 480*2)
	if _, ok := clickLatency(quiet, out); ok {
		t.Fatal("silence input reported a click")
	}
	// Output without transient.
	noOut := make([]int16, 4800*2)
	if _, ok := clickLatency(in, noOut); ok {
		t.Fatal("missing output click reported ok")
	}
}

func TestResolveConfig(t *testing.T) {
	dir := t.TempDir()

	// Preset via file.
	presetPath := filepath.Join(dir, "preset.json")
	if err := os.WriteFile(presetPath, []byte(`{"preset":"lowpass_1k"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, id, requested, err := resolveConfig(presetPath, "")
	if err != nil {
		t.Fatalf("resolveConfig preset: %v", err)
	}
	if !requested || id != "lowpass_1k" || len(cfg.Stages) != 1 || cfg.Stages[0].Type != protocol.StageLowpass || cfg.Stages[0].FcHz != 1000 {
		t.Fatalf("preset cfg = %+v id=%s requested=%v", cfg, id, requested)
	}

	// Custom stages with string and numeric types + flags.
	customPath := filepath.Join(dir, "custom.json")
	customJSON := `{
		"vocal": true,
		"denoise": true,
		"denoise_strength": 80,
		"asr": true,
		"asr_vocal_source": true,
		"stages": [
			{"enabled": true, "type": "HP", "fc_hz": 80, "q": 0.707, "gain_db": 0},
			{"enabled": true, "type": 3, "fc_hz": 2500, "q": 1.0, "gain_db": 4}
		]
	}`
	if err := os.WriteFile(customPath, []byte(customJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, id, requested, err = resolveConfig(customPath, "")
	if err != nil {
		t.Fatalf("resolveConfig custom: %v", err)
	}
	if !requested || id != "custom" || !cfg.VocalEnabled || !cfg.DenoiseEnabled || cfg.DenoiseStrength != 80 ||
		!cfg.ASREnabled || !cfg.ASRVocalSource {
		t.Fatalf("custom cfg = %+v id=%s", cfg, id)
	}
	if len(cfg.Stages) != 2 || cfg.Stages[0].Type != protocol.StageHighpass || cfg.Stages[1].Type != protocol.StagePeakingEQ || cfg.Stages[1].GainDB != 4 {
		t.Fatalf("custom stages = %+v", cfg.Stages)
	}

	// Flag preset overrides file stages.
	cfg, id, _, err = resolveConfig(customPath, "telephone")
	if err != nil || id != "telephone" || len(cfg.Stages) != 2 {
		t.Fatalf("flag preset cfg=%+v id=%s err=%v", cfg, id, err)
	}

	// No config requested.
	if _, _, requested, err := resolveConfig("", ""); err != nil || requested {
		t.Fatalf("empty resolve: requested=%v err=%v", requested, err)
	}

	// Invalid preset / out-of-range values fail.
	if _, _, _, err := resolveConfig("", "nope"); err == nil {
		t.Fatal("unknown preset accepted")
	}
	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte(`{"denoise_strength": 150}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := resolveConfig(badPath, ""); err == nil {
		t.Fatal("denoise_strength 150 accepted")
	}
	badStagePath := filepath.Join(dir, "badstage.json")
	if err := os.WriteFile(badStagePath, []byte(`{"stages":[{"type":"LP","fc_hz":5,"q":1}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := resolveConfig(badStagePath, ""); err == nil {
		t.Fatal("fc 5 accepted")
	}
}

type fakeBoard struct {
	conn         *net.UDPConn
	rejectConfig uint8
	done         chan struct{}
	wg           sync.WaitGroup
	mu           sync.Mutex
	configs      []protocol.Config
	audioRx      int
}

func startFakeBoard(t *testing.T, rejectConfig uint8) *fakeBoard {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("fake board listen: %v", err)
	}
	fb := &fakeBoard{conn: conn, rejectConfig: rejectConfig, done: make(chan struct{})}
	fb.wg.Add(1)
	go fb.loop()
	t.Cleanup(func() {
		close(fb.done)
		_ = fb.conn.Close()
		fb.wg.Wait()
	})
	return fb
}

func (fb *fakeBoard) addr() string { return fb.conn.LocalAddr().String() }

func (fb *fakeBoard) loop() {
	defer fb.wg.Done()
	var (
		session uint32
		outSeq  uint32
		boardMs uint32
		readBuf = make([]byte, 2048)
	)
	reply := func(typ protocol.PacketType, sess uint32, seq uint32, payload []byte, to *net.UDPAddr) {
		pkt, err := protocol.EncodePacket(typ, 0, sess, seq, boardMs, payload)
		if err != nil {
			return
		}
		_, _ = fb.conn.WriteToUDP(pkt, to)
	}
	for {
		_ = fb.conn.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
		n, from, err := fb.conn.ReadFromUDP(readBuf)
		if err != nil {
			select {
			case <-fb.done:
				return
			default:
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return
		}
		boardMs++
		h, payload, err := protocol.DecodePacket(readBuf[:n])
		if err != nil {
			continue
		}
		switch h.Type {
		case protocol.TypeControl:
			cmd, _ := protocol.DecodeControl(payload)
			if cmd == protocol.CmdStart {
				session = h.Session
				outSeq = 0
			}
			reply(protocol.TypeAck, h.Session, 0, protocol.EncodeAck(protocol.Ack{
				Version: 1, RefType: uint8(protocol.TypeControl), Status: protocol.StatusOK, RefSeq: h.Seq,
			}), from)
		case protocol.TypeConfig:
			cfg, cerr := protocol.DecodeConfig(payload)
			status := protocol.StatusOK
			if cerr != nil {
				status = protocol.StatusCode(cerr)
			}
			if fb.rejectConfig != 0 {
				status = fb.rejectConfig
			}
			if status == protocol.StatusOK {
				fb.mu.Lock()
				fb.configs = append(fb.configs, cfg)
				fb.mu.Unlock()
			}
			reply(protocol.TypeAck, h.Session, 0, protocol.EncodeAck(protocol.Ack{
				Version: 1, RefType: uint8(protocol.TypeConfig), Status: status, RefSeq: h.Seq,
			}), from)
			// Also send a STATUS so board counters/flags paths are exercised.
			st := protocol.Status{
				UptimeMs: boardMs, Session: h.Session, ConfigSeq: h.Seq, Flags: protocol.FlagPLReady | protocol.FlagNoiseReady | protocol.FlagASRReady,
			}
			reply(protocol.TypeStatus, h.Session, 0, protocol.EncodeStatus(st), from)
			if status == protocol.StatusOK && cfg.ASREnabled {
				var zhLang, enLang [8]byte
				copy(zhLang[:], "zh")
				copy(enLang[:], "en")
				results := []protocol.ASRResult{
					{ResultSeq: 0, WindowStartMs: 0, WindowEndMs: 3000, Status: protocol.ASRStatusOK, Flags: protocol.ASRFlagFinal, Language: zhLang, Text: "你好，世界！这是中文字幕。"},
					{ResultSeq: 1, WindowStartMs: 1000, WindowEndMs: 4000, Status: protocol.ASRStatusOK, Flags: 0, Language: enLang, Text: "Hello world, this is an English subtitle."},
					{ResultSeq: 2, WindowStartMs: 2000, WindowEndMs: 5000, Status: protocol.ASRStatusEmpty, Flags: protocol.ASRFlagFinal, Text: ""},
					{ResultSeq: 3, WindowStartMs: 3000, WindowEndMs: 6000, Status: protocol.ASRStatusError, Flags: protocol.ASRFlagFinal, Language: enLang, Text: "ASR 服务不可用"},
				}
				for _, r := range results {
					pl, err := protocol.EncodeASR(r)
					if err != nil {
						continue
					}
					reply(protocol.TypeASRResult, h.Session, 0, pl, from)
				}
			}
		case protocol.TypePing:
			p, err := protocol.DecodePing(payload)
			if err != nil {
				continue
			}
			reply(protocol.TypePong, h.Session, h.Seq, protocol.EncodePong(protocol.Pong{ClientMs: p.ClientMs, BoardMs: boardMs}), from)
		case protocol.TypeAudioPC2Board:
			if h.Session != session {
				session = h.Session
				outSeq = 0
			}
			echo, err := protocol.EncodePacket(protocol.TypeAudioBoard2PC, 0, session, outSeq, boardMs, payload)
			if err != nil {
				continue
			}
			outSeq++
			fb.mu.Lock()
			fb.audioRx++
			fb.mu.Unlock()
			_, _ = fb.conn.WriteToUDP(echo, from)
		}
	}
}

func writeTestInput(t *testing.T, frames int) string {
	t.Helper()
	samples := make([]int16, frames*2)
	// Place a clear click at frame 2500 when the file is long enough.
	click := 2500
	if click < frames {
		samples[click*2] = 20000
		samples[click*2+1] = 20000
	}
	data, err := audio.EncodeWAV(48000, 2, samples)
	if err != nil {
		t.Fatalf("EncodeWAV: %v", err)
	}
	path := filepath.Join(t.TempDir(), "in.wav")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write input: %v", err)
	}
	return path
}

func TestE2ELoopbackFakeBoard(t *testing.T) {
	fb := startFakeBoard(t, 0)
	inPath := writeTestInput(t, 40*240) // 40 blocks = 200 ms
	outPath := filepath.Join(t.TempDir(), "out.wav")

	res, err := runE2E(e2eOptions{
		Board:   fb.addr(),
		Listen:  "127.0.0.1:0",
		In:      inPath,
		Out:     outPath,
		Preset:  "bypass",
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("runE2E: %v (result=%+v)", err, res)
	}
	if !res.OK || res.Error != "" {
		t.Fatalf("result not ok: %+v", res)
	}
	if res.TxDataBlocks != 40 || res.TxZeroBlocks != 6 || res.TxPackets != 46 {
		t.Fatalf("tx = data %d zero %d total %d, want 40/6/46", res.TxDataBlocks, res.TxZeroBlocks, res.TxPackets)
	}
	if res.RxPackets != 46 || res.RxBlocks != 46 || res.Lost != 0 || res.Underrun != 0 || res.Reordered != 0 {
		t.Fatalf("rx stats = %+v", res)
	}
	if res.Clipped != 0 {
		t.Fatalf("clipped = %d, want 0", res.Clipped)
	}
	if res.OutputFrames != 46*240 {
		t.Fatalf("output frames = %d, want %d", res.OutputFrames, 46*240)
	}
	if res.BoardStatus == nil || !res.BoardStatus.PLReady || !res.BoardStatus.NoiseReady || !res.BoardStatus.ASRReady {
		t.Fatalf("board status = %+v", res.BoardStatus)
	}
	if res.ASRCount != 0 || len(res.ASRResults) != 0 {
		t.Fatalf("ASR results captured without ASR enabled: %+v", res.ASRResults)
	}
	if res.ConfigAck == nil || !res.ConfigAck.OK || res.ConfigAck.RefSeq != 1 {
		t.Fatalf("config ack = %+v", res.ConfigAck)
	}
	if res.LatencyMS == nil || math.Abs(*res.LatencyMS) > 1.0 {
		t.Fatalf("latency = %v", res.LatencyMS)
	}

	// Output WAV must be valid 48 kHz stereo and contain the click at the same frame.
	outData, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	outPCM, err := audio.ParseWAV(outData)
	if err != nil {
		t.Fatalf("parse output: %v", err)
	}
	if outPCM.SampleRate != 48000 || outPCM.Channels != 2 || outPCM.Frames() != 46*240 {
		t.Fatalf("output format = %d Hz %d ch %d frames", outPCM.SampleRate, outPCM.Channels, outPCM.Frames())
	}
	if sampleAt, _ := audioBytesAt(outData, 2500); sampleAt < 18000 {
		t.Fatalf("click missing in output at frame 2500: %d", sampleAt)
	}

	// Result JSON contains the expected metric keys (null latency_ms allowed).
	resultData, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(resultData, &raw); err != nil {
		t.Fatalf("result JSON: %v", err)
	}
	for _, key := range []string{"ok", "tx_packets", "rx_packets", "lost", "reordered", "underrun", "clipped", "latency_ms"} {
		if _, ok := raw[key]; !ok {
			t.Fatalf("result JSON missing %q", key)
		}
	}

	fb.mu.Lock()
	configs := append([]protocol.Config(nil), fb.configs...)
	audioRx := fb.audioRx
	fb.mu.Unlock()
	if len(configs) != 1 || len(configs[0].Stages) != 0 {
		t.Fatalf("board configs = %+v", configs)
	}
	if audioRx != 46 {
		t.Fatalf("board audio rx = %d, want 46", audioRx)
	}
}

func TestE2EASRResultCapture(t *testing.T) {
	fb := startFakeBoard(t, 0)
	inPath := writeTestInput(t, 20*240)
	outPath := filepath.Join(t.TempDir(), "out.wav")
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"preset":"bypass","asr":true,"asr_vocal_source":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := runE2E(e2eOptions{
		Board:      fb.addr(),
		Listen:     "127.0.0.1:0",
		In:         inPath,
		Out:        outPath,
		ConfigFile: cfgPath,
		Timeout:    5 * time.Second,
	})
	if err != nil {
		t.Fatalf("runE2E: %v", err)
	}
	if res.ASRCount != 4 || len(res.ASRResults) != 4 {
		t.Fatalf("ASR count = %d results=%d, want 4", res.ASRCount, len(res.ASRResults))
	}
	zh, en, empty, fail := res.ASRResults[0], res.ASRResults[1], res.ASRResults[2], res.ASRResults[3]
	if zh.Language != "zh" || zh.Text != "你好，世界！这是中文字幕。" || !zh.Final || zh.Status != protocol.ASRStatusOK ||
		zh.WindowStartMs != 0 || zh.WindowEndMs != 3000 {
		t.Fatalf("zh result = %+v", zh)
	}
	if en.Language != "en" || en.Text != "Hello world, this is an English subtitle." || en.Final || en.Status != protocol.ASRStatusOK {
		t.Fatalf("en result = %+v", en)
	}
	if empty.Status != protocol.ASRStatusEmpty || empty.Text != "" || empty.Language != "unknown" || !empty.Final {
		t.Fatalf("empty result = %+v", empty)
	}
	if fail.Status != protocol.ASRStatusError || fail.Text != "ASR 服务不可用" || !fail.Final {
		t.Fatalf("error result = %+v", fail)
	}
	fb.mu.Lock()
	configs := append([]protocol.Config(nil), fb.configs...)
	fb.mu.Unlock()
	if len(configs) != 1 || !configs[0].ASREnabled || !configs[0].ASRVocalSource {
		t.Fatalf("board configs = %+v", configs)
	}
}

func TestCLIStatsAndExit(t *testing.T) {
	fb := startFakeBoard(t, 0)
	dir := t.TempDir()
	inPath := writeTestInput(t, 10*240)
	outPath := filepath.Join(dir, "out.wav")
	statsPath := filepath.Join(dir, "stats.json")
	var stdout, stderr bytes.Buffer
	code := runCLI([]string{
		"--board", fb.addr(),
		"--listen", "127.0.0.1:0",
		"--in", inPath,
		"--out", outPath,
		"--stats", statsPath,
		"--preset", "bypass",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("runCLI exit=%d stderr=%s", code, stderr.String())
	}
	var outJSON map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &outJSON); err != nil {
		t.Fatalf("stdout JSON: %v\n%s", err, stdout.String())
	}
	if outJSON["ok"] != true {
		t.Fatalf("stdout ok = %v", outJSON["ok"])
	}
	statsData, err := os.ReadFile(statsPath)
	if err != nil {
		t.Fatalf("read stats file: %v", err)
	}
	var statsJSON map[string]any
	if err := json.Unmarshal(statsData, &statsJSON); err != nil {
		t.Fatalf("stats JSON: %v", err)
	}
	for _, key := range []string{"tx_packets", "rx_packets", "lost", "reordered", "underrun", "clipped", "latency_ms", "asr_results"} {
		if _, ok := statsJSON[key]; !ok {
			t.Fatalf("stats JSON missing %q", key)
		}
	}
	if _, err := os.Stat(outPath); err != nil {
		t.Fatalf("output WAV not written: %v", err)
	}

	// Missing --in is a usage error.
	stdout.Reset()
	stderr.Reset()
	if code := runCLI(nil, &stdout, &stderr); code != 2 {
		t.Fatalf("missing --in exit = %d, want 2", code)
	}
}

func audioBytesAt(wavData []byte, frame int) (int16, bool) {
	// WAV produced by audio.EncodeWAV has 44-byte header, stereo S16LE.
	off := 44 + frame*4
	if off+4 > len(wavData) {
		return 0, false
	}
	return int16(binary.LittleEndian.Uint16(wavData[off : off+2])), true
}

func TestE2EConfigRejected(t *testing.T) {
	fb := startFakeBoard(t, protocol.StatusBadParams)
	inPath := writeTestInput(t, 10*240)
	outPath := filepath.Join(t.TempDir(), "out.wav")

	res, err := runE2E(e2eOptions{
		Board:   fb.addr(),
		Listen:  "127.0.0.1:0",
		In:      inPath,
		Out:     outPath,
		Preset:  "lowpass_1k",
		Timeout: 5 * time.Second,
	})
	if err == nil {
		t.Fatal("config rejection did not fail")
	}
	if !strings.Contains(err.Error(), "配置参数无效") {
		t.Fatalf("error = %v", err)
	}
	if res.OK || res.Error == "" {
		t.Fatalf("result = %+v", res)
	}
	if res.ConfigAck == nil || res.ConfigAck.OK || res.ConfigAck.Status != protocol.StatusBadParams {
		t.Fatalf("config ack = %+v", res.ConfigAck)
	}
	if res.TxDataBlocks != 0 {
		t.Fatalf("audio sent despite rejected config: %d", res.TxDataBlocks)
	}
}

func TestE2EBoardAbsent(t *testing.T) {
	probe, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("probe listen: %v", err)
	}
	addr := probe.LocalAddr().String()
	_ = probe.Close()

	inPath := writeTestInput(t, 100*240) // 500 ms
	outPath := filepath.Join(t.TempDir(), "out.wav")
	start := time.Now()
	res, err := runE2E(e2eOptions{
		Board:   addr,
		Listen:  "127.0.0.1:0",
		In:      inPath,
		Out:     outPath,
		Timeout: 4 * time.Second,
	})
	if err == nil {
		t.Fatal("absent board did not fail")
	}
	if !strings.Contains(err.Error(), "板子无响应") {
		t.Fatalf("error = %v", err)
	}
	if res.OK {
		t.Fatal("result ok=true for absent board")
	}
	if elapsed := time.Since(start); elapsed > 2500*time.Millisecond {
		t.Fatalf("absent board took too long: %v", elapsed)
	}
	if _, err := os.Stat(outPath); err == nil {
		t.Fatal("output WAV written with no received audio")
	}
}

func TestE2EInvalidInput(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "bad.wav")
	if err := os.WriteFile(bad, []byte("not a wav file"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := runE2E(e2eOptions{
		Board:  "127.0.0.1:1",
		Listen: "127.0.0.1:0",
		In:     bad,
		Out:    filepath.Join(t.TempDir(), "out.wav"),
	})
	if err == nil || res.OK {
		t.Fatalf("invalid input succeeded: %+v", res)
	}
	if !strings.Contains(err.Error(), "解码输入失败") {
		t.Fatalf("error = %v", err)
	}
}
