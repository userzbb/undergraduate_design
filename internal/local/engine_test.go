package local

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/userzbb/undergraduate_design/internal/asr"
	"github.com/userzbb/undergraduate_design/internal/client"
	"github.com/userzbb/undergraduate_design/internal/protocol"
)

const fastTick = 80 * time.Microsecond

func makeBlocks(n int, fill func(frame int, l, r float64) (float64, float64)) [][]byte {
	blocks := make([][]byte, n)
	for b := range n {
		blk := make([]byte, blockBytes)
		for i := range blockFrames {
			frame := b*blockFrames + i
			l, r := fill(frame, 0, 0)
			binary.LittleEndian.PutUint16(blk[4*i:], uint16(clampSample(l)))
			binary.LittleEndian.PutUint16(blk[4*i+2:], uint16(clampSample(r)))
		}
		blocks[b] = blk
	}
	return blocks
}

func sineBlocks(n int, freq float64, amp float64) [][]byte {
	return makeBlocks(n, func(frame int, _, _ float64) (float64, float64) {
		v := amp * math.Sin(2*math.Pi*freq*float64(frame)/48000)
		return v, v
	})
}

type capture struct {
	mu     sync.Mutex
	blocks [][]byte
}

func (c *capture) write(block []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	cp := make([]byte, len(block))
	copy(cp, block)
	c.blocks = append(c.blocks, cp)
	return nil
}

func (c *capture) snapshot() [][]byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([][]byte(nil), c.blocks...)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func rmsOfBlocks(blocks [][]byte) float64 {
	if len(blocks) == 0 {
		return 0
	}
	var sum float64
	var count float64
	for _, blk := range blocks {
		for i := 0; i < blockSamples; i++ {
			v := float64(int16(binary.LittleEndian.Uint16(blk[2*i:]))) / 32768.0
			sum += v * v
			count++
		}
	}
	return math.Sqrt(sum / count)
}

func newEngine(t *testing.T, out func([]byte) error) *Engine {
	t.Helper()
	eng, err := New(Options{Output: out, Tick: fastTick})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return eng
}

func TestStartPauseResumeStopAndCounts(t *testing.T) {
	cap := &capture{}
	eng := newEngine(t, cap.write)
	blocks := sineBlocks(40, 440, 8000)
	if err := eng.Start(blocks); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitFor(t, "some blocks sent", func() bool { return eng.Snapshot().InputBlocksSent > 3 })
	if err := eng.Pause(); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	paused := eng.Snapshot()
	if paused.Phase != client.PhasePaused || !paused.Paused {
		t.Fatalf("paused snapshot phase=%q paused=%v", paused.Phase, paused.Paused)
	}
	sentAtPause := paused.InputBlocksSent
	time.Sleep(25 * time.Millisecond)
	if got := eng.Snapshot().InputBlocksSent; got != sentAtPause {
		t.Fatalf("input blocks advanced while paused: %d -> %d", sentAtPause, got)
	}
	if err := eng.Resume(); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	waitFor(t, "finished", func() bool { return eng.Snapshot().Phase == client.PhaseFinished })
	st := eng.Snapshot()
	if st.InputBlocksSent != 40 || st.InputBlocksTotal != 40 {
		t.Fatalf("blocks sent=%d total=%d", st.InputBlocksSent, st.InputBlocksTotal)
	}
	if st.TxAudioPackets != 46 || st.TxZeroBlocks != 6 || st.TxDataBlocks != 40 {
		t.Fatalf("packets=%d data=%d zero=%d, want 46/40/6", st.TxAudioPackets, st.TxDataBlocks, st.TxZeroBlocks)
	}
	if !st.HaveSpectrum || len(st.Spectrum) != protocol.SpectrumBins {
		t.Fatalf("spectrum missing: have=%v len=%d", st.HaveSpectrum, len(st.Spectrum))
	}
	if st.StatusFlags.StreamActive {
		t.Fatal("streamActive still set after finish")
	}
	if got := len(cap.snapshot()); got != 46 {
		t.Fatalf("captured %d output blocks, want 46", got)
	}
	// A second session starts cleanly and can be stopped early.
	if err := eng.Start(blocks); err != nil {
		t.Fatalf("second Start: %v", err)
	}
	waitFor(t, "second session streaming", func() bool { return eng.Snapshot().InputBlocksSent > 1 })
	eng.Stop()
	st = eng.Snapshot()
	if st.Phase != client.PhaseIdle || st.Paused {
		t.Fatalf("after Stop phase=%q paused=%v", st.Phase, st.Paused)
	}
	if st.InputBlocksSent >= 40 {
		t.Fatalf("Stop did not halt processing: sent=%d", st.InputBlocksSent)
	}
}

