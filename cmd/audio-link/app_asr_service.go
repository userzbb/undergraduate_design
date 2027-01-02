//go:build windows

package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// onASRServiceChange is invoked by the service manager (without its lock)
// whenever the process state transitions. It emits the "asr-service" Wails
// event and re-probes the shared ASR /health endpoint so availability in the
// UI follows the service state without faking readiness.
func (a *App) onASRServiceChange() {
	state := a.GetASRManagerState()
	a.mu.Lock()
	ctx := a.ctx
	a.mu.Unlock()
	if ctx != nil {
		wailsruntime.EventsEmit(ctx, "asr-service", state)
	}
	go a.refreshLocalASR(1500 * time.Millisecond)
}

// asrServiceStateLocked composes the manager snapshot with the persisted
// configuration (folder, suggestion, endpoints). App.mu must be held.
func (a *App) asrServiceStateLocked() ASRServiceState {
	var snap ASRServiceState
	if a.asrService != nil {
		snap = a.asrService.Snapshot()
	} else {
		snap = ASRServiceState{State: asrStateStopped, Message: "本机 ASR 服务未启动"}
	}
	snap.ASRDir = a.asrDir
	snap.Configured = a.asrConfigured
	snap.SuggestedDir = a.asrSuggested
	snap.Port = asrServicePort
	host := a.lanIP
	if host == "" {
		host = "127.0.0.1"
	}
	snap.LocalURL = fmt.Sprintf("http://127.0.0.1:%d", asrServicePort)
	snap.BoardURL = fmt.Sprintf("http://%s:%d", host, asrServicePort)
	if snap.LogTail == nil {
		snap.LogTail = []string{}
	}
	return snap
}

// asrServiceActiveLocked reports whether the ASR service process is starting
// or running. App.mu must be held.
func (a *App) asrServiceActiveLocked() bool {
	if a.asrService == nil {
		return false
	}
	st := a.asrService.Snapshot().State
	return st == asrStateStarting || st == asrStateReady
}

// GetASRManagerState reports the current PC-local ASR service manager state
// (stopped / starting / ready / error), configured folder, suggestion,
// board/local endpoints and recent log lines.
func (a *App) GetASRManagerState() ASRServiceState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.asrServiceStateLocked()
}

// StartLocalASR launches the PC-local ASR service using the saved asr_dir.
// The call returns once the process has been spawned; readiness is polled in
// the background (state starting → ready/error) and emitted as "asr-service".
func (a *App) StartLocalASR() error {
	a.mu.Lock()
	dir := a.asrDir
	suggested := a.asrSuggested
	mgr := a.asrService
	a.mu.Unlock()
	if mgr == nil {
		return errors.New("本机 ASR 服务管理器不可用")
	}
	if strings.TrimSpace(dir) == "" {
		if suggested != "" {
			return fmt.Errorf("未配置 ASR 项目文件夹：请先选择 asr 文件夹（或使用自动发现的候选路径：%s）", suggested)
		}
		return errors.New("未配置 ASR 项目文件夹：请先选择包含 pyproject.toml、uv.lock 与 server.py 的 asr 文件夹")
	}
	if err := validateASRDir(dir); err != nil {
		return err
	}
	if err := mgr.Start(dir, asrServicePort); err != nil {
		return err
	}
	a.mu.Lock()
	a.notice = "正在启动本机 ASR 服务…"
	a.mu.Unlock()
	return nil
}

// StopLocalASR stops the PC-local ASR service process tree and updates the
// ASR availability (a stopped service is no longer reported ready).
func (a *App) StopLocalASR() error {
	a.mu.Lock()
	mgr := a.asrService
	wasRunning := mgr != nil && a.asrServiceActiveLockedForStop()
	a.mu.Unlock()
	if mgr == nil {
		return nil
	}
	if err := mgr.Stop(); err != nil {
		return err
	}
	a.mu.Lock()
	a.notice = "本机 ASR 服务已停止"
	a.mu.Unlock()
	if wasRunning {
		a.refreshLocalASR(800 * time.Millisecond)
	}
	return nil
}

// asrServiceActiveLockedForStop is a small wrapper so StopLocalASR can report
// whether anything was running before stopping. App.mu must be held.
func (a *App) asrServiceActiveLockedForStop() bool {
	if a.asrService == nil {
		return false
	}
	st := a.asrService.Snapshot().State
	return st == asrStateStarting || st == asrStateReady
}

// PickASRFolder opens the native folder picker for the ASR project folder
// (the repository's asr/ directory). It returns "" when the user cancels;
// validation/persistence happens in SaveASRSettings.
func (a *App) PickASRFolder() (string, error) {
	a.mu.Lock()
	ctx := a.ctx
	defaultDir := a.asrDir
	if defaultDir == "" {
		defaultDir = a.asrSuggested
	}
	a.mu.Unlock()
	if ctx == nil {
		return "", errors.New("应用尚未完成启动")
	}
	path, err := wailsruntime.OpenDirectoryDialog(ctx, wailsruntime.OpenDialogOptions{
		Title:                "选择 ASR 项目文件夹（包含 pyproject.toml、uv.lock、server.py）",
		DefaultDirectory:     defaultDir,
		CanCreateDirectories: false,
	})
	if err != nil {
		return "", fmt.Errorf("打开文件夹对话框失败：%w", err)
	}
	return strings.TrimSpace(path), nil
}

// SaveASRSettings validates the ASR project folder (must contain
// pyproject.toml, uv.lock and server.py) and persists it in settings.json.
func (a *App) SaveASRSettings(asrDir string) error {
	dir := strings.TrimSpace(asrDir)
	if dir != "" {
		dir = filepath.Clean(dir)
	}
	if err := validateASRDir(dir); err != nil {
		return err
	}
	a.mu.Lock()
	if a.asrServiceActiveLocked() {
		a.mu.Unlock()
		return errors.New("请先停止本机 ASR 服务再修改 ASR 项目文件夹")
	}
	a.asrDir = dir
	a.asrConfigured = true
	a.notice = "ASR 项目文件夹已保存"
	a.scheduleSaveLocked()
	a.mu.Unlock()
	a.emitASRServiceState()
	return nil
}

// emitASRServiceState pushes the current manager/config state as an
// "asr-service" event for listeners that do not wait for the next audio-state
// snapshot.
func (a *App) emitASRServiceState() {
	state := a.GetASRManagerState()
	a.mu.Lock()
	ctx := a.ctx
	a.mu.Unlock()
	if ctx != nil {
		wailsruntime.EventsEmit(ctx, "asr-service", state)
	}
}
