//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/userzbb/undergraduate_design/internal/audio"
	"github.com/userzbb/undergraduate_design/internal/client"
	"github.com/userzbb/undergraduate_design/internal/config"
	"github.com/userzbb/undergraduate_design/internal/local"
	"github.com/userzbb/undergraduate_design/internal/protocol"
)

const defaultBoardAddress = "192.168.7.2:9100"

// SourceInfo describes the currently selected input file.
type SourceInfo struct {
	Selected    bool    `json:"selected"`
	Path        string  `json:"path"`
	Name        string  `json:"name"`
	Format      string  `json:"format"`
	Decoder     string  `json:"decoder"`
	SampleRate  int     `json:"sampleRate"`
	Channels    int     `json:"channels"`
	Frames      int     `json:"frames"`
	DurationMs  float64 `json:"durationMs"`
	Blocks      int     `json:"blocks"`
	Mono        bool    `json:"mono"`
	MonoWarning string  `json:"monoWarning"`
}

// UIState is the payload emitted to the frontend as "audio-state".
type UIState struct {
	client.State
	Board        string            `json:"board"`
	Mode         string            `json:"mode"`
	LocalAddr    string            `json:"localAddr"`
	LocalASRURL  string            `json:"localAsrUrl"`
	LocalASR     LocalASRHealth    `json:"localAsr"`
	ASRService   ASRServiceState   `json:"asrService"`
	ASRModel     string            `json:"asrModel"`
	ASRLanguage  string            `json:"asrLanguage"`
	Source       SourceInfo        `json:"source"`
	Config       config.ConfigView `json:"config"`
	Notice       string            `json:"notice"`
	PlayerActive bool              `json:"playerActive"`
	PlayerStats  audio.PlayerStats `json:"playerStats"`
}

// App is the Wails-bound backend for audio-link.exe.
type App struct {
	ctx context.Context

	mu             sync.Mutex
	eng            *client.Client
	clientTarget   string
	player         *audio.Player
	board          string
	localAddr      string
	mode           string
	local          *local.Engine
	localASRURL    string
	localASR       LocalASRHealth
	healthBusy     bool
	asrService     *asrServiceManager
	asrDir         string
	asrConfigured  bool
	asrSuggested   string
	asrModel       string
	lanIP          string
	cfg            config.ConfigView
	asrLanguage    string
	lastSourcePath string
	settingsPath   string
	saveTimer      *time.Timer
	saveMu         sync.Mutex
	source         SourceInfo
	blocks         [][]byte
	notice         string
	playerStopped  bool
}

// NewApp creates the application backend restored from the user's saved
// settings (os.UserConfigDir()/audio-link/settings.json).
func NewApp() *App {
	return newAppWithSettingsPath(defaultSettingsPath())
}

func (a *App) startup(ctx context.Context) {
	a.mu.Lock()
	a.ctx = ctx
	a.mu.Unlock()
	go a.emitLoop(ctx)
	go a.refreshLocalASR(1500 * time.Millisecond)
	go a.restoreLastSource()
}

// restoreLastSource reloads the audio file chosen in the previous run. It
// only decodes the file; playback never starts by itself.
func (a *App) restoreLastSource() {
	a.mu.Lock()
	path := a.lastSourcePath
	alreadyLoaded := len(a.blocks) > 0
	a.mu.Unlock()
	if path == "" || alreadyLoaded {
		return
	}
	if _, err := os.Stat(path); err != nil {
		a.mu.Lock()
		if a.lastSourcePath == path {
			a.lastSourcePath = ""
			a.scheduleSaveLocked()
		}
		a.mu.Unlock()
		return
	}
	if _, err := a.loadSource(path); err != nil {
		a.mu.Lock()
		a.notice = "未能恢复上次选择的音频文件：" + err.Error()
		a.mu.Unlock()
	}
}

func (a *App) shutdown(ctx context.Context) {
	// Stop the managed PC-local ASR service (whole process tree) on exit.
	if a.asrService != nil {
		_ = a.asrService.Stop()
	}
	_ = a.flushSettings()
	a.mu.Lock()
	c := a.eng
	a.eng = nil
	a.clientTarget = ""
	loc := a.local
	a.local = nil
	p := a.player
	a.player = nil
	a.mu.Unlock()
	if c != nil {
		_ = c.Close()
	}
	if loc != nil {
		loc.Stop()
	}
	if p != nil {
		_ = p.Close()
	}
}