func TestStartRejectsEmptyInput(t *testing.T) {
	eng := newEngine(t, nil)
	if err := eng.Start(nil); err == nil || !strings.Contains(err.Error(), "音频文件") {
		t.Fatalf("Start(nil) error = %v", err)
	}
}

func TestBiquadLowpassAttenuates(t *testing.T) {
	blocks := sineBlocks(70, 1000, 16000)

	run := func(cfg protocol.Config) float64 {
		cap := &capture{}
		eng := newEngine(t, cap.write)
		if err := eng.Start(blocks); err != nil {
			t.Fatalf("Start: %v", err)
		}
		if _, err := eng.ApplyConfig(cfg); err != nil {
			t.Fatalf("ApplyConfig: %v", err)
		}
		waitFor(t, "finished", func() bool { return eng.Snapshot().Phase == client.PhaseFinished })
		out := cap.snapshot()
		return rmsOfBlocks(out[len(out)-30 : len(out)-8])
	}

	bypass := run(protocol.DefaultConfig())
	lp := protocol.DefaultConfig()
	lp.Stages = []protocol.Stage{{Enabled: true, Type: protocol.StageLowpass, FcHz: 100, Q: 0.707, GainDB: 0}}
	filtered := run(lp)
	if bypass < 0.25 {
		t.Fatalf("bypass RMS too low: %v", bypass)
	}
	if filtered > bypass*0.05 {
		t.Fatalf("lowpass 100 Hz did not attenuate 1 kHz: bypass=%v filtered=%v", bypass, filtered)
	}
}

func TestVocalExtractionKeepsCenterDropsSide(t *testing.T) {
	// Pure center: identical L/R. Pure side: R is inverted.
	center := sineBlocks(50, 440, 12000)
	side := makeBlocks(50, func(frame int, _, _ float64) (float64, float64) {
		v := 12000 * math.Sin(2*math.Pi*440*float64(frame)/48000)
		return v, -v
	})

	run := func(blocks [][]byte, vocal bool) float64 {
		cap := &capture{}
		eng := newEngine(t, cap.write)
		if err := eng.Start(blocks); err != nil {
			t.Fatalf("Start: %v", err)
		}
		cfg := protocol.DefaultConfig()
		cfg.VocalEnabled = vocal
		if _, err := eng.ApplyConfig(cfg); err != nil {
			t.Fatalf("ApplyConfig: %v", err)
		}
		waitFor(t, "finished", func() bool { return eng.Snapshot().Phase == client.PhaseFinished })
		out := cap.snapshot()
		return rmsOfBlocks(out[len(out)-24 : len(out)-8])
	}

	centerVocal := run(center, true)
	sideVocal := run(side, true)
	sideRaw := run(side, false)
	if centerVocal < 0.1 {
		t.Fatalf("center signal lost with vocal extraction: rms=%v", centerVocal)
	}
	if sideVocal > centerVocal*0.25 {
		t.Fatalf("side signal not suppressed: side=%v center=%v", sideVocal, centerVocal)
	}
	if sideRaw < 0.15 {
		t.Fatalf("bypass side signal unexpectedly low: %v", sideRaw)
	}
}

type asrCall struct {
	query    map[string]string
	bodyLen  int
	channels string
}

