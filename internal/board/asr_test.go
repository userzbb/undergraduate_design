package board

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/userzbb/undergraduate_design/internal/asr"
	"github.com/userzbb/undergraduate_design/internal/dsp"
	"github.com/userzbb/undergraduate_design/internal/protocol"
)

type asrCapture struct {
	mu      sync.Mutex
	reqs    []asrReqInfo
	handler func(n int, w http.ResponseWriter, r *http.Request)
	calls   int32
}

type asrReqInfo struct {
	method  string
	path    string
	query   map[string]string
	bodyLen int
	body    []byte
	firstL  int16
	firstR  int16
	lastL   int16
	lastR   int16
}

func newMockASR(t *testing.T, handler func(n int, w http.ResponseWriter, r *http.Request)) (*httptest.Server, *asrCapture) {
	t.Helper()
	cap := &asrCapture{handler: handler}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(atomic.AddInt32(&cap.calls, 1))
		body, _ := io.ReadAll(r.Body)
		q := map[string]string{}
		for k := range r.URL.Query() {
			q[k] = r.URL.Query().Get(k)
		}
		info := asrReqInfo{
			method:  r.Method,
			path:    r.URL.Path,
			query:   q,
			bodyLen: len(body),
			body:    body,
		}
		if len(body) >= 4 {
			info.firstL = int16(binary.LittleEndian.Uint16(body[0:2]))
			info.firstR = int16(binary.LittleEndian.Uint16(body[2:4]))
			info.lastL = int16(binary.LittleEndian.Uint16(body[len(body)-4 : len(body)-2]))
			info.lastR = int16(binary.LittleEndian.Uint16(body[len(body)-2:]))
		}
		cap.mu.Lock()
		cap.reqs = append(cap.reqs, info)
		cap.mu.Unlock()
		handler(n, w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, cap
}

func (c *asrCapture) snapshot() []asrReqInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]asrReqInfo, len(c.reqs))
	copy(out, c.reqs)
	return out
}

func testFrameVals(f int) (int16, int16) {
	l := int16((f*7)%20000 - 10000)
	r := int16(-((f * 11) % 18000) + 9000)
	return l, r
}