// emitLoop pushes audio-state snapshots to the frontend at ~20 Hz.
func (a *App) emitLoop(ctx context.Context) {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	ticks := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			ticks++
			if ticks%100 == 0 { // every 5 s: re-check the shared local ASR service
				go a.maybeRefreshLocalASR()
			}
			a.syncPlayerOnPhase()
			wailsruntime.EventsEmit(ctx, "audio-state", a.GetState())
		}
	}
}

func (a *App) syncPlayerOnPhase() {
	a.mu.Lock()
	mode := a.mode
	c := a.eng
	pl := a.player
	stopped := a.playerStopped
	a.mu.Unlock()
	if mode != modeBoard || c == nil || pl == nil || stopped {
		return
	}
	if c.Snapshot().Phase == client.PhaseDisconnected {
		_ = pl.Stop()
		a.mu.Lock()
		a.playerStopped = true
		a.mu.Unlock()
	}
}

// SelectFile opens a file dialog and decodes the chosen audio file.
func (a *App) SelectFile() (SourceInfo, error) {
	a.mu.Lock()
	ctx := a.ctx
	a.mu.Unlock()
	if ctx == nil {
		return SourceInfo{}, errors.New("应用尚未完成启动")
	}
	path, err := wailsruntime.OpenFileDialog(ctx, wailsruntime.OpenDialogOptions{
		Title: "选择音频文件（支持 WAV/MP3/FLAC/OGG/AAC/M4A/Opus 等）",
		Filters: []wailsruntime.FileFilter{
			{DisplayName: "音频文件 (*.wav, *.mp3, *.flac, *.ogg, *.aac, *.m4a, *.opus, *.wma, *.aiff)", Pattern: "*.wav;*.mp3;*.flac;*.ogg;*.aac;*.m4a;*.opus;*.wma;*.aiff"},
			{DisplayName: "所有文件 (*.*)", Pattern: "*.*"},
		},
	})
	if err != nil {
		return SourceInfo{}, fmt.Errorf("打开文件对话框失败：%w", err)
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return SourceInfo{}, nil // cancelled
	}
	return a.loadSource(path)
}

func (a *App) loadSource(path string) (SourceInfo, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.mode == modeLocal && a.local != nil && isActivePhase(a.local.Snapshot().Phase) {
		return SourceInfo{}, errors.New("请先停止播放再更换音频文件")
	}
	if a.eng != nil {
		ph := a.eng.Snapshot().Phase
		if ph == client.PhaseStreaming || ph == client.PhasePaused || ph == client.PhaseFinishing {
			return SourceInfo{}, errors.New("请先停止播放再更换音频文件")
		}
	}
	loaded, err := audio.LoadFile(path)
	if err != nil {
		if errors.Is(err, audio.ErrFFmpegMissing) {
			return SourceInfo{}, fmt.Errorf("未找到 ffmpeg，无法解码该格式；请安装 ffmpeg 并加入 PATH（纯 Go 仅支持 WAV/MP3）：%w", err)
		}
		return SourceInfo{}, fmt.Errorf("解码音频失败：%w", err)
	}
	blocks := make([][]byte, len(loaded.Blocks))
	if len(blocks) > 0 {
		flat := make([]byte, len(blocks)*protocol.AudioBytes)
		for i := range loaded.Blocks {
			off := i * protocol.AudioBytes
			copy(flat[off:off+protocol.AudioBytes], loaded.Blocks[i][:])
			blocks[i] = flat[off : off+protocol.AudioBytes]
		}
	}
	src := SourceInfo{
		Selected:    true,
		Path:        path,
		Name:        filepath.Base(path),
		Format:      loaded.Format,
		Decoder:     loaded.Decoder,
		SampleRate:  loaded.SourceSampleRate,
		Channels:    loaded.SourceChannels,
		Frames:      loaded.Frames(),
		DurationMs:  float64(loaded.Duration().Microseconds()) / 1000.0,
		Blocks:      len(blocks),
		Mono:        loaded.SourceChannels == 1,
		MonoWarning: monoWarning(loaded.SourceChannels),
	}
	a.source = src
	a.blocks = blocks
	a.lastSourcePath = path
	a.scheduleSaveLocked()
	a.notice = fmt.Sprintf("已载入 %s（%s，%d 块，%.1f 秒）", src.Name, decoderLabel(src.Format, src.Decoder), src.Blocks, src.DurationMs/1000)
	return src, nil
}