func startASRServer(t *testing.T, handler func(call asrCall) map[string]any) (*httptest.Server, func() []asrCall) {
	t.Helper()
	var mu sync.Mutex
	var calls []asrCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/transcribe" {
			http.NotFound(w, r)
			return
		}
		q := map[string]string{}
		for k := range r.URL.Query() {
			q[k] = r.URL.Query().Get(k)
		}
		body, _ := io.ReadAll(r.Body)
		call := asrCall{query: q, bodyLen: len(body), channels: q["channels"]}
		mu.Lock()
		calls = append(calls, call)
		mu.Unlock()
		resp := handler(call)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []asrCall {
		mu.Lock()
		defer mu.Unlock()
		return append([]asrCall(nil), calls...)
	}
}

func TestASRWindowsRequestsAndResultMapping(t *testing.T) {
	var eng *Engine
	var mu sync.Mutex
	var got []asrCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		q := map[string]string{}
		for k := range r.URL.Query() {
			q[k] = r.URL.Query().Get(k)
		}
		mu.Lock()
		got = append(got, asrCall{query: q, bodyLen: len(body), channels: q["channels"]})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if q["start_ms"] == "2000" {
			// The second 10 s window repeats the first sentence and adds a new
			// one; make sure the first result is delivered before answering so
			// the rolling order is deterministic.
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) && !eng.Snapshot().HaveASR {
				time.Sleep(2 * time.Millisecond)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"status": 0, "text": "你好，世界。Hello world.", "language": "en"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": 0, "text": "你好，世界。", "language": "zh"})
	}))
	defer srv.Close()
	ac, err := asr.NewClient(srv.URL, "auto", 5*time.Second)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	eng = newEngine(t, nil)
	eng.SetASR(ac, true)
	blocks := sineBlocks(2700, 440, 8000) // 13.5 s -> windows at 10 s and 12 s (margin for replies)
	if err := eng.Start(blocks); err != nil {
		t.Fatalf("Start: %v", err)
	}
	cfg := protocol.DefaultConfig()
	cfg.ASREnabled = true
	if _, err := eng.ApplyConfig(cfg); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	waitFor(t, "two asr results", func() bool {
		st := eng.Snapshot()
		return st.ASRHistory != nil && len(st.ASRHistory) >= 2
	})
	st := eng.Snapshot()
	if !st.HaveASR || !st.StatusFlags.ASRReady {
		t.Fatalf("asr flags: have=%v flags=%+v", st.HaveASR, st.StatusFlags)
	}
	hist := st.ASRHistory
	if hist[0].Text != "你好，世界。" || hist[0].Language != "zh" || hist[0].Status != protocol.ASRStatusOK {
		t.Fatalf("first result = %+v", hist[0])
	}
	if hist[0].WindowStartMs != 0 || hist[0].WindowEndMs != 10000 {
		t.Fatalf("first window = %d..%d, want 0..10000", hist[0].WindowStartMs, hist[0].WindowEndMs)
	}
	if hist[1].Text != "Hello world." || hist[1].Language != "en" {
		t.Fatalf("second result = %+v", hist[1])
	}
	if hist[1].WindowStartMs != 2000 || hist[1].WindowEndMs != 12000 {
		t.Fatalf("second window = %d..%d, want 2000..12000", hist[1].WindowStartMs, hist[1].WindowEndMs)
	}
	mu.Lock()
	calls := append([]asrCall(nil), got...)
	mu.Unlock()
	if len(calls) < 2 {
		t.Fatalf("asr server got %d calls", len(calls))
	}
	if calls[0].query["window_ms"] != "10000" || calls[0].query["rate"] != "48000" || calls[0].query["channels"] != "2" {
		t.Fatalf("first call query = %v", calls[0].query)
	}
	wantBytes := 480000 * 2 * 2
	if calls[0].bodyLen != wantBytes {
		t.Fatalf("first call body = %d bytes, want %d", calls[0].bodyLen, wantBytes)
	}
	if calls[1].query["start_ms"] != "2000" {
		t.Fatalf("second call start_ms = %q, want 2000", calls[1].query["start_ms"])
	}
}