func TestASRRawTapZhEnWindows(t *testing.T) {
	if asrWindowFrames != 480000 || asrStepFrames != 96000 || asrWindowMs != 10000 {
		t.Fatalf("window config = frames %d step %d ms %d, want 480000/96000/10000", asrWindowFrames, asrStepFrames, asrWindowMs)
	}
	srv, cap := newMockASR(t, func(n int, w http.ResponseWriter, r *http.Request) {
		start := r.URL.Query().Get("start_ms")
		w.Header().Set("Content-Type", "application/json")
		if start == "0" {
			json.NewEncoder(w).Encode(map[string]any{
				"status": 0, "text": "你好世界", "language": "zh",
				"window_start_ms": 0, "window_end_ms": 10000,
			})
		} else {
			json.NewEncoder(w).Encode(map[string]any{
				"status": 0, "text": "hello world", "language": "en",
				"window_start_ms": 2000, "window_end_ms": 12000,
			})
		}
	})
	e := newEnv(t, func(o *Options) {
		o.ASR = newASRClient(t, srv.URL, "auto", 30*time.Second)
	})
	if len(e.srv.asrTap) != 480000*2 {
		t.Fatalf("asrTap len = %d, want 960000 int16 (10 s stereo)", len(e.srv.asrTap))
	}
	e.control(50, 1, protocol.CmdStart)
	e.config(50, 2, protocol.Config{Version: 1, ASREnabled: true})
	if ack := decodeAck(t, e.lastPacket(protocol.TypeAck)); ack.Status != 0 {
		t.Fatalf("asr config ack = %+v", ack)
	}
	if got := e.pl.LEDs(); got != 0x05 {
		t.Fatalf("LEDs = %04b, want stream+ASR 0101", got)
	}
	// 12 s = 2400 blocks -> 10 s window at 10 s (0..10000) and next at
	// 12 s with 2 s hop (2000..12000).
	for b := range 2400 {
		pcm := make([]int16, audioBlockSamples)
		base := b * audioBlockFrames
		for i := range audioBlockFrames {
			l, r := testFrameVals(base + i)
			pcm[2*i] = l
			pcm[2*i+1] = r
		}
		e.audio(50, uint32(b), pcm)
	}
	results := e.waitPackets(protocol.TypeASRResult, 2, 5*time.Second)
	if len(results) != 2 {
		t.Fatalf("asr results = %d", len(results))
	}
	r0, err := protocol.DecodeASR(results[0].payload)
	if err != nil {
		t.Fatal(err)
	}
	r1, err := protocol.DecodeASR(results[1].payload)
	if err != nil {
		t.Fatal(err)
	}
	if r0.ResultSeq != 0 || r0.WindowStartMs != 0 || r0.WindowEndMs != 10000 || r0.Status != protocol.ASRStatusOK || r0.Flags&protocol.ASRFlagFinal == 0 {
		t.Fatalf("result0 = %+v", r0)
	}
	if r0.Text != "你好世界" || r0.TextLen != 12 || langString(r0.Language) != "zh" {
		t.Fatalf("result0 text/lang: %q len=%d lang=%q", r0.Text, r0.TextLen, langString(r0.Language))
	}
	if r1.ResultSeq != 1 || r1.WindowStartMs != 2000 || r1.WindowEndMs != 12000 || r1.Text != "hello world" || langString(r1.Language) != "en" {
		t.Fatalf("result1 = %+v lang=%q", r1, langString(r1.Language))
	}
	if results[0].hdr.Session != 50 || results[1].hdr.Session != 50 {
		t.Fatalf("result session wrong")
	}
	// Audio streamed normally alongside ASR.
	if got := len(e.packets(protocol.TypeAudioBoard2PC)); got != 2400 {
		t.Fatalf("tx audio packets = %d, want 2400", got)
	}

	// Inspect captured HTTP requests: raw stereo tap = last 10 s of input.
	reqs := cap.snapshot()
	if len(reqs) != 2 {
		t.Fatalf("asr requests = %d", len(reqs))
	}
	for i, wantStart := range []int{0, 2000} {
		rq := reqs[i]
		if rq.method != http.MethodPost || rq.path != "/v1/transcribe" {
			t.Fatalf("request %d = %s %s", i, rq.method, rq.path)
		}
		wantQ := map[string]string{
			"start_ms":  itoa(wantStart),
			"window_ms": "10000",
			"rate":      "48000",
			"channels":  "2",
			"language":  "auto",
		}
		for k, v := range wantQ {
			if rq.query[k] != v {
				t.Errorf("request %d query %s = %q, want %q", i, k, rq.query[k], v)
			}
		}
		if rq.bodyLen != 480000*2*2 {
			t.Fatalf("request %d body len = %d, want %d (10 s stereo S16LE)", i, rq.bodyLen, 480000*2*2)
		}
		wantFirstL, wantFirstR := testFrameVals(wantStart * 48)
		wantLastL, wantLastR := testFrameVals(wantStart*48 + asrWindowFrames - 1)
		if rq.firstL != wantFirstL || rq.firstR != wantFirstR {
			t.Errorf("request %d first frame = (%d,%d), want (%d,%d)", i, rq.firstL, rq.firstR, wantFirstL, wantFirstR)
		}
		if rq.lastL != wantLastL || rq.lastR != wantLastR {
			t.Errorf("request %d last frame = (%d,%d), want (%d,%d)", i, rq.lastL, rq.lastR, wantLastL, wantLastR)
		}
	}
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	return string(b[i:])
}

func langString(l [8]byte) string {
	n := 0
	for n < len(l) && l[n] != 0 {
		n++
	}
	return string(l[:n])
}

