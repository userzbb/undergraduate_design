//go:build windows

package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAppLocalModeDefaultsAndSwitching(t *testing.T) {
	app := newTestApp(t)
	st := app.GetState()
	if st.Mode != modeBoard {
		t.Fatalf("default mode = %q, want board", st.Mode)
	}
	if st.LocalASRURL != defaultLocalASRURL {
		t.Fatalf("localAsrUrl = %q, want %q", st.LocalASRURL, defaultLocalASRURL)
	}
	if !strings.HasSuffix(st.LocalAddr, ":9101") || strings.HasPrefix(st.LocalAddr, "0.0.0.0") {
		t.Fatalf("localAddr = %q, want real local endpoint:9101", st.LocalAddr)
	}

	if err := app.SetMode("nope"); err == nil || !strings.Contains(err.Error(), "不支持") {
		t.Fatalf("SetMode(nope) err = %v", err)
	}
	if err := app.SetMode("local"); err != nil {
		t.Fatalf("SetMode(local): %v", err)
	}
	st = app.GetState()
	if st.Mode != modeLocal || st.Target != "local" || st.Phase != "idle" {
		t.Fatalf("local state mode=%q target=%q phase=%q", st.Mode, st.Target, st.Phase)
	}
	if st.LocalAddr != "" {
		t.Fatalf("local mode localAddr = %q, want empty", st.LocalAddr)
	}
	if st.BindAddr != "" {
		t.Fatalf("local mode bindAddr = %q, want empty", st.BindAddr)
	}

	// Config and language still work while idle in local mode.
	view := app.GetConfig()
	view.Vocal = true
	view.ASR = true
	view.ASRVocalSource = true
	if err := app.SetConfig(view); err != nil {
		t.Fatalf("SetConfig local idle: %v", err)
	}
	// ASR service not ready: vocal and vocal-fed-ASR flags still save, ASR
	// itself is forced off instead of blocking the config.
	got := app.GetConfig()
	if !got.Vocal || got.ASR || !got.ASRVocalSource {
		t.Fatalf("stored config with ASR down = %+v, want vocal+asrVocalSource kept, ASR off", got)
	}
	// Once the local ASR health is OK, ASR is saved normally.
	app.mu.Lock()
	app.localASR = LocalASRHealth{URL: app.localASRURL, Checked: true, OK: true}
	app.mu.Unlock()
	view.ASR = true
	if err := app.SetConfig(view); err != nil {
		t.Fatalf("SetConfig local idle with ASR ready: %v", err)
	}
	if got = app.GetConfig(); !got.Vocal || !got.ASR || !got.ASRVocalSource {
		t.Fatalf("stored config with ASR ready = %+v", got)
	}
	if err := app.SetASRLanguage("中文"); err != nil {
		t.Fatalf("SetASRLanguage local: %v", err)
	}
	if st := app.GetState(); st.ASRLanguage != "zh" {
		t.Fatalf("asrLanguage = %q", st.ASRLanguage)
	}

	// Playback controls fail cleanly when nothing is playing.
	if err := app.Pause(); err == nil {
		t.Fatal("Pause succeeded without playback")
	}
	if err := app.Resume(); err == nil {
		t.Fatal("Resume succeeded without playback")
	}
	if err := app.SetNoiseLearn(); err == nil || !strings.Contains(err.Error(), "开始播放") {
		t.Fatalf("SetNoiseLearn local idle err = %v", err)
	}
	if err := app.Stop(); err != nil {
		t.Fatalf("Stop local idle: %v", err)
	}

	if err := app.SetMode("board"); err != nil {
		t.Fatalf("SetMode(board): %v", err)
	}
	st = app.GetState()
	if st.Mode != modeBoard || st.Board != defaultBoardAddress || st.LocalAddr == "" {
		t.Fatalf("back to board state mode=%q board=%q localAddr=%q", st.Mode, st.Board, st.LocalAddr)
	}
}

