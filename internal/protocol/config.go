package protocol

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

var (
	ErrBadVersion = errors.New("protocol: bad config version")
	ErrBadStages  = errors.New("protocol: bad stage count")
	ErrBadParams  = errors.New("protocol: bad stage parameter")
)

const (
	FlagVocal          uint8 = 1 << 0
	FlagDenoise        uint8 = 1 << 1
	FlagASR            uint8 = 1 << 2
	FlagASRVocalSource uint8 = 1 << 3
	// FlagHWAccel requests board hardware DSP acceleration (AXI DMA +
	// audio_dsp). Backward compatible: old boards ignore the bit and old
	// clients leave it clear (CPU DSP).
	FlagHWAccel uint8 = 1 << 4
	flagMask    uint8 = FlagVocal | FlagDenoise | FlagASR | FlagASRVocalSource | FlagHWAccel
)

type StageType uint8

const (
	StageLowpass   StageType = 0
	StageHighpass  StageType = 1
	StageBandpass  StageType = 2
	StagePeakingEQ StageType = 3
	StageLowShelf  StageType = 4
	StageHighShelf StageType = 5
)

func (t StageType) Valid() bool { return t <= StageHighShelf }

func (t StageType) String() string {
	switch t {
	case StageLowpass:
		return "LP"
	case StageHighpass:
		return "HP"
	case StageBandpass:
		return "BP"
	case StagePeakingEQ:
		return "PEQ"
	case StageLowShelf:
		return "LOWSHELF"
	case StageHighShelf:
		return "HIGHSHELF"
	default:
		return fmt.Sprintf("STAGE_%d", uint8(t))
	}
}

// Stage is one 20-byte biquad stage in CONFIG.
type Stage struct {
	Enabled bool
	Type    StageType
	FcHz    float32
	Q       float32
	GainDB  float32
}

// Config is the 128-byte CONFIG payload.
type Config struct {
	Version         uint16
	VocalEnabled    bool
	DenoiseEnabled  bool
	ASREnabled      bool
	ASRVocalSource  bool
	HWAccel         bool
	DenoiseStrength uint8
	NoiseLearn      bool
	Stages          []Stage
}

func DefaultConfig() Config {
	return Config{Version: ConfigVersion}
}

func (c Config) Flags() uint8 {
	var f uint8
	if c.VocalEnabled {
		f |= FlagVocal
	}
	if c.DenoiseEnabled {
		f |= FlagDenoise
	}
	if c.ASREnabled {
		f |= FlagASR
	}
	if c.ASRVocalSource {
		f |= FlagASRVocalSource
	}
	if c.HWAccel {
		f |= FlagHWAccel
	}
	return f
}

func ValidateConfig(c Config) error {
	if c.Version != ConfigVersion {
		return fmt.Errorf("%w: %d", ErrBadVersion, c.Version)
	}
	if len(c.Stages) > MaxStages {
		return fmt.Errorf("%w: %d", ErrBadStages, len(c.Stages))
	}
	if c.DenoiseStrength > 100 {
		return fmt.Errorf("%w: denoise strength %d", ErrBadParams, c.DenoiseStrength)
	}
	for i, s := range c.Stages {
		if !s.Type.Valid() {
			return fmt.Errorf("%w: stage %d type %d", ErrBadParams, i, s.Type)
		}
		if !finite32(s.FcHz) || s.FcHz < 20 || s.FcHz > 20000 {
			return fmt.Errorf("%w: stage %d fc=%v", ErrBadParams, i, s.FcHz)
		}
		if !finite32(s.Q) || s.Q < 0.1 || s.Q > 20 {
			return fmt.Errorf("%w: stage %d q=%v", ErrBadParams, i, s.Q)
		}
		if !finite32(s.GainDB) || s.GainDB < -24 || s.GainDB > 24 {
			return fmt.Errorf("%w: stage %d gain=%v", ErrBadParams, i, s.GainDB)
		}
	}
	return nil
}

const MaxStages = 6

// EncodeConfig serializes Config into exactly 128 bytes.
func EncodeConfig(c Config) ([]byte, error) {
	if err := ValidateConfig(c); err != nil {
		return nil, err
	}
	b := make([]byte, ConfigSize)
	binary.LittleEndian.PutUint16(b[0:2], c.Version)
	b[2] = c.Flags()
	b[3] = uint8(len(c.Stages))
	b[4] = c.DenoiseStrength
	if c.NoiseLearn {
		b[5] = 1
	}
	for i, s := range c.Stages {
		off := 8 + i*20
		if s.Enabled {
			b[off] = 1
		}
		b[off+1] = byte(s.Type)
		binary.LittleEndian.PutUint32(b[off+4:off+8], math.Float32bits(s.FcHz))
		binary.LittleEndian.PutUint32(b[off+8:off+12], math.Float32bits(s.Q))
		binary.LittleEndian.PutUint32(b[off+12:off+16], math.Float32bits(s.GainDB))
	}
	return b, nil
}