func TestASRErrorTimeoutRecoveryAndAudioContinues(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	srv, _ := newMockASR(t, func(n int, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch n {
		case 1:
			w.Write([]byte(`{"status":1,"text":"","error":"model not loaded"}`))
		case 2:
			// Hang past the client's 200 ms timeout.
			select {
			case <-r.Context().Done():
			case <-release:
			}
		default:
			w.Write([]byte(`{"status":0,"text":"恢复成功","language":"zh"}`))
		}
	})
	e := newEnv(t, func(o *Options) {
		o.ASR = newASRClient(t, srv.URL, "auto", 200*time.Millisecond)
	})
	e.control(60, 1, protocol.CmdStart)
	e.config(60, 2, protocol.Config{Version: 1, ASREnabled: true})
	if ack := decodeAck(t, e.lastPacket(protocol.TypeAck)); ack.Status != 0 {
		t.Fatalf("config ack = %+v", ack)
	}
	seq := uint32(0)
	feed := func(n int) {
		for range n {
			e.audio(60, seq, make([]int16, audioBlockSamples))
			seq++
		}
	}
	// First window (10 s = 2000 blocks) -> service status error.
	feed(2000)
	res := e.waitPackets(protocol.TypeASRResult, 1, 5*time.Second)
	r, err := protocol.DecodeASR(res[0].payload)
	if err != nil {
		t.Fatal(err)
	}
	if r.ResultSeq != 0 || r.Status != protocol.ASRStatusError || r.Text != "model not loaded" || r.WindowStartMs != 0 || r.WindowEndMs != 10000 {
		t.Fatalf("error result = %+v", r)
	}
	if got := e.pl.LEDs(); got != 0x0D {
		t.Fatalf("LEDs after ASR error = %04b, want stream+ASR+ATTN 1101", got)
	}

	// Second window (2 s hop = 400 blocks -> block 2400) -> timeout. Feed 10
	// more blocks while the request hangs: audio must keep flowing.
	feed(400) // block 2400 triggers request 2
	feed(10)  // extra blocks while timeout pending
	audioBefore := len(e.packets(protocol.TypeAudioBoard2PC))
	if audioBefore != 2410 {
		t.Fatalf("audio packets during ASR timeout = %d, want 2410", audioBefore)
	}
	res = e.waitPackets(protocol.TypeASRResult, 2, 5*time.Second)
	r, err = protocol.DecodeASR(res[1].payload)
	if err != nil {
		t.Fatal(err)
	}
	if r.ResultSeq != 1 || r.Status != protocol.ASRStatusError || r.WindowStartMs != 2000 || r.WindowEndMs != 12000 {
		t.Fatalf("timeout result = %+v", r)
	}
	if r.Text == "" || !utf8.ValidString(r.Text) {
		t.Fatalf("timeout text invalid: %q", r.Text)
	}
	if got := e.pl.LEDs(); got != 0x0D {
		t.Fatalf("LEDs after ASR timeout = %04b, want 1101", got)
	}
	// Audio output continued through the timeout.
	if len(e.packets(protocol.TypeAudioBoard2PC)) != 2410 {
		t.Fatalf("audio packets changed during wait")
	}

	// Third window (block 2800) -> success clears attention.
	feed(390) // total blocks = 2800 => trigger at window 4000..14000
	res = e.waitPackets(protocol.TypeASRResult, 3, 5*time.Second)
	r, err = protocol.DecodeASR(res[2].payload)
	if err != nil {
		t.Fatal(err)
	}
	if r.ResultSeq != 2 || r.Status != protocol.ASRStatusOK || r.Text != "恢复成功" || langString(r.Language) != "zh" {
		t.Fatalf("recovery result = %+v lang=%q", r, langString(r.Language))
	}
	if r.WindowStartMs != 4000 || r.WindowEndMs != 14000 {
		t.Fatalf("recovery window = %d..%d, want 4000..14000", r.WindowStartMs, r.WindowEndMs)
	}
	if got := e.pl.LEDs(); got != 0x05 {
		t.Fatalf("LEDs after ASR recovery = %04b, want 0101", got)
	}
	if got := len(e.packets(protocol.TypeAudioBoard2PC)); got != 2800 {
		t.Fatalf("tx audio packets = %d, want 2800", got)
	}
}

func decodeMonoBody(body []byte) []float64 {
	samples := make([]float64, len(body)/2)
	for i := range samples {
		samples[i] = float64(int16(binary.LittleEndian.Uint16(body[2*i : 2*i+2])))
	}
	return samples
}