func TestAppLocalASRURLValidation(t *testing.T) {
	app := newTestApp(t)
	for _, bad := range []string{"", "   ", "127.0.0.1:8765", "ftp://127.0.0.1:8765", "http://"} {
		if err := app.SetLocalASRURL(bad); err == nil {
			t.Fatalf("SetLocalASRURL(%q) accepted", bad)
		}
	}
	if err := app.SetLocalASRURL(" http://127.0.0.1:9999/ "); err != nil {
		t.Fatalf("SetLocalASRURL valid: %v", err)
	}
	if got := app.GetState().LocalASRURL; got != "http://127.0.0.1:9999" {
		t.Fatalf("localAsrUrl = %q, want normalized", got)
	}
}

func TestAppLocalASRHealthCheck(t *testing.T) {
	mode := "ok"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if mode == "ok" {
			_, _ = w.Write([]byte(`{"ok":true,"model":"whisper-small","device":"cpu"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":false,"error":"model missing"}`))
	}))
	defer srv.Close()

	app := newTestApp(t)
	if err := app.SetLocalASRURL(srv.URL); err != nil {
		t.Fatalf("SetLocalASRURL: %v", err)
	}
	if err := app.CheckLocalASR(); err != nil {
		t.Fatalf("CheckLocalASR ok: %v", err)
	}
	st := app.GetState()
	if !st.LocalASR.Checked || !st.LocalASR.OK || st.LocalASR.URL != srv.URL {
		t.Fatalf("health = %+v", st.LocalASR)
	}
	if !strings.Contains(st.LocalASR.Message, "whisper-small") {
		t.Fatalf("health message = %q", st.LocalASR.Message)
	}

	mode = "bad"
	if err := app.CheckLocalASR(); err == nil || !strings.Contains(err.Error(), "model missing") {
		t.Fatalf("CheckLocalASR bad err = %v", err)
	}
	st = app.GetState()
	if !st.LocalASR.Checked || st.LocalASR.OK {
		t.Fatalf("health after failure = %+v", st.LocalASR)
	}

	// A closed port reports Checked=true, OK=false with a readable message.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	deadURL := "http://" + ln.Addr().String()
	_ = ln.Close()
	if err := app.SetLocalASRURL(deadURL); err != nil {
		t.Fatalf("SetLocalASRURL dead: %v", err)
	}
	if err := app.CheckLocalASR(); err == nil || !strings.Contains(err.Error(), "本地 ASR 服务不可用") {
		t.Fatalf("CheckLocalASR dead err = %v", err)
	}
	st = app.GetState()
	if !st.LocalASR.Checked || st.LocalASR.OK || !strings.Contains(st.LocalASR.Message, "无法连接") {
		t.Fatalf("dead health = %+v", st.LocalASR)
	}
}

func TestUIStateIncludesModeFields(t *testing.T) {
	app := newTestApp(t)
	raw, err := json.Marshal(app.GetState())
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, key := range []string{"mode", "localAddr", "localAsrUrl", "localAsr"} {
		if _, ok := m[key]; !ok {
			t.Fatalf("UIState JSON missing %q", key)
		}
	}
	health, ok := m["localAsr"].(map[string]any)
	if !ok {
		t.Fatalf("localAsr = %T", m["localAsr"])
	}
	for _, key := range []string{"url", "ok", "checked", "message", "latencyMs"} {
		if _, ok := health[key]; !ok {
			t.Fatalf("localAsr JSON missing %q", key)
		}
	}
}

func TestResolveLocalAddrNeverUnspecified(t *testing.T) {
	for _, board := range []string{"192.168.7.2:9100", "127.0.0.1:9100", "board.invalid:9100"} {
		got := resolveLocalAddr(board, "0.0.0.0:9101")
		if !strings.HasSuffix(got, ":9101") {
			t.Fatalf("resolveLocalAddr(%q) = %q, want :9101 suffix", board, got)
		}
		if strings.HasPrefix(got, "0.0.0.0") {
			t.Fatalf("resolveLocalAddr(%q) = %q, still wildcard", board, got)
		}
		host, _, err := net.SplitHostPort(got)
		if err != nil || host == "" {
			t.Fatalf("resolveLocalAddr(%q) = %q, bad host", board, got)
		}
	}
}