// SetBoardAddress sets the board UDP target used by the next Start.
func (a *App) SetBoardAddress(addr string) error {
	addr = strings.TrimSpace(addr)
	if err := validateBoardAddress(addr); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.eng != nil {
		ph := a.eng.Snapshot().Phase
		if ph == client.PhaseStreaming || ph == client.PhasePaused || ph == client.PhaseFinishing {
			return errors.New("请先停止播放再修改板卡地址")
		}
	}
	a.board = addr
	a.localAddr = resolveLocalAddr(addr, client.DefaultBindAddr)
	a.lanIP = lanIPv4(addr)
	a.notice = "板卡地址已设置为 " + addr
	a.scheduleSaveLocked()
	return nil
}

func (a *App) ensureClientLocked() error {
	if a.eng != nil && a.clientTarget == a.board {
		return nil
	}
	if a.eng != nil {
		old := a.eng
		a.eng = nil
		a.clientTarget = ""
		_ = old.Close()
	}
	if a.player == nil {
		pl, err := audio.NewPlayer()
		if err != nil {
			return fmt.Errorf("无法打开音频输出设备（winmm）：%w", err)
		}
		a.player = pl
	}
	pl := a.player
	c, err := client.NewClient(client.Options{
		BindAddr: client.DefaultBindAddr,
		Target:   a.board,
		OnAudio: func(block []byte) {
			_ = pl.WriteBlock(block)
		},
	})
	if err != nil {
		return err
	}
	a.eng = c
	a.clientTarget = a.board
	return nil
}

