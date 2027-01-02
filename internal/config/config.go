// Package config holds the UI-facing configuration view and conversion to
// the wire CONFIG payload defined by internal/protocol.
package config

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/userzbb/undergraduate_design/internal/protocol"
)

// StageView is one editable biquad stage in the UI.
type StageView struct {
	Enabled  bool    `json:"enabled"`
	Type     int     `json:"type"`
	TypeName string  `json:"typeName"`
	FcHz     float64 `json:"fcHz"`
	Q        float64 `json:"q"`
	GainDB   float64 `json:"gainDb"`
}

// ConfigView is the JSON-friendly session configuration used by the UI.
type ConfigView struct {
	Preset          string      `json:"preset"`
	Vocal           bool        `json:"vocal"`
	Denoise         bool        `json:"denoise"`
	DenoiseStrength int         `json:"denoiseStrength"`
	ASR             bool        `json:"asr"`
	ASRVocalSource  bool        `json:"asrVocalSource"`
	HWAccel         bool        `json:"hwAccel"`
	Stages          []StageView `json:"stages"`
}

// PresetView is one built-in preset exposed to the UI.
type PresetView struct {
	ID     string      `json:"id"`
	Name   string      `json:"name"`
	Stages []StageView `json:"stages"`
}

// Stage type display names for the UI.
var StageTypeNames = [6]string{
	"低通 (LP)", "高通 (HP)", "带通 (BP)", "峰值 EQ (PEQ)", "低架 (LowShelf)", "高架 (HighShelf)",
}

func stageViewFromProtocol(s protocol.Stage) StageView {
	return StageView{
		Enabled:  s.Enabled,
		Type:     int(s.Type),
		TypeName: s.Type.String(),
		FcHz:     float64(s.FcHz),
		Q:        float64(s.Q),
		GainDB:   float64(s.GainDB),
	}
}

func stageViewsFromProtocol(stages []protocol.Stage) []StageView {
	out := make([]StageView, 0, len(stages))
	for _, s := range stages {
		out = append(out, stageViewFromProtocol(s))
	}
	return out
}

// PresetViews returns the built-in presets in UI order.
func PresetViews() []PresetView {
	presets := protocol.Presets()
	out := make([]PresetView, 0, len(presets))
	for _, p := range presets {
		out = append(out, PresetView{
			ID:     p.ID,
			Name:   p.Name,
			Stages: stageViewsFromProtocol(p.Stages),
		})
	}
	return out
}

// DefaultView is the initial UI configuration: bypass, no effects.
func DefaultView() ConfigView {
	return ConfigView{Preset: "bypass", DenoiseStrength: 0}
}

// ViewFromProtocol converts a protocol config into the UI view.
func ViewFromProtocol(c protocol.Config, preset string) ConfigView {
	if preset == "" {
		preset = "custom"
	}
	return ConfigView{
		Preset:          preset,
		Vocal:           c.VocalEnabled,
		Denoise:         c.DenoiseEnabled,
		DenoiseStrength: int(c.DenoiseStrength),
		ASR:             c.ASREnabled,
		ASRVocalSource:  c.ASRVocalSource,
		HWAccel:         c.HWAccel,
		Stages:          stageViewsFromProtocol(c.Stages),
	}
}

func validationText(err error) string {
	switch {
	case errors.Is(err, protocol.ErrBadVersion):
		return "配置版本不支持"
	case errors.Is(err, protocol.ErrBadStages):
		return "滤波器级数无效（最多 6 级）"
	case errors.Is(err, protocol.ErrBadParams):
		return "配置参数无效"
	default:
		return "配置参数无效"
	}
}

// ToProtocol validates the view and converts it to a wire Config.
func (v ConfigView) ToProtocol(noiseLearn bool) (protocol.Config, error) {
	if v.DenoiseStrength < 0 || v.DenoiseStrength > 100 {
		return protocol.Config{}, fmt.Errorf("配置参数无效：降噪强度 %d 超出 0..100", v.DenoiseStrength)
	}
	if len(v.Stages) > protocol.MaxStages {
		return protocol.Config{}, fmt.Errorf("滤波器级数无效（最多 6 级）：当前 %d 级", len(v.Stages))
	}
	cfg := protocol.Config{
		Version:         protocol.ConfigVersion,
		VocalEnabled:    v.Vocal,
		DenoiseEnabled:  v.Denoise,
		ASREnabled:      v.ASR,
		ASRVocalSource:  v.ASRVocalSource,
		HWAccel:         v.HWAccel,
		DenoiseStrength: uint8(v.DenoiseStrength),
		NoiseLearn:      noiseLearn,
	}
	if len(v.Stages) > 0 {
		cfg.Stages = make([]protocol.Stage, 0, len(v.Stages))
		for i, s := range v.Stages {
			if s.Type < 0 || s.Type > int(protocol.StageHighShelf) {
				return protocol.Config{}, fmt.Errorf("配置参数无效：第 %d 级类型 %d", i+1, s.Type)
			}
			for _, f := range []float64{s.FcHz, s.Q, s.GainDB} {
				if math.IsNaN(f) || math.IsInf(f, 0) {
					return protocol.Config{}, fmt.Errorf("配置参数无效：第 %d 级参数非有限数", i+1)
				}
			}
			cfg.Stages = append(cfg.Stages, protocol.Stage{
				Enabled: s.Enabled,
				Type:    protocol.StageType(s.Type),
				FcHz:    float32(s.FcHz),
				Q:       float32(s.Q),
				GainDB:  float32(s.GainDB),
			})
		}
	}
	if err := protocol.ValidateConfig(cfg); err != nil {
		return protocol.Config{}, fmt.Errorf("%s：%v", validationText(err), err)
	}
	return cfg, nil
}

// WithPreset returns a copy of the view with the preset applied. Custom keeps
// the existing stages; bypass clears them.
func (v ConfigView) WithPreset(id string) (ConfigView, error) {
	p, ok := protocol.PresetByID(id)
	if !ok {
		return v, fmt.Errorf("未知预设 %q", id)
	}
	out := v
	out.Preset = id
	if id == "custom" {
		out.Stages = append([]StageView(nil), v.Stages...)
		return out, nil
	}
	out.Stages = stageViewsFromProtocol(p.Stages)
	return out, nil
}

// NormalizeASRLanguage maps UI language choices to auto/zh/en.
func NormalizeASRLanguage(s string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(s))
	switch t {
	case "", "auto", "自动":
		return "auto", nil
	case "zh", "zh-cn", "cn", "中文", "chinese":
		return "zh", nil
	case "en", "en-us", "english", "英文", "英语":
		return "en", nil
	default:
		return "", fmt.Errorf("不支持的语言选项 %q（可选：auto、中文、English）", s)
	}
}
