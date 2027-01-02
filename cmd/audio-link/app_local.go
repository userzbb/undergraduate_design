//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/userzbb/undergraduate_design/internal/asr"
)

const (
	modeBoard           = "board"
	modeLocal           = "local"
	defaultLocalASRURL  = "http://127.0.0.1:8765"
	localASRProbePeriod = 5 * time.Second
	// localASRTimeout is the HTTP timeout for one /v1/transcribe request.
	// Local mode sends 10 s windows to large-v3 class models, which can take
	// well over the 10 s default of internal/asr, so give it 30 s.
	localASRTimeout = 30 * time.Second
)

// LocalASRHealth is the last health-check result for the PC-local ASR HTTP
// service. Both modes share this one service: the board daemon calls it via
// --asr-url, while local mode calls it directly from this client.
type LocalASRHealth struct {
	URL       string `json:"url"`
	OK        bool   `json:"ok"`
	Checked   bool   `json:"checked"`
	Message   string `json:"message"`
	LatencyMs int    `json:"latencyMs"`
}

// resolveLocalAddr returns the real local IPv4 endpoint the client uses to
// reach the board (source IP chosen by the route lookup plus the UDP bind
// port), so the UI never shows the wildcard 0.0.0.0 bind address.
func resolveLocalAddr(board, bind string) string {
	_, port, err := net.SplitHostPort(bind)
	if err != nil || port == "" {
		port = "9101"
	}
	if host, boardPort, err := net.SplitHostPort(board); err == nil && host != "" {
		if conn, derr := net.DialTimeout("udp4", net.JoinHostPort(host, boardPort), 250*time.Millisecond); derr == nil {
			defer conn.Close()
			if local, ok := conn.LocalAddr().(*net.UDPAddr); ok && local.IP != nil && !local.IP.IsUnspecified() {
				return net.JoinHostPort(local.IP.String(), port)
			}
		}
	}
	if addrs, aerr := net.InterfaceAddrs(); aerr == nil {
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP.To4() == nil || ipNet.IP.IsLoopback() || ipNet.IP.IsUnspecified() {
				continue
			}
			return net.JoinHostPort(ipNet.IP.String(), port)
		}
	}
	return net.JoinHostPort("127.0.0.1", port)
}

func normalizeMode(mode string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case modeBoard, "board-udp", "udp":
		return modeBoard, nil
	case modeLocal, "local-pc", "pc":
		return modeLocal, nil
	default:
		return "", fmt.Errorf("不支持的运行模式 %q（可选：board、local）", mode)
	}
}

func isActivePhase(phase string) bool {
	return phase == "streaming" || phase == "paused" || phase == "finishing"
}