func TestASRVocalSourceSendsMono(t *testing.T) {
	srv, calls := startASRServer(t, func(asrCall) map[string]any {
		return map[string]any{"status": 0, "text": "仅人声", "language": "zh"}
	})
	ac, err := asr.NewClient(srv.URL, "zh", 2*time.Second)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	eng := newEngine(t, nil)
	eng.SetASR(ac, true)
	if err := eng.Start(sineBlocks(2300, 440, 8000)); err != nil { // 11.5 s -> one 10 s window
		t.Fatalf("Start: %v", err)
	}
	cfg := protocol.DefaultConfig()
	cfg.ASREnabled = true
	cfg.ASRVocalSource = true // independent of VocalEnabled (still false)
	if _, err := eng.ApplyConfig(cfg); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	waitFor(t, "one asr result", func() bool { return eng.Snapshot().HaveASR })
	st := eng.Snapshot()
	if st.ASR.Status != protocol.ASRStatusOK || st.ASR.Text != "仅人声" || st.ASR.Language != "zh" {
		t.Fatalf("result = %+v", st.ASR)
	}
	if st.StatusFlags.VocalActive {
		t.Fatal("vocal playback flag must stay off when only ASR vocal source is on")
	}
	got := calls()
	if len(got) == 0 || got[0].query["channels"] != "1" || got[0].query["language"] != "zh" {
		t.Fatalf("calls = %+v", got)
	}
	if got[0].bodyLen != 480000*1*2 {
		t.Fatalf("mono body = %d, want %d", got[0].bodyLen, 960000)
	}
}

func TestASRErrorAndEmptyMapping(t *testing.T) {
	t.Run("error", func(t *testing.T) {
		srv, _ := startASRServer(t, func(asrCall) map[string]any {
			return map[string]any{"status": 1, "error": "模型加载失败"}
		})
		ac, _ := asr.NewClient(srv.URL, "zh", 5*time.Second)
		eng := newEngine(t, nil)
		eng.SetASR(ac, true)
		if err := eng.Start(sineBlocks(2300, 440, 8000)); err != nil {
			t.Fatalf("Start: %v", err)
		}
		cfg := protocol.DefaultConfig()
		cfg.ASREnabled = true
		if _, err := eng.ApplyConfig(cfg); err != nil {
			t.Fatalf("ApplyConfig: %v", err)
		}
		waitFor(t, "error result", func() bool { return eng.Snapshot().HaveASR })
		rec := eng.Snapshot().ASR
		if rec.Status != protocol.ASRStatusError || rec.Text != "模型加载失败" || rec.Language != "zh" {
			t.Fatalf("error record = %+v", rec)
		}
	})

	t.Run("empty does not spam", func(t *testing.T) {
		srv, _ := startASRServer(t, func(asrCall) map[string]any {
			return map[string]any{"status": 0, "text": "", "language": "zh"}
		})
		ac, _ := asr.NewClient(srv.URL, "zh", 5*time.Second)
		eng := newEngine(t, nil)
		eng.SetASR(ac, true)
		if err := eng.Start(sineBlocks(2400, 440, 8000)); err != nil { // 12 s -> two windows
			t.Fatalf("Start: %v", err)
		}
		cfg := protocol.DefaultConfig()
		cfg.ASREnabled = true
		if _, err := eng.ApplyConfig(cfg); err != nil {
			t.Fatalf("ApplyConfig: %v", err)
		}
		waitFor(t, "first empty result", func() bool { return eng.Snapshot().HaveASR })
		first := eng.Snapshot().ASR
		if first.Status != protocol.ASRStatusEmpty || first.Text != "" {
			t.Fatalf("empty record = %+v", first)
		}
		waitFor(t, "engine finished", func() bool { return eng.Snapshot().Phase == client.PhaseFinished })
		st := eng.Snapshot()
		if len(st.ASRHistory) != 1 || st.ASR.ResultSeq != first.ResultSeq {
			t.Fatalf("silence windows must not append records: history=%d seq=%d (first seq %d)", len(st.ASRHistory), st.ASR.ResultSeq, first.ResultSeq)
		}
	})
}

