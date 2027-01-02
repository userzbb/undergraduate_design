//go:build windows

package main

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/userzbb/undergraduate_design/internal/config"
)

func newTestApp(t *testing.T) *App {
	t.Helper()
	app := newAppWithSettingsPath(filepath.Join(t.TempDir(), "settings.json"))
	t.Cleanup(func() {
		app.cancelPendingSave()
		if app.asrService != nil {
			_ = app.asrService.Stop()
		}
	})
	return app
}

func writeTestWAV(t *testing.T, path string) {
	t.Helper()
	const rate = 8000
	const samples = 800 // 0.1 s mono 16-bit PCM
	dataSize := samples * 2
	buf := make([]byte, 44+dataSize)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataSize))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], 1)
	binary.LittleEndian.PutUint32(buf[24:28], rate)
	binary.LittleEndian.PutUint32(buf[28:32], rate*2)
	binary.LittleEndian.PutUint16(buf[32:34], 2)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataSize))
	for i := 0; i < samples; i++ {
		v := int16(12000)
		if i%2 == 0 {
			v = -12000
		}
		binary.LittleEndian.PutUint16(buf[44+2*i:], uint16(v))
	}
	if err := os.WriteFile(path, buf, 0o644); err != nil {
		t.Fatalf("write wav: %v", err)
	}
}

func TestSettingsRoundTripAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "settings.json")
	app := newAppWithSettingsPath(path)
	t.Cleanup(app.cancelPendingSave)

	if err := app.SetMode("local"); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	if err := app.SetLocalASRURL("http://127.0.0.1:9999"); err != nil {
		t.Fatalf("SetLocalASRURL: %v", err)
	}
	if err := app.SetASRLanguage("en"); err != nil {
		t.Fatalf("SetASRLanguage: %v", err)
	}
	if err := app.SetBoardAddress("192.168.7.50:9100"); err != nil {
		t.Fatalf("SetBoardAddress: %v", err)
	}
	view := app.GetConfig()
	view.Preset = "custom"
	view.Vocal = true
	view.Denoise = true
	view.DenoiseStrength = 55
	view.ASR = true
	view.ASRVocalSource = true
	view.Stages = []config.StageView{
		{Enabled: true, Type: 1, FcHz: 120, Q: 0.707, GainDB: 0},
		{Enabled: true, Type: 3, FcHz: 2500, Q: 1.4, GainDB: 4.5},
	}
	// Local mode keeps ASR only when the shared ASR service health is OK.
	app.mu.Lock()
	app.localASR = LocalASRHealth{URL: app.localASRURL, Checked: true, OK: true}
	app.mu.Unlock()
	if err := app.SetConfig(view); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	if err := app.flushSettings(); err != nil {
		t.Fatalf("flushSettings: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	var onDisk Settings
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatalf("settings JSON: %v", err)
	}
	if onDisk.Version != settingsVersion || onDisk.Mode != "local" || onDisk.Board != "192.168.7.50:9100" {
		t.Fatalf("settings on disk = %+v", onDisk)
	}

	restored := newAppWithSettingsPath(path)
	t.Cleanup(restored.cancelPendingSave)
	st := restored.GetState()
	if st.Mode != "local" || st.Board != "192.168.7.50:9100" || st.LocalASRURL != "http://127.0.0.1:9999" || st.ASRLanguage != "en" {
		t.Fatalf("restored state mode=%q board=%q url=%q lang=%q", st.Mode, st.Board, st.LocalASRURL, st.ASRLanguage)
	}
	cfg := st.Config
	if cfg.Preset != "custom" || !cfg.Vocal || !cfg.Denoise || cfg.DenoiseStrength != 55 || !cfg.ASR || !cfg.ASRVocalSource {
		t.Fatalf("restored config flags = %+v", cfg)
	}
	if len(cfg.Stages) != 2 || cfg.Stages[0].Type != 1 || cfg.Stages[0].FcHz != 120 || cfg.Stages[1].FcHz != 2500 || cfg.Stages[1].GainDB != 4.5 {
		t.Fatalf("restored stages = %+v", cfg.Stages)
	}
	if st.Phase != "idle" {
		t.Fatalf("restored phase = %q, playback must not auto-start", st.Phase)
	}
}

func TestSettingsDebouncedSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	app := newAppWithSettingsPath(path)
	t.Cleanup(app.cancelPendingSave)
	if err := app.SetBoardAddress("192.168.7.51:9100"); err != nil {
		t.Fatalf("SetBoardAddress: %v", err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("settings written immediately; expected debounce")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		data, err := os.ReadFile(path)
		if err == nil {
			var s Settings
			if jerr := json.Unmarshal(data, &s); jerr != nil {
				t.Fatalf("settings JSON: %v", jerr)
			}
			if s.Board != "192.168.7.51:9100" {
				t.Fatalf("saved board = %q", s.Board)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("debounced save did not happen")
		}
		time.Sleep(20 * time.Millisecond)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".tmp" {
			t.Fatalf("leftover temp file: %s", e.Name())
		}
	}
}

func TestSettingsCorruptFileBacksUpAndFallsBack(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte("{ this is not json"), 0o644); err != nil {
		t.Fatalf("write corrupt: %v", err)
	}
	app := newAppWithSettingsPath(path)
	t.Cleanup(app.cancelPendingSave)
	st := app.GetState()
	if st.Mode != modeBoard || st.Board != defaultBoardAddress || st.LocalASRURL != defaultLocalASRURL || st.ASRLanguage != "auto" {
		t.Fatalf("corrupt fallback state = mode %q board %q url %q lang %q", st.Mode, st.Board, st.LocalASRURL, st.ASRLanguage)
	}
	if _, err := os.Stat(filepath.Join(dir, settingsBackupName)); err != nil {
		t.Fatalf("corrupt file was not backed up: %v", err)
	}
	if err := app.SetBoardAddress("192.168.7.52:9100"); err != nil {
		t.Fatalf("SetBoardAddress: %v", err)
	}
	if err := app.flushSettings(); err != nil {
		t.Fatalf("flushSettings: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("settings not repaired: %v", err)
	}
	if _, ok := parseSettings(raw); !ok {
		t.Fatalf("repaired settings unreadable: %s", raw)
	}
}

func TestSettingsMigrationFromVersionZero(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	old := map[string]any{
		"version":     0,
		"mode":        "local",
		"board":       "192.168.7.60:9100",
		"asrLanguage": "中文",
		"config": map[string]any{
			"preset":          "telephone",
			"denoiseStrength": 40,
			"stages": []map[string]any{
				{"enabled": true, "type": 1, "fcHz": 300, "q": 0.707, "gainDb": 0},
				{"enabled": true, "type": 0, "fcHz": 3400, "q": 0.707, "gainDb": 0},
			},
		},
	}
	raw, _ := json.Marshal(old)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatalf("write old: %v", err)
	}
	app := newAppWithSettingsPath(path)
	t.Cleanup(app.cancelPendingSave)
	st := app.GetState()
	if st.Mode != "local" || st.Board != "192.168.7.60:9100" || st.ASRLanguage != "zh" {
		t.Fatalf("migrated state mode=%q board=%q lang=%q", st.Mode, st.Board, st.ASRLanguage)
	}
	if st.Config.Preset != "telephone" || len(st.Config.Stages) != 2 || st.Config.DenoiseStrength != 40 {
		t.Fatalf("migrated config = %+v", st.Config)
	}
	if st.LocalASRURL != defaultLocalASRURL {
		t.Fatalf("missing url should default, got %q", st.LocalASRURL)
	}
	if err := app.flushSettings(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	saved := loadSettings(path)
	if saved.Version != settingsVersion {
		t.Fatalf("migrated version on disk = %d", saved.Version)
	}
}

func TestSettingsFutureVersionFallsBackToDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	raw, _ := json.Marshal(map[string]any{"version": settingsVersion + 5, "mode": "local", "board": "192.168.7.70:9100"})
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatalf("write future: %v", err)
	}
	app := newAppWithSettingsPath(path)
	t.Cleanup(app.cancelPendingSave)
	st := app.GetState()
	if st.Mode != modeBoard || st.Board != defaultBoardAddress {
		t.Fatalf("future version not defaulted: mode=%q board=%q", st.Mode, st.Board)
	}
}

func TestSettingsSanitizesInvalidValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	bad := map[string]any{
		"version":         1,
		"mode":            "turbo",
		"board":           "not-an-address",
		"localAsrUrl":     "ftp://127.0.0.1:8765",
		"asrLanguage":     "fr",
		"denoiseStrength": 250,
		"config": map[string]any{
			"preset":          "does-not-exist",
			"denoise":         true,
			"denoiseStrength": 250,
			"stages": []map[string]any{
				{"enabled": true, "type": 9, "fcHz": 1000, "q": 1, "gainDb": 0},
				{"enabled": true, "type": 3, "fcHz": 999999, "q": 0.0001, "gainDb": -999},
				{"enabled": true, "type": 0, "fcHz": 500, "q": 1, "gainDb": 0},
				{"enabled": true, "type": 0, "fcHz": 600, "q": 1, "gainDb": 0},
				{"enabled": true, "type": 0, "fcHz": 700, "q": 1, "gainDb": 0},
				{"enabled": true, "type": 0, "fcHz": 800, "q": 1, "gainDb": 0},
				{"enabled": true, "type": 0, "fcHz": 900, "q": 1, "gainDb": 0},
				{"enabled": true, "type": 0, "fcHz": 1000, "q": 1, "gainDb": 0},
			},
		},
	}
	raw, _ := json.Marshal(bad)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatalf("write bad: %v", err)
	}
	app := newAppWithSettingsPath(path)
	t.Cleanup(app.cancelPendingSave)
	st := app.GetState()
	if st.Mode != modeBoard || st.Board != defaultBoardAddress || st.LocalASRURL != defaultLocalASRURL || st.ASRLanguage != "auto" {
		t.Fatalf("invalid scalars not defaulted: mode=%q board=%q url=%q lang=%q", st.Mode, st.Board, st.LocalASRURL, st.ASRLanguage)
	}
	cfg := st.Config
	if cfg.Preset != "custom" {
		t.Fatalf("unknown preset -> %q, want custom", cfg.Preset)
	}
	if cfg.DenoiseStrength != 100 {
		t.Fatalf("denoise strength = %d, want clamped 100", cfg.DenoiseStrength)
	}
	if len(cfg.Stages) != settingsMaxStages {
		t.Fatalf("stages len = %d, want capped %d", len(cfg.Stages), settingsMaxStages)
	}
	first := cfg.Stages[0]
	if first.Type != 3 || first.FcHz != 20000 || first.Q != 0.1 || first.GainDB != -24 {
		t.Fatalf("clamped stage = %+v", first)
	}
	if _, err := cfg.ToProtocol(false); err != nil {
		t.Fatalf("sanitized config invalid: %v", err)
	}
	if cfg.Stages[0].TypeName == "" {
		t.Fatal("sanitized stage missing TypeName")
	}
}

func TestResetSettingsRestoresDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	app := newAppWithSettingsPath(path)
	t.Cleanup(app.cancelPendingSave)
	if err := app.SetMode("local"); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	if err := app.SetBoardAddress("192.168.7.80:9100"); err != nil {
		t.Fatalf("SetBoardAddress: %v", err)
	}
	view := app.GetConfig()
	view.Preset = "bass_boost"
	view.Vocal = true
	if err := app.SetPreset("bass_boost"); err != nil {
		t.Fatalf("SetPreset: %v", err)
	}
	if err := app.SetConfig(view); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	if err := app.ResetSettings(); err != nil {
		t.Fatalf("ResetSettings: %v", err)
	}
	st := app.GetState()
	if st.Mode != modeBoard || st.Board != defaultBoardAddress || st.LocalASRURL != defaultLocalASRURL || st.ASRLanguage != "auto" {
		t.Fatalf("after reset state mode=%q board=%q url=%q lang=%q", st.Mode, st.Board, st.LocalASRURL, st.ASRLanguage)
	}
	if st.Config.Preset != "bypass" || st.Config.Vocal || len(st.Config.Stages) != 0 {
		t.Fatalf("after reset config = %+v", st.Config)
	}
	saved := loadSettings(path)
	if saved.Mode != modeBoard || saved.Board != defaultBoardAddress || saved.Config.Preset != "bypass" {
		t.Fatalf("reset not persisted: %+v", saved)
	}
}

func TestRestoreLastSourceDecodesWithoutPlayback(t *testing.T) {
	dir := t.TempDir()
	wav := filepath.Join(dir, "tone.wav")
	writeTestWAV(t, wav)
	settingsPath := filepath.Join(dir, "settings.json")
	s := defaultSettings()
	s.LastSourcePath = wav
	if err := writeSettings(settingsPath, s); err != nil {
		t.Fatalf("writeSettings: %v", err)
	}
	app := newAppWithSettingsPath(settingsPath)
	t.Cleanup(app.cancelPendingSave)
	app.restoreLastSource()
	st := app.GetState()
	if !st.Source.Selected || st.Source.Name != "tone.wav" || st.Source.Blocks == 0 {
		t.Fatalf("source not restored: %+v", st.Source)
	}
	if st.Phase != "idle" {
		t.Fatalf("restore started playback: phase=%q", st.Phase)
	}

	// A vanished file clears the stored path instead of failing.
	missing := defaultSettings()
	missing.LastSourcePath = filepath.Join(dir, "gone.wav")
	missingPath := filepath.Join(dir, "missing.json")
	if err := writeSettings(missingPath, missing); err != nil {
		t.Fatalf("writeSettings missing: %v", err)
	}
	app2 := newAppWithSettingsPath(missingPath)
	t.Cleanup(app2.cancelPendingSave)
	app2.restoreLastSource()
	if app2.GetState().Source.Selected {
		t.Fatal("missing source should stay unselected")
	}
	if app2.lastSourcePath != "" {
		t.Fatalf("missing path not cleared: %q", app2.lastSourcePath)
	}
}

func TestLoadSettingsMissingFileReturnsDefaults(t *testing.T) {
	s := loadSettings(filepath.Join(t.TempDir(), "nope", "settings.json"))
	if s.Mode != modeBoard || s.Board != defaultBoardAddress || s.Config.Preset != "bypass" || s.Version != settingsVersion {
		t.Fatalf("missing file settings = %+v", s)
	}
	if got := normalizeSettings(Settings{}); got.Mode != modeBoard || got.Board != defaultBoardAddress || got.LocalASRURL != defaultLocalASRURL || got.ASRLanguage != "auto" {
		t.Fatalf("zero settings normalized = %+v", got)
	}
}
