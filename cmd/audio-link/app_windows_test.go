//go:build windows

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/userzbb/undergraduate_design/internal/config"
	"github.com/userzbb/undergraduate_design/internal/protocol"
)

func TestGetStateJSONShapeAndDefaults(t *testing.T) {
	app := newTestApp(t)
	st := app.GetState()
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatalf("marshal UIState: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal UIState: %v", err)
	}
	for _, key := range []string{
		"board", "asrLanguage", "source", "config", "notice",
		"phase", "statusFlags", "levels", "asr", "haveASR", "asrHistory",
		"configSeq", "lastAck", "estimatedLatencyMs", "rxMissing", "underruns",
	} {
		if _, ok := m[key]; !ok {
			t.Fatalf("UIState JSON missing %q; keys=%v", key, keysOf(m))
		}
	}
	if m["board"] != defaultBoardAddress {
		t.Fatalf("board = %v", m["board"])
	}
	if m["asrLanguage"] != "auto" {
		t.Fatalf("asrLanguage = %v", m["asrLanguage"])
	}
	cfgMap, ok := m["config"].(map[string]any)
	if !ok {
		t.Fatalf("config = %T", m["config"])
	}
	for _, key := range []string{"preset", "vocal", "denoise", "denoiseStrength", "asr", "asrVocalSource", "hwAccel", "stages"} {
		if _, ok := cfgMap[key]; !ok {
			t.Fatalf("config JSON missing %q", key)
		}
	}
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestAppLanguageAndConfigWithoutStream(t *testing.T) {
	app := newTestApp(t)

	if err := app.SetASRLanguage("中文"); err != nil {
		t.Fatalf("SetASRLanguage 中文: %v", err)
	}
	if got := app.GetState().ASRLanguage; got != "zh" {
		t.Fatalf("language = %q, want zh", got)
	}
	if err := app.SetASRLanguage("English"); err != nil {
		t.Fatalf("SetASRLanguage English: %v", err)
	}
	if got := app.GetState().ASRLanguage; got != "en" {
		t.Fatalf("language = %q, want en", got)
	}
	if err := app.SetASRLanguage("auto"); err != nil {
		t.Fatalf("SetASRLanguage auto: %v", err)
	}
	if err := app.SetASRLanguage("fr"); err == nil || !strings.Contains(err.Error(), "不支持") {
		t.Fatalf("invalid language err = %v", err)
	}

	// Board address validation.
	if err := app.SetBoardAddress("192.168.7.50:9100"); err != nil {
		t.Fatalf("SetBoardAddress: %v", err)
	}
	if got := app.GetState().Board; got != "192.168.7.50:9100" {
		t.Fatalf("board = %q", got)
	}
	if err := app.SetBoardAddress("bad-address"); err == nil {
		t.Fatal("bad board address accepted")
	}

	// Config saved while idle; ASR + vocal-source independent from vocal.
	view := app.GetConfig()
	view.Vocal = false
	view.ASR = true
	view.ASRVocalSource = true
	view.Stages = []config.StageView{{Enabled: true, Type: 0, FcHz: 1000, Q: 0.707, GainDB: 0}}
	if err := app.SetConfig(view); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	got := app.GetConfig()
	if !got.ASR || !got.ASRVocalSource || got.Vocal || len(got.Stages) != 1 {
		t.Fatalf("stored config = %+v", got)
	}
	protoCfg, err := got.ToProtocol(false)
	if err != nil {
		t.Fatalf("ToProtocol: %v", err)
	}
	if protoCfg.Flags() != protocol.FlagASR|protocol.FlagASRVocalSource {
		t.Fatalf("flags = 0x%02x", protoCfg.Flags())
	}

	if err := app.SetPreset("lowpass_1k"); err != nil {
		t.Fatalf("SetPreset: %v", err)
	}
	got = app.GetConfig()
	if got.Preset != "lowpass_1k" || len(got.Stages) != 1 || got.Stages[0].FcHz != 1000 {
		t.Fatalf("preset config = %+v", got)
	}
	if err := app.SetPreset("nope"); err == nil {
		t.Fatal("unknown preset accepted")
	}

	// HW accel preference saves with the config and maps to CONFIG bit4.
	view = app.GetConfig()
	view.HWAccel = true
	if err := app.SetConfig(view); err != nil {
		t.Fatalf("SetConfig hwAccel: %v", err)
	}
	got = app.GetConfig()
	if !got.HWAccel {
		t.Fatalf("stored hwAccel = %+v", got)
	}
	protoCfg, err = got.ToProtocol(false)
	if err != nil {
		t.Fatalf("ToProtocol hwAccel: %v", err)
	}
	if protoCfg.Flags()&protocol.FlagHWAccel == 0 || !protoCfg.HWAccel {
		t.Fatalf("flags = 0x%02x hw=%v", protoCfg.Flags(), protoCfg.HWAccel)
	}
}
