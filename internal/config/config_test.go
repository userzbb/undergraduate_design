package config

import (
	"strings"
	"testing"

	"github.com/userzbb/undergraduate_design/internal/protocol"
)

func TestPresetViews(t *testing.T) {
	views := PresetViews()
	if len(views) != 7 {
		t.Fatalf("preset views = %d, want 7", len(views))
	}
	wantIDs := []string{"bypass", "lowpass_1k", "highpass_200", "telephone", "bass_boost", "vocal_presence", "custom"}
	for i, p := range views {
		if p.ID != wantIDs[i] {
			t.Fatalf("preset[%d] id = %q, want %q", i, p.ID, wantIDs[i])
		}
		if p.Name == "" {
			t.Fatalf("preset %s missing Chinese name", p.ID)
		}
	}
	lp := views[1]
	if len(lp.Stages) != 1 || lp.Stages[0].Type != int(protocol.StageLowpass) || lp.Stages[0].FcHz != 1000 {
		t.Fatalf("lowpass preset = %+v", lp)
	}
	if len(views[0].Stages) != 0 {
		t.Fatalf("bypass stages = %d", len(views[0].Stages))
	}
}

func TestViewRoundTripASRFlags(t *testing.T) {
	v := ConfigView{
		Preset:          "custom",
		Vocal:           false,
		Denoise:         false,
		DenoiseStrength: 40,
		ASR:             true,
		ASRVocalSource:  true,
		Stages: []StageView{
			{Enabled: true, Type: int(protocol.StageHighpass), FcHz: 80, Q: 0.707, GainDB: 0},
			{Enabled: true, Type: int(protocol.StagePeakingEQ), FcHz: 2500, Q: 1.0, GainDB: 4},
		},
	}
	cfg, err := v.ToProtocol(false)
	if err != nil {
		t.Fatalf("ToProtocol: %v", err)
	}
	if cfg.Flags() != protocol.FlagASR|protocol.FlagASRVocalSource {
		t.Fatalf("flags = 0x%02x, want ASR|ASRVocalSource", cfg.Flags())
	}
	if !cfg.ASREnabled || !cfg.ASRVocalSource || cfg.VocalEnabled || cfg.DenoiseEnabled {
		t.Fatalf("cfg flags = %+v", cfg)
	}
	payload, err := protocol.EncodeConfig(cfg)
	if err != nil {
		t.Fatalf("EncodeConfig: %v", err)
	}
	decoded, err := protocol.DecodeConfig(payload)
	if err != nil {
		t.Fatalf("DecodeConfig: %v", err)
	}
	if !decoded.ASREnabled || !decoded.ASRVocalSource || len(decoded.Stages) != 2 || decoded.Stages[1].GainDB != 4 {
		t.Fatalf("decoded = %+v", decoded)
	}
	back := ViewFromProtocol(decoded, "custom")
	if !back.ASR || !back.ASRVocalSource || back.DenoiseStrength != 40 || len(back.Stages) != 2 {
		t.Fatalf("view roundtrip = %+v", back)
	}
	if back.Stages[1].TypeName != "PEQ" {
		t.Fatalf("stage type name = %q", back.Stages[1].TypeName)
	}

	// Vocal and ASR vocal-source are independent.
	v2 := ConfigView{Vocal: true, ASR: true, ASRVocalSource: false}
	cfg2, err := v2.ToProtocol(false)
	if err != nil {
		t.Fatalf("ToProtocol2: %v", err)
	}
	if cfg2.Flags() != protocol.FlagVocal|protocol.FlagASR {
		t.Fatalf("flags2 = 0x%02x, want Vocal|ASR", cfg2.Flags())
	}
}

func TestViewRoundTripHWAccel(t *testing.T) {
	// Default is off: existing CPU behavior is preserved.
	def, err := DefaultView().ToProtocol(false)
	if err != nil {
		t.Fatalf("DefaultView.ToProtocol: %v", err)
	}
	if def.HWAccel || def.Flags()&protocol.FlagHWAccel != 0 {
		t.Fatalf("default hw accel = %v flags=0x%02x", def.HWAccel, def.Flags())
	}

	v := ConfigView{Preset: "bypass", HWAccel: true}
	cfg, err := v.ToProtocol(false)
	if err != nil {
		t.Fatalf("ToProtocol: %v", err)
	}
	if cfg.Flags() != protocol.FlagHWAccel || !cfg.HWAccel {
		t.Fatalf("flags = 0x%02x hw=%v, want FlagHWAccel", cfg.Flags(), cfg.HWAccel)
	}
	payload, err := protocol.EncodeConfig(cfg)
	if err != nil {
		t.Fatalf("EncodeConfig: %v", err)
	}
	decoded, err := protocol.DecodeConfig(payload)
	if err != nil {
		t.Fatalf("DecodeConfig: %v", err)
	}
	if !decoded.HWAccel {
		t.Fatalf("decoded = %+v", decoded)
	}
	back := ViewFromProtocol(decoded, "bypass")
	if !back.HWAccel {
		t.Fatalf("view roundtrip = %+v", back)
	}
}

func TestToProtocolValidation(t *testing.T) {
	bad := []ConfigView{
		{DenoiseStrength: 101},
		{DenoiseStrength: -1},
		{Stages: make([]StageView, 7)},
		{Stages: []StageView{{Enabled: true, Type: 6, FcHz: 1000, Q: 1, GainDB: 0}}},
		{Stages: []StageView{{Enabled: true, Type: 0, FcHz: 5, Q: 1, GainDB: 0}}},
		{Stages: []StageView{{Enabled: true, Type: 0, FcHz: 1000, Q: 0.05, GainDB: 0}}},
		{Stages: []StageView{{Enabled: true, Type: 0, FcHz: 1000, Q: 1, GainDB: 30}}},
	}
	for i, v := range bad {
		if _, err := v.ToProtocol(false); err == nil {
			t.Fatalf("invalid view %d accepted", i)
		}
	}
	// Noise learn pulse is carried through.
	cfg, err := ConfigView{Preset: "bypass"}.ToProtocol(true)
	if err != nil {
		t.Fatalf("ToProtocol noise learn: %v", err)
	}
	if !cfg.NoiseLearn {
		t.Fatal("NoiseLearn not set")
	}
}

func TestPresetAndLanguage(t *testing.T) {
	v, err := DefaultView().WithPreset("telephone")
	if err != nil {
		t.Fatalf("WithPreset: %v", err)
	}
	if v.Preset != "telephone" || len(v.Stages) != 2 || v.Stages[0].Type != int(protocol.StageHighpass) {
		t.Fatalf("telephone view = %+v", v)
	}
	if _, err := v.WithPreset("nope"); err == nil {
		t.Fatal("unknown preset accepted")
	}
	// custom keeps stages
	custom, err := v.WithPreset("custom")
	if err != nil || custom.Preset != "custom" || len(custom.Stages) != 2 {
		t.Fatalf("custom view = %+v err=%v", custom, err)
	}

	langCases := map[string]string{
		"": "auto", "auto": "auto", "自动": "auto",
		"zh": "zh", "中文": "zh", "ZH-CN": "zh",
		"en": "en", "English": "en", "英文": "en",
	}
	for in, want := range langCases {
		got, err := NormalizeASRLanguage(in)
		if err != nil || got != want {
			t.Fatalf("NormalizeASRLanguage(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := NormalizeASRLanguage("fr"); err == nil || !strings.Contains(err.Error(), "不支持") {
		t.Fatalf("fr accepted: %v", err)
	}
}