// Start begins playback of the selected file: in board mode it streams over
// UDP to the board; in local mode it runs the DSP chain and ASR on this PC.
func (a *App) Start() error {
	a.mu.Lock()
	mode := a.mode
	a.mu.Unlock()
	if mode == modeLocal {
		// Refresh the shared ASR health before deciding readiness so the
		// config is applied against an up-to-date asrReady flag.
		a.refreshLocalASR(1200 * time.Millisecond)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.source.Selected || len(a.blocks) == 0 {
		return errors.New("请先选择音频文件")
	}
	if a.mode == modeLocal {
		if a.local != nil && isActivePhase(a.local.Snapshot().Phase) {
			return errors.New("正在播放中，请先停止")
		}
	} else if a.eng != nil {
		if isActivePhase(a.eng.Snapshot().Phase) {
			return errors.New("正在播放中，请先停止")
		}
	}
	// A new session resets the noise profile, so denoise must be re-learned
	// before it can be enabled again.
	if a.cfg.Denoise {
		a.cfg.Denoise = false
		a.scheduleSaveLocked()
	}
	if a.mode == modeLocal {
		return a.startLocalLocked()
	}
	if err := a.ensureClientLocked(); err != nil {
		return err
	}
	cfg, err := a.cfg.ToProtocol(false)
	if err != nil {
		return err
	}
	_ = a.player.Stop()
	if err := a.eng.SetInput(a.blocks); err != nil {
		return err
	}
	a.playerStopped = false
	a.eng.Start()
	eng := a.eng
	// ASR must never block the other settings: if STATUS already reports ASR
	// unavailable force it off; without STATUS yet, apply the rest now and
	// enable ASR after the first STATUS only when the board reports it ready.
	snap := eng.Snapshot()
	cfg, asrForcedOff := sanitizeASRForSnapshot(cfg, snap)
	deferASR := false
	if cfg.ASREnabled && !snap.HaveStatus {
		cfg.ASREnabled = false
		deferASR = true
	}
	if asrForcedOff {
		a.cfg.ASR = false
		a.scheduleSaveLocked()
	}
	seq, err := eng.ApplyConfig(cfg)
	if err != nil {
		a.notice = "已开始播放；配置发送失败：" + err.Error()
		return nil
	}
	a.notice = fmt.Sprintf("已开始播放，配置 #%d 等待板端 ACK", seq)
	if asrForcedOff {
		a.notice += "（ASR 未就绪，保持关闭）"
	}
	if deferASR {
		a.notice = fmt.Sprintf("已开始播放，配置 #%d 等待板端 ACK；ASR 将在收到板端状态后启用", seq)
		go a.enableBoardASRWhenReady(eng)
	}
	return nil
}

// enableBoardASRWhenReady waits briefly for the first board STATUS after a
// stream starts. If the board reports ASR ready it sends a follow-up CONFIG
// enabling ASR; otherwise it records ASR as off so the saved config matches
// what the board is doing. Non-ASR settings were already applied by the
// initial CONFIG and are never blocked by ASR availability.
func (a *App) enableBoardASRWhenReady(eng *client.Client) {
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(80 * time.Millisecond)
		a.mu.Lock()
		current := a.eng == eng && a.mode == modeBoard
		a.mu.Unlock()
		if !current {
			return
		}
		snap := eng.Snapshot()
		if !isActivePhase(snap.Phase) {
			a.mu.Lock()
			if a.eng == eng && a.cfg.ASR && snap.HaveStatus && !snap.StatusFlags.ASRReady {
				a.cfg.ASR = false
				a.scheduleSaveLocked()
				a.notice = "板端 ASR 未就绪（请检查板端 --asr-url）：ASR 保持关闭，其它配置已生效"
			}
			a.mu.Unlock()
			return
		}
		if !snap.HaveStatus {
			continue
		}
		if !snap.StatusFlags.ASRReady {
			a.mu.Lock()
			if a.eng == eng && a.cfg.ASR {
				a.cfg.ASR = false
				a.scheduleSaveLocked()
				a.notice = "板端 ASR 未就绪（请检查板端 --asr-url）：ASR 保持关闭，其它配置已生效"
			}
			a.mu.Unlock()
			return
		}
		a.mu.Lock()
		ready := a.eng == eng && a.mode == modeBoard && a.cfg.ASR
		view := cloneConfigView(a.cfg)
		a.mu.Unlock()
		if !ready {
			return
		}
		_ = a.SetConfig(view)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.eng == eng && a.cfg.ASR {
		a.cfg.ASR = false
		a.scheduleSaveLocked()
		a.notice = "未收到板端 STATUS：ASR 保持关闭，其它配置已生效"
	}
}

// startLocalLocked starts PC-only playback. App.mu must be held.
func (a *App) startLocalLocked() error {
	if a.local == nil {
		eng, err := local.New(local.Options{})
		if err != nil {
			return fmt.Errorf("无法创建本地 DSP 引擎：%w", err)
		}
		a.local = eng
		a.applyLocalASRLocked()
	}
	if a.player == nil {
		pl, err := audio.NewPlayer()
		if err != nil {
			return fmt.Errorf("无法打开音频输出设备（winmm）：%w", err)
		}
		a.player = pl
	}
	pl := a.player
	eng := a.local
	eng.SetOutput(pl.WriteBlock)
	cfg, err := a.cfg.ToProtocol(false)
	if err != nil {
		return err
	}
	// FPGA acceleration is a board-side PL DSP option; local mode always uses
	// the PC DSP chain (the saved preference is kept for board mode).
	cfg.HWAccel = false
	// The local engine knows ASR readiness synchronously: when the service is
	// not ready, keep ASR off and still start with the rest of the config.
	cfg, asrForcedOff := sanitizeASRForSnapshot(cfg, eng.Snapshot())
	if asrForcedOff {
		a.cfg.ASR = false
		a.scheduleSaveLocked()
	}
	_ = pl.Stop()
	if err := eng.Start(a.blocks); err != nil {
		return err
	}
	a.playerStopped = false
	seq, err := eng.ApplyConfig(cfg)
	if err != nil {
		a.notice = "已在本地模式开始播放；配置应用失败：" + err.Error()
		return nil
	}
	a.notice = fmt.Sprintf("已在本地模式开始播放，配置 #%d 已生效", seq)
	if asrForcedOff {
		a.notice += "（ASR 服务未就绪，ASR 保持关闭）"
	}
	return nil
}

// Pause pauses streaming and local playback.
func (a *App) Pause() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.mode == modeLocal {
		if a.local == nil {
			return errors.New("当前未在播放")
		}
		if err := a.local.Pause(); err != nil {
			return err
		}
		if a.player != nil {
			_ = a.player.Pause()
		}
		a.notice = "已暂停"
		return nil
	}
	if a.eng == nil {
		return errors.New("当前未在播放")
	}
	if err := a.eng.Pause(); err != nil {
		return err
	}
	if a.player != nil {
		_ = a.player.Pause()
	}
	a.notice = "已暂停"
	return nil
}

