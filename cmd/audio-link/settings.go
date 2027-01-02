//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/userzbb/undergraduate_design/internal/asr"
	"github.com/userzbb/undergraduate_design/internal/config"
	"github.com/userzbb/undergraduate_design/internal/protocol"
)

const (
	settingsVersion    = 1
	settingsDebounce   = 300 * time.Millisecond
	settingsDirName    = "audio-link"
	settingsFileName   = "settings.json"
	settingsBackupName = "settings.json.bak"
	settingsMaxStages  = protocol.MaxStages
)

// Settings is the persisted application state. Only durable user choices live
// here: run mode, addresses, ASR language and the DSP/ASR configuration.
// Runtime state (playback phase, buffers, stats, LEDs, learned noise profile,
// subtitle history) is never written to disk.
type Settings struct {
	Version        int               `json:"version"`
	Mode           string            `json:"mode"`
	Board          string            `json:"board"`
	LocalASRURL    string            `json:"localAsrUrl"`
	ASRDir         string            `json:"asrDir,omitempty"`
	ASRModel       string            `json:"asrModel,omitempty"`
	ASRLanguage    string            `json:"asrLanguage"`
	Config         config.ConfigView `json:"config"`
	LastSourcePath string            `json:"lastSourcePath,omitempty"`
}

func defaultSettings() Settings {
	lang, _ := config.NormalizeASRLanguage("auto")
	return Settings{
		Version:     settingsVersion,
		Mode:        modeBoard,
		Board:       defaultBoardAddress,
		LocalASRURL: defaultLocalASRURL,
		ASRModel:    defaultASRModel,
		ASRLanguage: lang,
		Config:      config.DefaultView(),
	}
}

// defaultSettingsPath returns os.UserConfigDir()/audio-link/settings.json.
func defaultSettingsPath() string {
	dir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		return ""
	}
	return filepath.Join(dir, settingsDirName, settingsFileName)
}

func cloneSettings(s Settings) Settings {
	out := s
	out.Config = cloneConfigView(s.Config)
	return out
}

// normalizeSettings validates every field and migrates older layouts to the
// current version. Invalid values fall back to defaults instead of failing.
func normalizeSettings(in Settings) Settings {
	out := defaultSettings()
	if in.Version > settingsVersion {
		// Unknown future file: keep the defaults rather than guessing.
		return out
	}
	if mode, err := normalizeMode(in.Mode); err == nil {
		out.Mode = mode
	}
	if board := strings.TrimSpace(in.Board); board != "" && validateBoardAddress(board) == nil {
		out.Board = board
	}
	if url := strings.TrimRight(strings.TrimSpace(in.LocalASRURL), "/"); url != "" {
		if _, err := asr.NewClient(url, "auto", 0); err == nil {
			out.LocalASRURL = url
		}
	}
	if dir := strings.TrimSpace(in.ASRDir); dir != "" {
		cleaned := filepath.Clean(dir)
		if validateASRDir(cleaned) == nil {
			out.ASRDir = cleaned
		}
	}
	if model, err := normalizeASRModel(in.ASRModel); err == nil {
		out.ASRModel = model
	}
	if lang, err := config.NormalizeASRLanguage(in.ASRLanguage); err == nil {
		out.ASRLanguage = lang
	}
	out.Config = sanitizeConfigView(in.Config)
	out.LastSourcePath = strings.TrimSpace(in.LastSourcePath)
	out.Version = settingsVersion
	return out
}