func TestASRUnavailableDoesNotBlockVocalAndEQ(t *testing.T) {
	requests := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.URL.Path
		_, _ = w.Write([]byte(`{"status":0,"text":"late","language":"en"}`))
	}))
	defer srv.Close()

	eng := newEngine(t, nil)
	if err := eng.Start(sineBlocks(820, 440, 8000)); err != nil {
		t.Fatalf("Start: %v", err)
	}
	cfg := protocol.DefaultConfig()
	cfg.ASREnabled = true
	cfg.VocalEnabled = true
	cfg.Stages = []protocol.Stage{
		{Enabled: true, Type: protocol.StagePeakingEQ, FcHz: 1000, Q: 1, GainDB: 6},
		{Enabled: true, Type: protocol.StageHighpass, FcHz: 80, Q: 0.707},
	}
	seq, err := eng.ApplyConfig(cfg)
	if err != nil {
		t.Fatalf("ApplyConfig with ASR down must still apply vocal/EQ: %v", err)
	}
	st := eng.Snapshot()
	if seq == 0 || !st.HaveAck || !st.LastAck.OK || st.LastAck.Status != protocol.StatusOK {
		t.Fatalf("ack = %+v seq=%d have=%v", st.LastAck, seq, st.HaveAck)
	}
	if !st.StatusFlags.VocalActive || !st.StatusFlags.StreamActive {
		t.Fatalf("flags = %+v, want vocal+stream active", st.StatusFlags)
	}
	if st.StatusFlags.ASRActive {
		t.Fatal("ASR active flag set without service")
	}

	// Even if the ASR service becomes ready while the forced-off config is
	// running, this session keeps ASR off until the config is applied again.
	ac, err := asr.NewClient(srv.URL, "auto", 2*time.Second)
	if err != nil {
		t.Fatalf("asr.NewClient: %v", err)
	}
	eng.SetASR(ac, true)
	waitFor(t, "stream finished", func() bool {
		return eng.Snapshot().Phase == client.PhaseFinished
	})
	select {
	case path := <-requests:
		t.Fatalf("unexpected ASR request %s after ASR was forced off", path)
	default:
	}

	// A fresh session with a ready ASR service accepts ASR on re-apply.
	if err := eng.Start(sineBlocks(820, 440, 8000)); err != nil {
		t.Fatalf("second Start: %v", err)
	}
	if _, err := eng.ApplyConfig(cfg); err != nil {
		t.Fatalf("ApplyConfig with ready ASR: %v", err)
	}
	if !eng.Snapshot().StatusFlags.ASRActive {
		t.Fatal("ASR active flag not set after re-apply with ready service")
	}
	eng.Stop()
}

func TestDenoiseApplyWithASRUnavailable(t *testing.T) {
	eng := newEngine(t, nil)
	if err := eng.Start(sineBlocks(420, 300, 6000)); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := eng.LearnNoise(); err != nil {
		t.Fatalf("LearnNoise: %v", err)
	}
	waitFor(t, "noise ready", func() bool {
		st := eng.Snapshot()
		return st.StatusFlags.NoiseReady && !st.StatusFlags.NoiseLearning
	})
	cfg := protocol.DefaultConfig()
	cfg.ASREnabled = true
	cfg.VocalEnabled = true
	cfg.DenoiseEnabled = true
	cfg.DenoiseStrength = 60
	if _, err := eng.ApplyConfig(cfg); err != nil {
		t.Fatalf("ApplyConfig denoise with ASR down: %v", err)
	}
	st := eng.Snapshot()
	if !st.HaveAck || !st.LastAck.OK {
		t.Fatalf("ack = %+v", st.LastAck)
	}
	if !st.StatusFlags.DenoiseActive || !st.StatusFlags.VocalActive {
		t.Fatalf("flags = %+v, want denoise+vocal active", st.StatusFlags)
	}
	if st.StatusFlags.ASRActive {
		t.Fatal("ASR active flag set without service")
	}
	eng.Stop()
}

