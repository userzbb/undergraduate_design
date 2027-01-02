//go:build windows

package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/userzbb/undergraduate_design/internal/client"
	"github.com/userzbb/undergraduate_design/internal/config"
	"github.com/userzbb/undergraduate_design/internal/protocol"
)

func TestASRServiceStateDefaults(t *testing.T) {
	app := newTestApp(t)
	st := app.GetASRManagerState()
	if st.State != asrStateStopped || st.Configured || st.ASRDir != "" {
		t.Fatalf("default ASR service state = %+v", st)
	}
	if st.Port != asrServicePort || st.LocalURL != "http://127.0.0.1:8765" {
		t.Fatalf("endpoints = %+v", st)
	}
	if !strings.HasPrefix(st.BoardURL, "http://") || !strings.HasSuffix(st.BoardURL, ":8765") || strings.Contains(st.BoardURL, "0.0.0.0") {
		t.Fatalf("board URL = %q", st.BoardURL)
	}
	if st.SuggestedDir != "" && validateASRDir(st.SuggestedDir) != nil {
		t.Fatalf("suggested dir %q is not a valid ASR folder", st.SuggestedDir)
	}
	if st.LogTail == nil {
		t.Fatal("logTail must be a non-nil slice")
	}

	// The state is also part of the regular UI snapshot / JSON contract.
	raw, err := json.Marshal(app.GetState())
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	svc, ok := decoded["asrService"].(map[string]any)
	if !ok {
		t.Fatalf("asrService missing from UIState JSON: %s", raw)
	}
	for _, key := range []string{"state", "configured", "asrDir", "localUrl", "boardUrl", "port", "logTail"} {
		if _, exists := svc[key]; !exists {
			t.Fatalf("asrService JSON missing %q: %v", key, svc)
		}
	}
}

func TestSaveASRSettingsValidationAndPersistence(t *testing.T) {
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	app := newAppWithSettingsPath(settingsPath)
	t.Cleanup(func() {
		app.cancelPendingSave()
		_ = app.asrService.Stop()
	})

	if err := app.SaveASRSettings(""); err == nil || !strings.Contains(err.Error(), "未配置") {
		t.Fatalf("empty asrDir err = %v", err)
	}
	badDir := t.TempDir()
	if err := app.SaveASRSettings(badDir); err == nil || !strings.Contains(err.Error(), "缺少") {
		t.Fatalf("invalid asrDir err = %v", err)
	}
	if got := app.GetASRManagerState(); got.Configured || got.ASRDir != "" {
		t.Fatalf("state after rejected save = %+v", got)
	}

	valid := makeASRProjectDir(t)
	if err := app.SaveASRSettings(valid); err != nil {
		t.Fatalf("SaveASRSettings valid: %v", err)
	}
	st := app.GetASRManagerState()
	if !st.Configured || st.ASRDir != filepath.Clean(valid) {
		t.Fatalf("state after save = %+v", st)
	}
	if got := app.GetState().ASRService; !got.Configured || got.ASRDir != st.ASRDir {
		t.Fatalf("UIState ASRService = %+v", got)
	}

	// Persisted across restart via settings.json (temp path, nothing hardcoded).
	if err := app.flushSettings(); err != nil {
		t.Fatalf("flushSettings: %v", err)
	}
	raw, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	var onDisk map[string]any
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatalf("settings JSON: %v", err)
	}
	if onDisk["asrDir"] != filepath.Clean(valid) {
		t.Fatalf("settings.json asrDir = %v, want %v", onDisk["asrDir"], filepath.Clean(valid))
	}
	app2 := newAppWithSettingsPath(settingsPath)
	t.Cleanup(func() {
		app2.cancelPendingSave()
		_ = app2.asrService.Stop()
	})
	st2 := app2.GetASRManagerState()
	if !st2.Configured || st2.ASRDir != filepath.Clean(valid) {
		t.Fatalf("restored state = %+v", st2)
	}

	// A stale/invalid asrDir on disk is dropped on load (settings never block startup).
	writeFile(t, settingsPath, `{"version":1,"mode":"board","asrDir":"Z:\\no-such-asr-dir"}`)
	app3 := newAppWithSettingsPath(settingsPath)
	t.Cleanup(func() { _ = app3.asrService.Stop() })
	if st3 := app3.GetASRManagerState(); st3.Configured || st3.ASRDir != "" {
		t.Fatalf("invalid persisted asrDir was accepted: %+v", st3)
	}
}