// Resume continues a paused stream.
func (a *App) Resume() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.mode == modeLocal {
		if a.local == nil {
			return errors.New("当前未在播放")
		}
		if err := a.local.Resume(); err != nil {
			return err
		}
		if a.player != nil {
			_ = a.player.Resume()
		}
		a.notice = "继续播放"
		return nil
	}
	if a.eng == nil {
		return errors.New("当前未在播放")
	}
	if err := a.eng.Resume(); err != nil {
		return err
	}
	if a.player != nil {
		_ = a.player.Resume()
	}
	a.notice = "继续播放"
	return nil
}

// Stop stops the stream and clears playback.
func (a *App) Stop() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.mode == modeLocal {
		if a.local != nil {
			a.local.Stop()
		}
		if a.player != nil {
			_ = a.player.Stop()
		}
		a.notice = "已停止播放"
		return nil
	}
	if a.eng != nil {
		a.eng.Stop()
	}
	if a.player != nil {
		_ = a.player.Stop()
	}
	a.notice = "已停止播放"
	return nil
}

func cloneConfigView(v config.ConfigView) config.ConfigView {
	out := v
	out.Stages = append([]config.StageView(nil), v.Stages...)
	return out
}

func (a *App) applyViewLocked(view config.ConfigView) error {
	if view.Stages == nil {
		view.Stages = []config.StageView{}
	}
	if view.Preset == "" {
		view.Preset = "custom"
	}
	cfg, err := view.ToProtocol(false)
	if err != nil {
		return err
	}
	var snap client.State
	haveSnap := false
	if a.mode == modeLocal {
		if a.local != nil {
			snap = a.local.Snapshot()
			haveSnap = true
		}
	} else if a.eng != nil {
		snap = a.eng.Snapshot()
		haveSnap = true
	}
	applied := view
	asrForcedOff := false
	if haveSnap {
		// ASR is optional: when its service is not ready keep ASR off rather
		// than rejecting the whole config, so EQ/vocal/denoise still apply.
		if cfg.ASREnabled && snap.HaveStatus && !snap.StatusFlags.ASRReady {
			cfg.ASREnabled = false
			applied.ASR = false
			asrForcedOff = true
		}
		if cfg.DenoiseEnabled && snap.HaveStatus && !snap.StatusFlags.NoiseReady {
			return errors.New("尚未学习噪声谱：请先在“降噪”页面点击“学习噪声”")
		}
		if isActivePhase(snap.Phase) {
			if a.mode == modeLocal {
				cfg.HWAccel = false
				seq, err := a.local.ApplyConfig(cfg)
				if err != nil {
					return err
				}
				a.cfg = cloneConfigView(applied)
				a.scheduleSaveLocked()
				a.notice = fmt.Sprintf("已应用配置 #%d（本地模式）", seq)
				if asrForcedOff {
					a.notice += "；ASR 服务未就绪，ASR 保持关闭"
				}
				return nil
			}
			seq, err := a.eng.ApplyConfig(cfg)
			if err != nil {
				return err
			}
			a.cfg = cloneConfigView(applied)
			a.scheduleSaveLocked()
			a.notice = fmt.Sprintf("已发送配置 #%d，等待板端 ACK", seq)
			if asrForcedOff {
				a.notice += "（ASR 未就绪，保持关闭）"
			}
			return nil
		}
	}
	// Local mode before the first Start has no engine snapshot yet, but the
	// client already knows the shared ASR service health: keep ASR off when
	// it is not ready instead of rejecting the rest of the configuration.
	if !haveSnap && a.mode == modeLocal && cfg.ASREnabled {
		asrReady := a.localASR.Checked && a.localASR.OK && a.localASR.URL == a.localASRURL
		if !asrReady {
			cfg.ASREnabled = false
			applied.ASR = false
			asrForcedOff = true
		}
	}
	a.cfg = cloneConfigView(applied)
	a.scheduleSaveLocked()
	a.notice = "配置已保存，开始播放时生效"
	if asrForcedOff {
		a.notice += "（ASR 服务未就绪，ASR 保持关闭）"
	}
	return nil
}

// sanitizeASRForSnapshot forces ASR off when the service backing the current
// mode is known to be unavailable (HaveStatus && !ASRReady). EQ, vocal
// extraction, denoise and playback are independent of ASR and still apply.
func sanitizeASRForSnapshot(cfg protocol.Config, snap client.State) (protocol.Config, bool) {
	if cfg.ASREnabled && snap.HaveStatus && !snap.StatusFlags.ASRReady {
		cfg.ASREnabled = false
		return cfg, true
	}
	return cfg, false
}