func TestDenoiseLearnThenApply(t *testing.T) {
	eng := newEngine(t, nil)
	if _, err := eng.LearnNoise(); err == nil {
		t.Fatal("LearnNoise succeeded before Start")
	}
	blocks := sineBlocks(420, 300, 6000)
	if err := eng.Start(blocks); err != nil {
		t.Fatalf("Start: %v", err)
	}
	cfg := protocol.DefaultConfig()
	cfg.DenoiseEnabled = true
	cfg.DenoiseStrength = 60
	if _, err := eng.ApplyConfig(cfg); err == nil || !strings.Contains(err.Error(), "噪声谱") {
		t.Fatalf("denoise before learn err = %v", err)
	}
	if _, err := eng.LearnNoise(); err != nil {
		t.Fatalf("LearnNoise: %v", err)
	}
	if !eng.Snapshot().StatusFlags.NoiseLearning {
		t.Fatal("noiseLearning flag not set")
	}
	waitFor(t, "noise ready", func() bool {
		st := eng.Snapshot()
		return st.StatusFlags.NoiseReady && !st.StatusFlags.NoiseLearning
	})
	if _, err := eng.ApplyConfig(cfg); err != nil {
		t.Fatalf("ApplyConfig denoise: %v", err)
	}
	st := eng.Snapshot()
	if !st.StatusFlags.DenoiseActive || !st.HaveAck || !st.LastAck.OK {
		t.Fatalf("denoise flags=%+v ack=%+v", st.StatusFlags, st.LastAck)
	}
	waitFor(t, "finished", func() bool { return eng.Snapshot().Phase == client.PhaseFinished })
}

func TestApplyConfigIdleAndValidation(t *testing.T) {
	eng := newEngine(t, nil)
	if _, err := eng.ApplyConfig(protocol.DefaultConfig()); err == nil {
		t.Fatal("ApplyConfig idle succeeded")
	}
	if err := eng.Start(sineBlocks(200, 440, 8000)); err != nil {
		t.Fatalf("Start: %v", err)
	}
	bad := protocol.DefaultConfig()
	bad.Stages = []protocol.Stage{{Enabled: true, Type: protocol.StagePeakingEQ, FcHz: 5, Q: 1, GainDB: 0}}
	if _, err := eng.ApplyConfig(bad); err == nil {
		t.Fatal("invalid config accepted")
	}
	good := protocol.DefaultConfig()
	good.Stages = []protocol.Stage{{Enabled: true, Type: protocol.StagePeakingEQ, FcHz: 1000, Q: 1, GainDB: 3}}
	seq, err := eng.ApplyConfig(good)
	if err != nil {
		t.Fatalf("ApplyConfig good: %v", err)
	}
	st := eng.Snapshot()
	if st.ConfigSeq != seq || st.BoardConfigSeq != seq || !st.LastAck.OK || st.ConfigPending {
		t.Fatalf("config state seq=%d acked=%d ack=%+v pending=%v", st.ConfigSeq, st.BoardConfigSeq, st.LastAck, st.ConfigPending)
	}
	eng.Stop()
}

func TestSpectrumPeakMatchesTone(t *testing.T) {
	eng := newEngine(t, nil)
	if err := eng.Start(sineBlocks(40, 1000, 12000)); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitFor(t, "spectrum", func() bool { return eng.Snapshot().HaveSpectrum })
	waitFor(t, "finished", func() bool { return eng.Snapshot().Phase == client.PhaseFinished })
	st := eng.Snapshot()
	best, bestMag := 1, uint16(0)
	for k := 1; k < len(st.Spectrum); k++ {
		if st.Spectrum[k] > bestMag {
			bestMag = st.Spectrum[k]
			best = k
		}
	}
	if best < 20 || best > 23 {
		t.Fatalf("peak bin = %d, want ~21 (1000 Hz / 46.875 Hz)", best)
	}
	if bestMag == 0 {
		t.Fatal("peak magnitude is zero")
	}
}