// sanitizeConfigView clamps numeric ranges, drops unusable stages, limits the
// chain to 6 stages and verifies the result converts to a valid wire config.
func sanitizeConfigView(in config.ConfigView) config.ConfigView {
	out := cloneConfigView(in)
	if out.Stages == nil {
		out.Stages = []config.StageView{}
	}
	if _, ok := protocol.PresetByID(out.Preset); !ok {
		out.Preset = "custom"
		if len(out.Stages) == 0 && !out.Vocal && !out.Denoise && !out.ASR && !out.ASRVocalSource {
			out.Preset = "bypass"
		}
	}
	out.DenoiseStrength = clampInt(out.DenoiseStrength, 0, 100)

	stages := make([]config.StageView, 0, len(out.Stages))
	for _, st := range out.Stages {
		if len(stages) >= settingsMaxStages {
			break
		}
		if st.Type < int(protocol.StageLowpass) || st.Type > int(protocol.StageHighShelf) {
			continue
		}
		fc, okFc := sanitizeFloat(st.FcHz, 20, 20000)
		q, okQ := sanitizeFloat(st.Q, 0.1, 20)
		gain, okGain := sanitizeFloat(st.GainDB, -24, 24)
		if !okFc || !okQ || !okGain {
			continue
		}
		st.FcHz = fc
		st.Q = q
		st.GainDB = gain
		st.TypeName = stageTypeName(st.Type)
		stages = append(stages, st)
	}
	out.Stages = stages
	if _, err := out.ToProtocol(false); err != nil {
		// Should not happen after clamping, but never return an invalid view.
		return config.DefaultView()
	}
	return out
}

func sanitizeFloat(v, min, max float64) (float64, bool) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	if v < min {
		v = min
	}
	if v > max {
		v = max
	}
	return v, true
}