func TestStartAndStopLocalASRServiceUpdatesAvailability(t *testing.T) {
	app := newTestApp(t)
	// Not configured yet: Start fails with a clear message.
	if err := app.StartLocalASR(); err == nil || !strings.Contains(err.Error(), "未配置 ASR 项目文件夹") {
		t.Fatalf("StartLocalASR unconfigured err = %v", err)
	}

	dir := makeASRProjectDir(t)
	if err := app.SaveASRSettings(dir); err != nil {
		t.Fatalf("SaveASRSettings: %v", err)
	}

	healthy := &atomic.Bool{}
	healthy.Store(true)
	srv := newTestHealthServer(t, healthy)
	// Swap in a fake process manager + point the health URL at the fake server.
	app.localASRURL = srv.URL
	app.localASR = LocalASRHealth{URL: srv.URL}
	app.asrService = newASRServiceManager(asrServiceOptions{
		buildCmd:     helperCmd(t, "run"),
		healthBase:   func() string { return srv.URL },
		pollInterval: 15 * time.Millisecond,
		readyTimeout: 3 * time.Second,
		probeTimeout: 600 * time.Millisecond,
		onChange:     app.onASRServiceChange,
	})

	if err := app.StartLocalASR(); err != nil {
		t.Fatalf("StartLocalASR: %v", err)
	}
	waitFor(t, "ASR service ready", 3*time.Second, func() bool {
		return app.GetASRManagerState().State == asrStateReady
	})
	waitFor(t, "ASR health ok after ready", 3*time.Second, func() bool {
		st := app.GetState()
		return st.LocalASR.Checked && st.LocalASR.OK
	})

	// The fake service disappears when it stops (like the real process).
	healthy.Store(false)
	if err := app.StopLocalASR(); err != nil {
		t.Fatalf("StopLocalASR: %v", err)
	}
	if st := app.GetASRManagerState(); st.State != asrStateStopped || st.PID != 0 {
		t.Fatalf("state after stop = %+v", st)
	}
	waitFor(t, "ASR health down after stop", 3*time.Second, func() bool {
		st := app.GetState()
		return st.LocalASR.Checked && !st.LocalASR.OK
	})
}

func TestLocalConfigWithASRUnavailableAppliesOtherSettings(t *testing.T) {
	app := newTestApp(t)
	if err := app.SetMode("local"); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	// Simulate a completed health probe that found no ASR service.
	app.mu.Lock()
	app.localASR = LocalASRHealth{URL: app.localASRURL, Checked: true, OK: false, Message: "无法连接（请确认本地 ASR 服务已启动）"}
	app.mu.Unlock()

	view := config.DefaultView()
	view.Preset = "custom"
	view.Vocal = true
	view.ASR = true
	view.ASRVocalSource = true
	view.Stages = []config.StageView{
		{Enabled: true, Type: int(protocol.StagePeakingEQ), FcHz: 1200, Q: 1.2, GainDB: 4.5},
	}
	if err := app.SetConfig(view); err != nil {
		t.Fatalf("SetConfig with ASR down must succeed: %v", err)
	}
	got := app.GetState().Config
	if got.ASR {
		t.Fatal("ASR should be forced off while the service is unavailable")
	}
	if !got.Vocal || len(got.Stages) != 1 || got.Stages[0].FcHz != 1200 || got.Preset != "custom" {
		t.Fatalf("non-ASR settings lost: %+v", got)
	}
	if st := app.GetASRManagerState(); st.State != asrStateStopped {
		t.Fatalf("service state = %q, want stopped", st.State)
	}
}