// SetPreset applies one of the built-in EQ presets.
func (a *App) SetPreset(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	view, err := a.cfg.WithPreset(id)
	if err != nil {
		return err
	}
	return a.applyViewLocked(view)
}

// GetConfig returns the current configuration view.
func (a *App) GetConfig() config.ConfigView {
	a.mu.Lock()
	defer a.mu.Unlock()
	return cloneConfigView(a.cfg)
}

// SetConfig validates and applies a full configuration (EQ stages, vocal,
// denoise, ASR flags).
func (a *App) SetConfig(view config.ConfigView) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.applyViewLocked(view)
}

// SetNoiseLearn sends a CONFIG with the 1 s noise-learning pulse.
func (a *App) SetNoiseLearn() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.mode == modeLocal {
		if a.local == nil {
			return errors.New("请先开始播放再学习噪声")
		}
		snap := a.local.Snapshot()
		if !isActivePhase(snap.Phase) {
			return errors.New("请先开始播放再学习噪声")
		}
		if snap.StatusFlags.NoiseLearning {
			return errors.New("噪声学习已在进行中")
		}
		seq, err := a.local.LearnNoise()
		if err != nil {
			return err
		}
		a.notice = fmt.Sprintf("已开始学习噪声（配置 #%d），约 1 秒完成", seq)
		return nil
	}
	if a.eng == nil {
		return errors.New("请先开始播放再学习噪声")
	}
	snap := a.eng.Snapshot()
	if snap.Phase != client.PhaseStreaming && snap.Phase != client.PhasePaused && snap.Phase != client.PhaseFinishing {
		return errors.New("请先开始播放再学习噪声")
	}
	if snap.HaveStatus && snap.StatusFlags.NoiseLearning {
		return errors.New("噪声学习已在进行中")
	}
	cfg, err := a.cfg.ToProtocol(true)
	if err != nil {
		return err
	}
	seq, err := a.eng.ApplyConfig(cfg)
	if err != nil {
		return err
	}
	a.notice = fmt.Sprintf("已发送噪声学习请求（配置 #%d），等待板端 ACK", seq)
	return nil
}

// SetASRLanguage stores the UI language preference (auto/zh/en). The wire
// CONFIG has no language field; the board's --asr-language flag selects the
// actual ASR request language, while "auto" lets the ASR service detect it.
func (a *App) SetASRLanguage(lang string) error {
	norm, err := config.NormalizeASRLanguage(lang)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.asrLanguage = norm
	a.applyLocalASRLocked()
	a.scheduleSaveLocked()
	switch norm {
	case "zh":
		a.notice = "ASR 语言偏好已设置为中文（auto/zh/en；板端 --asr-language 决定实际请求语言）"
	case "en":
		a.notice = "ASR 语言偏好已设置为 English（auto/zh/en；板端 --asr-language 决定实际请求语言）"
	default:
		a.notice = "ASR 语言偏好已设置为自动检测（板端 --asr-language 决定实际请求语言）"
	}
	return nil
}

// GetPresets returns the built-in EQ presets.
func (a *App) GetPresets() []config.PresetView {
	return config.PresetViews()
}

// GetState returns the full UI snapshot.
func (a *App) GetState() UIState {
	a.mu.Lock()
	defer a.mu.Unlock()
	var st client.State
	if a.mode == modeLocal {
		if a.local != nil {
			st = a.local.Snapshot()
		} else {
			st.Target = "local"
			st.Phase = client.PhaseIdle
		}
	} else if a.eng != nil {
		st = a.eng.Snapshot()
	} else {
		st.Target = a.board
		st.BindAddr = client.DefaultBindAddr
		st.Phase = client.PhaseIdle
	}
	var ps audio.PlayerStats
	if a.player != nil {
		ps = a.player.Stats()
	}
	localAddr := ""
	if a.mode == modeBoard {
		localAddr = a.localAddr
	}
	return UIState{
		State:        st,
		Board:        a.board,
		Mode:         a.mode,
		LocalAddr:    localAddr,
		LocalASRURL:  a.localASRURL,
		LocalASR:     a.localASR,
		ASRService:   a.asrServiceStateLocked(),
		ASRModel:     a.asrModel,
		ASRLanguage:  a.asrLanguage,
		Source:       a.source,
		Config:       cloneConfigView(a.cfg),
		Notice:       a.notice,
		PlayerActive: a.player != nil,
		PlayerStats:  ps,
	}
}