// DecodeConfig parses and validates a 128-byte CONFIG payload.
func DecodeConfig(payload []byte) (Config, error) {
	if len(payload) != ConfigSize {
		return Config{}, fmt.Errorf("%w: payload size %d", ErrBadParams, len(payload))
	}
	c := Config{
		Version:         binary.LittleEndian.Uint16(payload[0:2]),
		DenoiseStrength: payload[4],
		NoiseLearn:      payload[5] != 0,
	}
	flags := payload[2]
	if flags&^flagMask != 0 {
		return Config{}, fmt.Errorf("%w: flags=0x%02x", ErrBadParams, flags)
	}
	c.VocalEnabled = flags&FlagVocal != 0
	c.DenoiseEnabled = flags&FlagDenoise != 0
	c.ASREnabled = flags&FlagASR != 0
	c.ASRVocalSource = flags&FlagASRVocalSource != 0
	c.HWAccel = flags&FlagHWAccel != 0
	n := int(payload[3])
	if n > MaxStages {
		return Config{}, fmt.Errorf("%w: %d", ErrBadStages, n)
	}
	if binary.LittleEndian.Uint16(payload[6:8]) != 0 {
		return Config{}, fmt.Errorf("%w: nonzero reserved config bytes", ErrBadParams)
	}
	c.Stages = make([]Stage, n)
	for i := 0; i < n; i++ {
		off := 8 + i*20
		if payload[off] > 1 {
			return Config{}, fmt.Errorf("%w: stage %d enabled=%d", ErrBadParams, i, payload[off])
		}
		if v := binary.LittleEndian.Uint16(payload[off+2 : off+4]); v != 0 {
			return Config{}, fmt.Errorf("%w: stage %d reserved=%d", ErrBadParams, i, v)
		}
		if v := binary.LittleEndian.Uint32(payload[off+16 : off+20]); v != 0 {
			return Config{}, fmt.Errorf("%w: stage %d reserved2=%d", ErrBadParams, i, v)
		}
		c.Stages[i] = Stage{
			Enabled: payload[off] == 1,
			Type:    StageType(payload[off+1]),
			FcHz:    math.Float32frombits(binary.LittleEndian.Uint32(payload[off+4 : off+8])),
			Q:       math.Float32frombits(binary.LittleEndian.Uint32(payload[off+8 : off+12])),
			GainDB:  math.Float32frombits(binary.LittleEndian.Uint32(payload[off+12 : off+16])),
		}
	}
	if err := ValidateConfig(c); err != nil {
		return Config{}, err
	}
	return c, nil
}

// Preset is a named starting configuration exposed by the PC UI.
type Preset struct {
	ID     string
	Name   string
	Stages []Stage
}

func stdStage(t StageType, fc, q, gain float32) Stage {
	return Stage{Enabled: true, Type: t, FcHz: fc, Q: q, GainDB: gain}
}

// Presets returns a fresh copy of the built-in presets.
func Presets() []Preset {
	return []Preset{
		{ID: "bypass", Name: "Bypass"},
		{ID: "lowpass_1k", Name: "低通 1 kHz", Stages: []Stage{stdStage(StageLowpass, 1000, 0.70710678, 0)}},
		{ID: "highpass_200", Name: "高通 200 Hz", Stages: []Stage{stdStage(StageHighpass, 200, 0.70710678, 0)}},
		{ID: "telephone", Name: "电话带宽", Stages: []Stage{
			stdStage(StageHighpass, 300, 0.70710678, 0),
			stdStage(StageLowpass, 3400, 0.70710678, 0),
		}},
		{ID: "bass_boost", Name: "低音增强", Stages: []Stage{stdStage(StageLowShelf, 120, 0.70710678, 6)}},
		{ID: "vocal_presence", Name: "人声增强", Stages: []Stage{
			stdStage(StageHighpass, 80, 0.70710678, 0),
			stdStage(StagePeakingEQ, 2500, 1.0, 4),
		}},
		{ID: "custom", Name: "自定义"},
	}
}

func PresetByID(id string) (Preset, bool) {
	for _, p := range Presets() {
		if p.ID == id {
			return p, true
		}
	}
	return Preset{}, false
}