func TestSanitizeASRForSnapshot(t *testing.T) {
	base := protocol.DefaultConfig()
	base.VocalEnabled = true
	base.ASREnabled = true
	base.Stages = []protocol.Stage{{Enabled: true, Type: protocol.StageHighpass, FcHz: 100, Q: 0.707}}

	unavailable := client.State{HaveStatus: true, StatusFlags: client.StatusFlags{ASRReady: false}}
	cfg, forced := sanitizeASRForSnapshot(base, unavailable)
	if !forced || cfg.ASREnabled {
		t.Fatalf("forced=%v ASREnabled=%v, want forced off", forced, cfg.ASREnabled)
	}
	if !cfg.VocalEnabled || len(cfg.Stages) != 1 || cfg.Stages[0].FcHz != 100 {
		t.Fatalf("non-ASR fields changed: %+v", cfg)
	}

	ready := client.State{HaveStatus: true, StatusFlags: client.StatusFlags{ASRReady: true}}
	if cfg, forced = sanitizeASRForSnapshot(base, ready); forced || !cfg.ASREnabled {
		t.Fatalf("ready snapshot: forced=%v ASREnabled=%v, want kept", forced, cfg.ASREnabled)
	}

	unknown := client.State{HaveStatus: false}
	if _, forced = sanitizeASRForSnapshot(base, unknown); forced {
		t.Fatal("unknown status must not force ASR off")
	}
}

func TestResetSettingsBlockedWhileASRServiceRunning(t *testing.T) {
	app := newTestApp(t)
	dir := makeASRProjectDir(t)
	if err := app.SaveASRSettings(dir); err != nil {
		t.Fatalf("SaveASRSettings: %v", err)
	}
	healthy := &atomic.Bool{}
	healthy.Store(true)
	health := newTestHealthServer(t, healthy)
	app.asrService = newASRServiceManager(asrServiceOptions{
		buildCmd:     helperCmd(t, "run"),
		healthBase:   func() string { return health.URL },
		pollInterval: 15 * time.Millisecond,
		readyTimeout: 3 * time.Second,
		probeTimeout: 600 * time.Millisecond,
		onChange:     app.onASRServiceChange,
	})
	if err := app.StartLocalASR(); err != nil {
		t.Fatalf("StartLocalASR: %v", err)
	}
	waitFor(t, "ready", 3*time.Second, func() bool { return app.GetASRManagerState().State == asrStateReady })

	if err := app.ResetSettings(); err == nil || !strings.Contains(err.Error(), "ASR 服务") {
		t.Fatalf("ResetSettings while service running err = %v", err)
	}
	if err := app.SaveASRSettings(dir); err == nil || !strings.Contains(err.Error(), "停止本机 ASR 服务") {
		t.Fatalf("SaveASRSettings while service running err = %v", err)
	}
	if err := app.StopLocalASR(); err != nil {
		t.Fatalf("StopLocalASR: %v", err)
	}
	if err := app.ResetSettings(); err != nil {
		t.Fatalf("ResetSettings after stop: %v", err)
	}
	if st := app.GetASRManagerState(); st.Configured || st.ASRDir != "" {
		t.Fatalf("asrDir not reset: %+v", st)
	}
	if st := app.GetASRManagerState(); st.Model != defaultASRModel {
		t.Fatalf("ASR model not reset to default: %+v", st)
	}
}

func TestASRModelDefaultPersistenceAndValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	app := newAppWithSettingsPath(path)
	t.Cleanup(func() { app.cancelPendingSave(); _ = app.asrService.Stop() })
	if got := app.GetState().ASRModel; got != defaultASRModel {
		t.Fatalf("default asrModel = %q, want %q", got, defaultASRModel)
	}
	if got := app.GetASRManagerState().Model; got != defaultASRModel {
		t.Fatalf("default manager model = %q, want %q", got, defaultASRModel)
	}
	view := config.DefaultView()
	view.Vocal = true
	if err := app.SetConfig(view); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	if err := app.SetASRModel(" large-v3-turbo "); err != nil {
		t.Fatalf("SetASRModel: %v", err)
	}
	if got := app.GetState().ASRModel; got != "large-v3-turbo" {
		t.Fatalf("asrModel = %q", got)
	}
	if got := app.GetASRManagerState().Model; got != "large-v3-turbo" {
		t.Fatalf("manager model = %q", got)
	}
	if err := app.SetASRModel("huge-99"); err == nil || !strings.Contains(err.Error(), "不支持") {
		t.Fatalf("invalid model err = %v", err)
	}
	if err := app.flushSettings(); err != nil {
		t.Fatalf("flushSettings: %v", err)
	}
	restored := newAppWithSettingsPath(path)
	t.Cleanup(func() { restored.cancelPendingSave(); _ = restored.asrService.Stop() })
	if got := restored.GetState().ASRModel; got != "large-v3-turbo" {
		t.Fatalf("restored asrModel = %q, want large-v3-turbo", got)
	}
	// An unknown model in an old/corrupt file falls back to the default.
	bad := `{"version":1,"mode":"board","board":"192.168.7.2:9100","asrModel":"not-a-model"}`
	if err := os.WriteFile(path, []byte(bad), 0o644); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	fallback := newAppWithSettingsPath(path)
	t.Cleanup(func() { fallback.cancelPendingSave(); _ = fallback.asrService.Stop() })
	if got := fallback.GetState().ASRModel; got != defaultASRModel {
		t.Fatalf("fallback asrModel = %q, want %q", got, defaultASRModel)
	}
}