func clampInt(v, min, max int) int {
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

func stageTypeName(t int) string {
	switch protocol.StageType(t) {
	case protocol.StageLowpass:
		return "LP"
	case protocol.StageHighpass:
		return "HP"
	case protocol.StageBandpass:
		return "BP"
	case protocol.StagePeakingEQ:
		return "PEQ"
	case protocol.StageLowShelf:
		return "LOWSHELF"
	case protocol.StageHighShelf:
		return "HIGHSHELF"
	default:
		return ""
	}
}

// parseSettings decodes settings JSON. Any corrupt content yields defaults;
// missing versions are treated as version 0 and migrated by normalizeSettings.
func parseSettings(data []byte) (Settings, bool) {
	var s Settings
	if err := json.Unmarshal(data, &s); err != nil {
		return defaultSettings(), false
	}
	if s.Version < 0 || s.Version > settingsVersion {
		return defaultSettings(), false
	}
	return normalizeSettings(s), true
}

// loadSettings reads path. A missing file yields defaults. A corrupt file is
// moved aside to settings.json.bak and defaults are returned.
func loadSettings(path string) Settings {
	if path == "" {
		return defaultSettings()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return defaultSettings()
	}
	s, ok := parseSettings(data)
	if !ok {
		_ = os.Rename(path, filepath.Join(filepath.Dir(path), settingsBackupName))
		return defaultSettings()
	}
	return s
}

// writeSettings writes atomically: temp file in the same directory, then
// rename over the target.
func writeSettings(path string, s Settings) error {
	if path == "" {
		return errors.New("settings path is empty")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, "settings-*.json.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// currentSettingsLocked snapshots the persisted fields. App.mu must be held.
func (a *App) currentSettingsLocked() Settings {
	return Settings{
		Version:        settingsVersion,
		Mode:           a.mode,
		Board:          a.board,
		LocalASRURL:    a.localASRURL,
		ASRDir:         a.asrDir,
		ASRModel:       a.asrModel,
		ASRLanguage:    a.asrLanguage,
		Config:         cloneConfigView(a.cfg),
		LastSourcePath: a.lastSourcePath,
	}
}

// scheduleSaveLocked schedules a debounced settings write. App.mu must be held.
func (a *App) scheduleSaveLocked() {
	if a.settingsPath == "" {
		return
	}
	if a.saveTimer != nil {
		a.saveTimer.Stop()
	}
	a.saveTimer = time.AfterFunc(settingsDebounce, func() {
		a.mu.Lock()
		a.saveTimer = nil
		a.mu.Unlock()
		_ = a.saveSettings()
	})
}

func (a *App) cancelPendingSave() {
	a.mu.Lock()
	if a.saveTimer != nil {
		a.saveTimer.Stop()
		a.saveTimer = nil
	}
	a.mu.Unlock()
}

// saveSettings writes the current snapshot atomically.
func (a *App) saveSettings() error {
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	a.mu.Lock()
	path := a.settingsPath
	s := a.currentSettingsLocked()
	a.mu.Unlock()
	if path == "" {
		return nil
	}
	return writeSettings(path, s)
}

// flushSettings cancels a pending debounce and writes immediately.
func (a *App) flushSettings() error {
	a.cancelPendingSave()
	return a.saveSettings()
}

// newAppWithSettingsPath builds an App hydrated from the settings file at
// path. An empty path disables persistence (used by tests).
func newAppWithSettingsPath(path string) *App {
	s := defaultSettings()
	if path != "" {
		s = loadSettings(path)
	}
	lang := s.ASRLanguage
	if lang == "" {
		lang = "auto"
	}
	app := &App{
		board:          s.Board,
		localAddr:      resolveLocalAddr(s.Board, "0.0.0.0:9101"),
		lanIP:          lanIPv4(s.Board),
		mode:           s.Mode,
		localASRURL:    s.LocalASRURL,
		localASR:       LocalASRHealth{URL: s.LocalASRURL},
		asrDir:         s.ASRDir,
		asrConfigured:  s.ASRDir != "" && validateASRDir(s.ASRDir) == nil,
		asrSuggested:   suggestASRDir(),
		asrModel:       s.ASRModel,
		cfg:            cloneConfigView(s.Config),
		asrLanguage:    lang,
		lastSourcePath: s.LastSourcePath,
		settingsPath:   path,
	}
	app.asrService = newASRServiceManager(asrServiceOptions{onChange: app.onASRServiceChange})
	return app
}

// applySettingsLocked applies a normalized Settings to an idle App and
// persists the result. App.mu must be held and no session may be active.
func (a *App) applySettingsLocked(s Settings) {
	a.mode = s.Mode
	a.board = s.Board
	a.localAddr = resolveLocalAddr(s.Board, "0.0.0.0:9101")
	a.lanIP = lanIPv4(s.Board)
	a.localASRURL = s.LocalASRURL
	a.localASR = LocalASRHealth{URL: s.LocalASRURL}
	a.asrDir = s.ASRDir
	a.asrConfigured = s.ASRDir != "" && validateASRDir(s.ASRDir) == nil
	a.asrModel = s.ASRModel
	a.asrLanguage = s.ASRLanguage
	a.cfg = cloneConfigView(s.Config)
	a.lastSourcePath = s.LastSourcePath
	a.applyLocalASRLocked()
}

// ResetSettings restores all persisted settings to their defaults.
func (a *App) ResetSettings() error {
	a.mu.Lock()
	if a.local != nil && isActivePhase(a.local.Snapshot().Phase) {
		a.mu.Unlock()
		return errors.New("请先停止播放再恢复默认设置")
	}
	if a.eng != nil && isActivePhase(a.eng.Snapshot().Phase) {
		a.mu.Unlock()
		return errors.New("请先停止播放再恢复默认设置")
	}
	if a.asrServiceActiveLocked() {
		a.mu.Unlock()
		return errors.New("请先停止本机 ASR 服务再恢复默认设置")
	}
	if a.local != nil {
		a.local.Stop()
		a.local = nil
	}
	if a.eng != nil {
		old := a.eng
		a.eng = nil
		a.clientTarget = ""
		_ = old.Close()
	}
	if a.player != nil {
		_ = a.player.Stop()
	}
	a.playerStopped = false
	a.applySettingsLocked(defaultSettings())
	a.notice = "已恢复默认设置"
	a.mu.Unlock()
	_ = a.flushSettings()
	go a.refreshLocalASR(1500 * time.Millisecond)
	return nil
}