// probeLocalASR checks GET {baseURL}/health.
func probeLocalASR(parent context.Context, baseURL string, timeout time.Duration) LocalASRHealth {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	h := LocalASRHealth{URL: base, Checked: true}
	if base == "" {
		h.Message = "未配置本地 ASR 服务地址"
		return h
	}
	if timeout <= 0 {
		timeout = 1500 * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	started := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/health", nil)
	if err != nil {
		h.Message = "地址无效：" + err.Error()
		return h
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			h.Message = "请求超时（本地 ASR 服务无响应）"
		} else {
			h.Message = "无法连接（请确认本地 ASR 服务已启动）"
		}
		return h
	}
	defer resp.Body.Close()
	h.LatencyMs = int(time.Since(started).Milliseconds())
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		h.Message = fmt.Sprintf("健康检查失败：HTTP %d", resp.StatusCode)
		return h
	}
	var payload struct {
		OK     bool   `json:"ok"`
		Model  string `json:"model"`
		Device string `json:"device"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		h.Message = "健康检查响应不是有效 JSON"
		return h
	}
	if !payload.OK {
		if payload.Error != "" {
			h.Message = payload.Error
		} else {
			h.Message = "服务未就绪（ok=false）"
		}
		return h
	}
	h.OK = true
	parts := make([]string, 0, 2)
	if payload.Model != "" {
		parts = append(parts, "模型 "+payload.Model)
	}
	if payload.Device != "" {
		parts = append(parts, payload.Device)
	}
	if len(parts) == 0 {
		h.Message = "服务正常"
	} else {
		h.Message = strings.Join(parts, " · ")
	}
	return h
}

// refreshLocalASR probes the configured URL without holding App.mu and
// stores the result when the URL is unchanged.
func (a *App) refreshLocalASR(timeout time.Duration) LocalASRHealth {
	a.mu.Lock()
	url := a.localASRURL
	a.mu.Unlock()
	h := probeLocalASR(context.Background(), url, timeout)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.localASRURL != url {
		return a.localASR
	}
	a.localASR = h
	a.applyLocalASRLocked()
	return h
}

func (a *App) maybeRefreshLocalASR() {
	a.mu.Lock()
	if a.healthBusy {
		a.mu.Unlock()
		return
	}
	a.healthBusy = true
	a.mu.Unlock()
	h := probeLocalASR(context.Background(), a.currentLocalASRURL(), 1500*time.Millisecond)
	a.mu.Lock()
	a.healthBusy = false
	if a.localASRURL == h.URL || (h.URL == "" && a.localASRURL == "") {
		a.localASR = h
		a.applyLocalASRLocked()
	}
	a.mu.Unlock()
}

func (a *App) currentLocalASRURL() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.localASRURL
}

// applyLocalASRLocked rebuilds the local engine's ASR client from the saved
// URL, language and health result. App.mu must be held.
func (a *App) applyLocalASRLocked() {
	if a.local == nil {
		return
	}
	var client *asr.Client
	if a.localASRURL != "" {
		if c, err := asr.NewClient(a.localASRURL, a.asrLanguage, localASRTimeout); err == nil {
			client = c
		}
	}
	ready := client != nil && a.localASR.Checked && a.localASR.OK && a.localASR.URL == a.localASRURL
	a.local.SetASR(client, ready)
}

func (a *App) asrUnavailableMessage() string {
	if a.mode == modeLocal {
		return "ASR 服务不可用：请确认本机 ASR 服务已启动（" + a.localASRURL + "）"
	}
	return "ASR 服务不可用：请确认板端已配置 --asr-url 且本机 ASR 服务已启动"
}

// SetLocalASRURL sets the ASR service URL used by local mode (and probed for
// health in both modes).
func (a *App) SetLocalASRURL(raw string) error {
	u := strings.TrimRight(strings.TrimSpace(raw), "/")
	if u == "" {
		return errors.New("ASR 服务地址不能为空（示例：http://127.0.0.1:8765）")
	}
	if _, err := asr.NewClient(u, "auto", 0); err != nil {
		return fmt.Errorf("ASR 服务地址无效：%q（示例：http://127.0.0.1:8765）", raw)
	}
	a.mu.Lock()
	a.localASRURL = u
	a.localASR = LocalASRHealth{URL: u}
	a.applyLocalASRLocked()
	a.notice = "本地 ASR 服务地址已设置为 " + u
	a.scheduleSaveLocked()
	a.mu.Unlock()
	go a.refreshLocalASR(1500 * time.Millisecond)
	return nil
}

// CheckLocalASR runs a health check now and returns an error when the service
// is not ready.
func (a *App) CheckLocalASR() error {
	h := a.refreshLocalASR(1500 * time.Millisecond)
	if !h.OK {
		if h.Message == "" {
			return errors.New("本地 ASR 服务不可用")
		}
		return errors.New("本地 ASR 服务不可用：" + h.Message)
	}
	return nil
}

// SetMode switches between board mode (UDP to the AX7Z020) and local mode
// (PC-only, no board or UDP). Streaming must be stopped first.
func (a *App) SetMode(mode string) error {
	norm, err := normalizeMode(mode)
	if err != nil {
		return err
	}
	a.mu.Lock()
	if a.mode == norm {
		a.mu.Unlock()
		return nil
	}
	if a.local != nil && isActivePhase(a.local.Snapshot().Phase) {
		a.mu.Unlock()
		return errors.New("请先停止播放再切换模式")
	}
	if a.eng != nil && isActivePhase(a.eng.Snapshot().Phase) {
		a.mu.Unlock()
		return errors.New("请先停止播放再切换模式")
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
	a.mode = norm
	if norm == modeLocal {
		a.notice = "已切换到本地模式：不连接开发板、不驱动板载 LED"
	} else {
		a.notice = "已切换到板卡模式（UDP）"
	}
	a.scheduleSaveLocked()
	a.mu.Unlock()
	go a.refreshLocalASR(1500 * time.Millisecond)
	return nil
}