func decodeInterleavedStereo(pcm []int16, channel int) []float64 {
	out := make([]float64, len(pcm)/2)
	for i := range out {
		out[i] = float64(pcm[2*i+channel])
	}
	return out
}

func TestASRVocalSourceTapAndPlaybackIndependence(t *testing.T) {
	srv, cap := newMockASR(t, func(n int, w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"status":0,"text":"ok","language":"zh"}`))
	})
	e := newEnv(t, func(o *Options) {
		o.ASR = newASRClient(t, srv.URL, "zh", 2*time.Second)
	})
	e.control(70, 1, protocol.CmdStart)
	// ASRVocalSource=1 while VocalEnabled=0: compute vocal STFT for ASR only.
	e.config(70, 2, protocol.Config{Version: 1, ASREnabled: true, ASRVocalSource: true})
	if ack := decodeAck(t, e.lastPacket(protocol.TypeAck)); ack.Status != 0 {
		t.Fatalf("config ack = %+v", ack)
	}
	// Signal: L = 0.4*1k + 0.4*5k, R = 0.4*1k (left-only 5k -> center mask kills it).
	makeBlock := func(startFrame int) []int16 {
		blk := make([]int16, audioBlockSamples)
		for i := range audioBlockFrames {
			f := float64(startFrame + i)
			center := 0.4 * math.Sin(2*math.Pi*1000*f/48000)
			side := 0.4 * math.Sin(2*math.Pi*5000*f/48000)
			blk[2*i] = int16((center + side) * 32767)
			blk[2*i+1] = int16(center * 32767)
		}
		return blk
	}
	seq := uint32(0)
	feed := func(blocks int) []int16 {
		e.resetCaptured()
		var out []int16
		for range blocks {
			e.audio(70, seq, makeBlock(int(seq)*audioBlockFrames))
			seq++
		}
		for _, o := range e.packets(protocol.TypeAudioBoard2PC) {
			pcm := decodePCM(o.payload)
			out = append(out, pcm...)
		}
		return out
	}

	// Phase 1: vocal source for ASR, playback vocal OFF. 10 s = 2000 blocks.
	outPCM := feed(2000)
	res := e.waitPackets(protocol.TypeASRResult, 1, 5*time.Second)
	if len(res) != 1 {
		t.Fatalf("result count = %d", len(res))
	}
	reqs := cap.snapshot()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d", len(reqs))
	}
	if reqs[0].query["channels"] != "1" || reqs[0].query["language"] != "zh" || reqs[0].query["window_ms"] != "10000" || reqs[0].query["start_ms"] != "0" || reqs[0].bodyLen != 480000*2 {
		t.Fatalf("vocal request query/body = %v len=%d", reqs[0].query, reqs[0].bodyLen)
	}
	body := decodeMonoBody(reqs[0].body)
	seg := body[len(body)-24000:] // last 0.5 s
	re, im := dsp.Goertzel(seg, 5000, 48000)
	sideAmp := math.Hypot(re, im)
	rawMonoSide := 0.2 * 32767
	if att := 20 * math.Log10(rawMonoSide/(sideAmp+1e-9)); att < 15 {
		t.Fatalf("ASR vocal tap side attenuation = %.1f dB < 15 dB (amp=%g)", att, sideAmp)
	}
	re, im = dsp.Goertzel(seg, 1000, 48000)
	centerAmp := math.Hypot(re, im)
	wantCenter := 0.4 * 32767
	if d := 20 * math.Log10(centerAmp/wantCenter); math.Abs(d) > 1 {
		t.Fatalf("ASR vocal tap center changed by %.2f dB (amp=%g)", d, centerAmp)
	}
	// Playback must remain stereo with side intact because VocalEnabled=false.
	outSegL := decodeInterleavedStereo(outPCM, 0)[len(outPCM)/2-24000:]
	outSegR := decodeInterleavedStereo(outPCM, 1)[len(outPCM)/2-24000:]
	re, im = dsp.Goertzel(outSegL, 5000, 48000)
	playSideL := math.Hypot(re, im)
	re, im = dsp.Goertzel(outSegR, 5000, 48000)
	playSideR := math.Hypot(re, im)
	wantPlaySide := 0.4 * 32767
	if d := 20 * math.Log10(playSideL/wantPlaySide); math.Abs(d) > 1 {
		t.Fatalf("playback L side changed by %.2f dB (amp=%g) - vocal leaked into playback", d, playSideL)
	}
	if playSideR > 0.02*wantPlaySide && playSideR > 500 {
		t.Fatalf("playback R side unexpectedly present: %g", playSideR)
	}
	outRes, err := protocol.DecodeASR(res[0].payload)
	if err != nil {
		t.Fatal(err)
	}
	if outRes.ResultSeq != 0 {
		t.Fatalf("phase1 result seq = %d", outRes.ResultSeq)
	}

	// Phase 2: enable playback vocal too; playback becomes mono vocal.
	e.resetCaptured()
	e.config(70, 3, protocol.Config{Version: 1, ASREnabled: true, ASRVocalSource: true, VocalEnabled: true})
	if ack := decodeAck(t, e.lastPacket(protocol.TypeAck)); ack.Status != 0 {
		t.Fatalf("vocal config ack = %+v", ack)
	}
	var outPCM2 []int16
	for range 2000 {
		e.audio(70, seq, makeBlock(int(seq)*audioBlockFrames))
		seq++
	}
	outPackets := e.packets(protocol.TypeAudioBoard2PC)
	if len(outPackets) != 2000 {
		t.Fatalf("phase2 audio packets = %d", len(outPackets))
	}
	for _, o := range outPackets {
		outPCM2 = append(outPCM2, decodePCM(o.payload)...)
	}
	res2 := e.waitPackets(protocol.TypeASRResult, 1, 5*time.Second)
	r2, err := protocol.DecodeASR(res2[0].payload)
	if err != nil {
		t.Fatal(err)
	}
	if r2.ResultSeq != 1 || r2.Status != protocol.ASRStatusOK {
		t.Fatalf("phase2 result = %+v", r2)
	}
	if r2.WindowStartMs != 10000 || r2.WindowEndMs != 20000 {
		t.Fatalf("phase2 window = %d..%d, want 10000..20000", r2.WindowStartMs, r2.WindowEndMs)
	}
	reqs = cap.snapshot()
	if len(reqs) != 2 {
		t.Fatalf("requests after phase2 = %d", len(reqs))
	}
	if reqs[1].query["channels"] != "1" || reqs[1].query["window_ms"] != "10000" || reqs[1].query["start_ms"] != "10000" || reqs[1].bodyLen != 480000*2 {
		t.Fatalf("phase2 request = %v len=%d", reqs[1].query, reqs[1].bodyLen)
	}
	body2 := decodeMonoBody(reqs[1].body)
	seg2 := body2[len(body2)-24000:]
	re, im = dsp.Goertzel(seg2, 5000, 48000)
	sideAmp2 := math.Hypot(re, im)
	if att := 20 * math.Log10(rawMonoSide/(sideAmp2+1e-9)); att < 15 {
		t.Fatalf("phase2 ASR vocal tap side attenuation = %.1f dB < 15 dB", att)
	}
	// Playback with VocalEnabled=true is mono with side attenuated.
	frames2 := len(outPCM2) / 2
	outL2 := decodeInterleavedStereo(outPCM2, 0)[frames2-24000:]
	outR2 := decodeInterleavedStereo(outPCM2, 1)[frames2-24000:]
	re, im = dsp.Goertzel(outL2, 5000, 48000)
	ampL2 := math.Hypot(re, im)
	re, im = dsp.Goertzel(outR2, 5000, 48000)
	ampR2 := math.Hypot(re, im)
	if att := 20 * math.Log10(wantPlaySide/(ampL2+1e-9)); att < 15 {
		t.Fatalf("phase2 playback L side attenuation = %.1f dB < 15 dB (amp=%g)", att, ampL2)
	}
	if math.Abs(ampL2-ampR2) > 0.02*wantPlaySide+50 {
		t.Fatalf("phase2 playback not mono: L=%g R=%g", ampL2, ampR2)
	}
}

func TestTruncateUTF8AndLanguage(t *testing.T) {
	long := strings.Repeat("你", 400) // 1200 bytes
	tr := truncateUTF8(long, protocol.ASRTextMax)
	if len(tr) > protocol.ASRTextMax {
		t.Fatalf("truncated length = %d", len(tr))
	}
	if !utf8.ValidString(tr) {
		t.Fatal("truncated text is not valid UTF-8")
	}
	if len(tr) != 999 || tr != strings.Repeat("你", 333) {
		t.Fatalf("truncated = len %d, want 999 (333 runes)", len(tr))
	}
	if got := truncateUTF8("abc", 1000); got != "abc" {
		t.Fatalf("short text changed: %q", got)
	}
	if got := truncateUTF8("a你好", 3); got != "a" {
		t.Fatalf("boundary truncate = %q, want %q", got, "a")
	}
	if got := truncateUTF8("a你好", 4); got != "a你" {
		t.Fatalf("boundary truncate = %q, want %q", got, "a你")
	}
	if got := truncateUTF8("ab\xffcd", 100); got != "abcd" {
		t.Fatalf("invalid UTF-8 not cleaned: %q", got)
	}

	cases := []struct {
		raw, configured, want string
	}{
		{"zh", "auto", "zh"},
		{"zh-CN", "auto", "zh"},
		{"ZH_CN", "auto", "zh"},
		{"chinese", "auto", "zh"},
		{"en", "auto", "en"},
		{"en-US", "auto", "en"},
		{"English", "auto", "en"},
		{"", "zh", "zh"},
		{"", "en", "en"},
		{"", "auto", "unknown"},
		{"fr", "auto", "unknown"},
	}
	for _, tc := range cases {
		if got := normalizeASRLanguage(tc.raw, tc.configured); got != tc.want {
			t.Errorf("normalize(%q,%q) = %q, want %q", tc.raw, tc.configured, got, tc.want)
		}
	}
	lb := languageBytes("zh")
	if langString(lb) != "zh" || lb[2] != 0 {
		t.Fatalf("languageBytes = %v", lb)
	}
	if lb2 := languageBytes("unknown"); langString(lb2) != "unknown" {
		t.Fatalf("unknown length = %d", len("unknown"))
	}
}

func TestASRDisabledGateNoRequests(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Write([]byte(`{"status":0,"text":"should not happen","language":"en"}`))
	}))
	defer srv.Close()
	e := newEnv(t, func(o *Options) {
		o.ASR = newASRClient(t, srv.URL, "auto", time.Second)
	})
	e.control(90, 1, protocol.CmdStart)
	// 10 s of audio: enough to trigger the first ASR window if it were enabled.
	for b := range 2000 {
		e.audio(90, uint32(b), make([]int16, audioBlockSamples))
	}
	// Trigger all periodic timers.
	for ts := uint32(200); ts <= 1000; ts += 200 {
		e.clock.Set(ts)
		e.srv.Tick(ts)
	}
	if atomic.LoadInt32(&calls) != 0 {
		t.Fatalf("ASR requests = %d while ASR disabled", calls)
	}
	if len(e.packets(protocol.TypeASRResult)) != 0 {
		t.Fatal("ASR_RESULT sent while ASR disabled")
	}
	st, err := protocol.DecodeStatus(e.lastPacket(protocol.TypeStatus).payload)
	if err != nil {
		t.Fatal(err)
	}
	if st.Flags&protocol.FlagASRReady == 0 {
		t.Fatalf("asr_ready should be set when URL configured: %08b", st.Flags)
	}
	if st.Flags&protocol.FlagASRActive != 0 {
		t.Fatalf("asr_active set while disabled: %08b", st.Flags)
	}
	if got := e.pl.LEDs(); got != 0x0001 {
		t.Fatalf("LEDs = %04b, want stream only 0001", got)
	}
}

func TestASRResultStatusMappingDirect(t *testing.T) {
	e := newEnv(t, func(o *Options) {
		o.ASR = newASRClient(t, "http://127.0.0.1:1", "auto", time.Second)
	})
	e.control(91, 1, protocol.CmdStart)
	e.config(91, 2, protocol.Config{Version: 1, ASREnabled: true})
	if ack := decodeAck(t, e.lastPacket(protocol.TypeAck)); ack.Status != 0 {
		t.Fatalf("config ack = %+v", ack)
	}
	e.resetCaptured()
	// Empty text -> status 2, language unknown fallback.
	e.srv.mu.Lock()
	e.srv.deliverASRResultLocked(0, 10000, asr.Response{Status: 0, Text: "", Language: "fr"}, nil)
	e.srv.mu.Unlock()
	r := decodeASR(t, e.lastPacket(protocol.TypeASRResult))
	if r.Status != protocol.ASRStatusEmpty || r.Text != "" || langString(r.Language) != "unknown" || r.ResultSeq != 0 || r.Flags&protocol.ASRFlagFinal == 0 {
		t.Fatalf("empty result = %+v lang=%q", r, langString(r.Language))
	}
	if got := e.pl.LEDs(); got != 0x05 {
		t.Fatalf("empty result should not set attention: LEDs = %04b", got)
	}
	// Service status non-zero with error message fallback -> status 1, ATTN.
	e.srv.mu.Lock()
	e.srv.deliverASRResultLocked(2000, 12000, asr.Response{Status: 2, Error: "bad audio", Language: "zh"}, nil)
	e.srv.mu.Unlock()
	r = decodeASR(t, e.lastPacket(protocol.TypeASRResult))
	if r.Status != protocol.ASRStatusError || r.Text != "bad audio" || langString(r.Language) != "zh" || r.ResultSeq != 1 {
		t.Fatalf("service error result = %+v", r)
	}
	if got := e.pl.LEDs(); got != 0x0D {
		t.Fatalf("service error LEDs = %04b, want 1101", got)
	}
	// Next success clears attention and normalizes language case.
	e.srv.mu.Lock()
	e.srv.deliverASRResultLocked(4000, 14000, asr.Response{Status: 0, Text: "hello", Language: "EN-US"}, nil)
	e.srv.mu.Unlock()
	r = decodeASR(t, e.lastPacket(protocol.TypeASRResult))
	if r.Status != protocol.ASRStatusOK || r.Text != "hello" || langString(r.Language) != "en" || r.ResultSeq != 2 {
		t.Fatalf("success result = %+v", r)
	}
	if got := e.pl.LEDs(); got != 0x05 {
		t.Fatalf("success recovery LEDs = %04b, want 0101", got)
	}
}

func decodeASR(t *testing.T, p decodedPacket) protocol.ASRResult {
	t.Helper()
	r, err := protocol.DecodeASR(p.payload)
	if err != nil {
		t.Fatalf("DecodeASR: %v", err)
	}
	return r
}

func TestASRResultLongChineseTruncatedEndToEnd(t *testing.T) {
	long := strings.Repeat("中", 400) // 1200 bytes, must truncate to 999 bytes
	srv, _ := newMockASR(t, func(n int, w http.ResponseWriter, r *http.Request) {
		b, _ := json.Marshal(map[string]any{"status": 0, "text": long, "language": "zh"})
		w.Write(b)
	})
	e := newEnv(t, func(o *Options) {
		o.ASR = newASRClient(t, srv.URL, "zh", 2*time.Second)
	})
	e.control(80, 1, protocol.CmdStart)
	e.config(80, 2, protocol.Config{Version: 1, ASREnabled: true})
	for b := range 2000 {
		e.audio(80, uint32(b), make([]int16, audioBlockSamples))
	}
	res := e.waitPackets(protocol.TypeASRResult, 1, 5*time.Second)
	r, err := protocol.DecodeASR(res[0].payload)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != protocol.ASRStatusOK {
		t.Fatalf("status = %d", r.Status)
	}
	if len(r.Text) != 999 || r.TextLen != 999 || !utf8.ValidString(r.Text) {
		t.Fatalf("text len = %d text_len=%d valid=%v", len(r.Text), r.TextLen, utf8.ValidString(r.Text))
	}
	if r.Text != strings.Repeat("中", 333) {
		t.Fatalf("truncated text mismatch")
	}
}