func TestSetASRModelRestartsWithManagedService(t *testing.T) {
	app := newTestApp(t)
	healthy := &atomic.Bool{}
	healthy.Store(true)
	health := newTestHealthServer(t, healthy)
	dir := makeASRProjectDir(t)
	if err := app.SaveASRSettings(dir); err != nil {
		t.Fatalf("SaveASRSettings: %v", err)
	}
	var mu sync.Mutex
	var models []string
	base := helperCmd(t, "run")
	app.asrService = newASRServiceManager(asrServiceOptions{
		buildCmd: func(d, model string) (*exec.Cmd, error) {
			mu.Lock()
			models = append(models, model)
			mu.Unlock()
			return base(d, model)
		},
		healthBase:   func() string { return health.URL },
		pollInterval: 15 * time.Millisecond,
		readyTimeout: 3 * time.Second,
		probeTimeout: 600 * time.Millisecond,
		onChange:     app.onASRServiceChange,
	})
	if err := app.StartLocalASR(); err != nil {
		t.Fatalf("StartLocalASR: %v", err)
	}
	waitFor(t, "service ready", 3*time.Second, func() bool { return app.GetASRManagerState().State == asrStateReady })

	if err := app.SetASRModel("small"); err != nil {
		t.Fatalf("SetASRModel while running: %v", err)
	}
	waitFor(t, "service ready again with the new model", 4*time.Second, func() bool {
		st := app.GetASRManagerState()
		return st.State == asrStateReady && st.Model == "small" && st.PID > 0
	})
	st := app.GetState()
	if st.ASRModel != "small" || st.ASRService.Model != "small" {
		t.Fatalf("state after restart = model %q / service %+v", st.ASRModel, st.ASRService)
	}

	// With the managed service stopped the model is only saved.
	if err := app.StopLocalASR(); err != nil {
		t.Fatalf("StopLocalASR: %v", err)
	}
	if err := app.SetASRModel("tiny"); err != nil {
		t.Fatalf("SetASRModel while stopped: %v", err)
	}
	if st := app.GetASRManagerState(); st.State != asrStateStopped || st.Model != "tiny" {
		t.Fatalf("stopped state after model change = %+v", st)
	}
	if err := app.StartLocalASR(); err != nil {
		t.Fatalf("StartLocalASR with tiny: %v", err)
	}
	waitFor(t, "third start ready", 3*time.Second, func() bool { return app.GetASRManagerState().State == asrStateReady })
	_ = app.StopLocalASR()

	mu.Lock()
	got := append([]string(nil), models...)
	mu.Unlock()
	if len(got) < 3 || got[0] != defaultASRModel || got[1] != "small" || got[len(got)-1] != "tiny" {
		t.Fatalf("models passed to command = %v, want large-v3 -> small -> ... -> tiny", got)
	}
}

func TestSetASRModelExternalServiceSavesWithHint(t *testing.T) {
	app := newTestApp(t)
	// An external ASR service answers /health while our manager is stopped.
	app.mu.Lock()
	app.localASR = LocalASRHealth{URL: app.localASRURL, OK: true, Checked: true, Message: "external"}
	app.mu.Unlock()

	if err := app.SetASRModel("medium"); err != nil {
		t.Fatalf("SetASRModel: %v", err)
	}
	st := app.GetASRManagerState()
	if st.State != asrStateStopped || st.PID != 0 {
		t.Fatalf("external service must not be started/restarted by a model change: %+v", st)
	}
	if st.Model != "medium" || app.GetState().ASRModel != "medium" {
		t.Fatalf("model not saved: %+v", st)
	}
	app.mu.Lock()
	notice := app.notice
	app.mu.Unlock()
	if !strings.Contains(notice, "外部") || !strings.Contains(notice, "--model medium") {
		t.Fatalf("notice = %q, want external restart hint mentioning --model medium", notice)
	}
}
