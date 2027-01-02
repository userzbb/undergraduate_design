// Command audio-e2e is the headless ZAS1 stream acceptance tool: it decodes a
// WAV/MP3 input, streams it at real-time 5 ms pacing to the board, receives
// the processed audio, writes an output WAV, and emits JSON metrics.
package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/userzbb/undergraduate_design/internal/audio"
	"github.com/userzbb/undergraduate_design/internal/client"
	"github.com/userzbb/undergraduate_design/internal/protocol"
)

type e2eOptions struct {
	Board      string
	Listen     string
	In         string
	Out        string
	Stats      string
	ConfigFile string
	Preset     string
	Timeout    time.Duration
}

type stageJSON struct {
	Enabled *bool           `json:"enabled"`
	Type    json.RawMessage `json:"type"`
	FcHz    *float64        `json:"fc_hz"`
	Q       *float64        `json:"q"`
	GainDB  *float64        `json:"gain_db"`
}

type configFileJSON struct {
	Preset          string      `json:"preset"`
	Vocal           *bool       `json:"vocal"`
	Denoise         *bool       `json:"denoise"`
	ASR             *bool       `json:"asr"`
	ASRVocalSource  *bool       `json:"asr_vocal_source"`
	DenoiseStrength *int        `json:"denoise_strength"`
	NoiseLearn      *bool       `json:"noise_learn"`
	Stages          []stageJSON `json:"stages"`
}

type asrEventJSON struct {
	ResultSeq     uint32 `json:"result_seq"`
	WindowStartMs uint32 `json:"window_start_ms"`
	WindowEndMs   uint32 `json:"window_end_ms"`
	Status        uint8  `json:"status"`
	Final         bool   `json:"final"`
	Language      string `json:"language"`
	Text          string `json:"text"`
	AtMs          uint32 `json:"at_ms"`
}

type configAckJSON struct {
	RefSeq  uint32 `json:"ref_seq"`
	Status  uint8  `json:"status"`
	OK      bool   `json:"ok"`
	Timeout bool   `json:"timeout"`
	Message string `json:"message"`
}

type boardStatusJSON struct {
	UptimeMs        uint32 `json:"uptime_ms"`
	Session         uint32 `json:"session"`
	RxAudioPackets  uint32 `json:"rx_audio_packets"`
	RxLost          uint32 `json:"rx_lost"`
	RxReordered     uint32 `json:"rx_reordered"`
	TxAudioPackets  uint32 `json:"tx_audio_packets"`
	TxDropped       uint32 `json:"tx_dropped"`
	ProcessingUsAvg uint32 `json:"processing_us_avg"`
	ProcessingUsMax uint32 `json:"processing_us_max"`
	ClippedSamples  uint32 `json:"clipped_samples"`
	ConfigSeq       uint32 `json:"config_seq"`
	ModelVersion    uint32 `json:"model_version"`
	PLReady         bool   `json:"pl_ready"`
	NoiseReady      bool   `json:"noise_ready"`
	NoiseLearning   bool   `json:"noise_learning"`
	ASRReady        bool   `json:"asr_ready"`
	StreamActive    bool   `json:"stream_active"`
	DenoiseActive   bool   `json:"denoise_active"`
	VocalActive     bool   `json:"vocal_active"`
	ASRActive       bool   `json:"asr_active"`
}

type e2eResult struct {
	OK                 bool             `json:"ok"`
	Error              string           `json:"error,omitempty"`
	Board              string           `json:"board"`
	Input              string           `json:"input"`
	Output             string           `json:"output"`
	Preset             string           `json:"preset,omitempty"`
	InputFormat        string           `json:"input_format,omitempty"`
	InputSampleRate    int              `json:"input_sample_rate,omitempty"`
	InputChannels      int              `json:"input_channels,omitempty"`
	InputFrames        int              `json:"input_frames"`
	OutputFrames       int              `json:"output_frames"`
	DurationMs         float64          `json:"duration_ms"`
	ElapsedMs          float64          `json:"elapsed_ms"`
	Session            uint32           `json:"session"`
	TxPackets          uint32           `json:"tx_packets"`
	TxDataBlocks       uint32           `json:"tx_data_blocks"`
	TxZeroBlocks       uint32           `json:"tx_zero_blocks"`
	RxPackets          uint32           `json:"rx_packets"`
	RxBlocks           uint32           `json:"rx_blocks"`
	Lost               uint32           `json:"lost"`
	Reordered          uint32           `json:"reordered"`
	Duplicate          uint32           `json:"duplicate"`
	Late               uint32           `json:"late"`
	Underrun           uint32           `json:"underrun"`
	Clipped            uint32           `json:"clipped"`
	RTTMs              int              `json:"rtt_ms"`
	EstimatedLatencyMs float64          `json:"estimated_latency_ms"`
	LatencyMS          *float64         `json:"latency_ms"`
	LatencyFrames      *int             `json:"latency_frames,omitempty"`
	ConfigAck          *configAckJSON   `json:"config_ack,omitempty"`
	BoardStatus        *boardStatusJSON `json:"board_status,omitempty"`
	ASRCount           int              `json:"asr_count"`
	ASRResults         []asrEventJSON   `json:"asr_results"`
}

func main() {
	os.Exit(runCLI(os.Args[1:], os.Stdout, os.Stderr))
}

func runCLI(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("audio-e2e", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var opts e2eOptions
	fs.StringVar(&opts.Board, "board", client.DefaultTarget, "board UDP address host:port")
	fs.StringVar(&opts.Listen, "listen", client.DefaultBindAddr, "local UDP listen address (:9101 or :0)")
	fs.StringVar(&opts.In, "in", "", "input WAV or MP3 file")
	fs.StringVar(&opts.Out, "out", "out.wav", "output processed WAV file")
	fs.StringVar(&opts.Stats, "stats", "", "write JSON stats to this path")
	fs.StringVar(&opts.ConfigFile, "config", "", "optional config/preset JSON file")
	fs.StringVar(&opts.Preset, "preset", "", "optional preset id (bypass, lowpass_1k, highpass_200, telephone, bass_boost, vocal_presence, custom)")
	fs.DurationVar(&opts.Timeout, "timeout", 0, "overall timeout (default: input duration + 10 s, minimum 10 s)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if opts.In == "" {
		fmt.Fprintln(stderr, "audio-e2e: --in is required")
		return 2
	}

	res, err := runE2E(opts)
	data, merr := json.MarshalIndent(res, "", "  ")
	if merr != nil {
		fmt.Fprintf(stderr, "audio-e2e: marshal stats: %v\n", merr)
		return 1
	}
	data = append(data, '\n')
	if _, werr := stdout.Write(data); werr != nil {
		fmt.Fprintf(stderr, "audio-e2e: write stdout: %v\n", werr)
		return 1
	}
	if opts.Stats != "" {
		if dir := filepath.Dir(opts.Stats); dir != "." && dir != "" {
			if mkerr := os.MkdirAll(dir, 0o755); mkerr != nil {
				fmt.Fprintf(stderr, "audio-e2e: create stats dir: %v\n", mkerr)
				return 1
			}
		}
		if werr := os.WriteFile(opts.Stats, data, 0o644); werr != nil {
			fmt.Fprintf(stderr, "audio-e2e: write stats: %v\n", werr)
			return 1
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "audio-e2e: %v\n", err)
		return 1
	}
	return 0
}

func runE2E(opts e2eOptions) (res e2eResult, err error) {
	start := time.Now()
	res = e2eResult{Board: opts.Board, Input: opts.In, ASRResults: []asrEventJSON{}}
	defer func() {
		res.ElapsedMs = float64(time.Since(start).Microseconds()) / 1000.0
		if err != nil {
			res.OK = false
			res.Error = err.Error()
		} else {
			res.OK = true
			res.Error = ""
		}
	}()

	loaded, lerr := audio.LoadFile(opts.In)
	if lerr != nil {
		return res, fmt.Errorf("解码输入失败：%w", lerr)
	}
	res.InputFormat = loaded.Format
	res.InputSampleRate = loaded.SourceSampleRate
	res.InputChannels = loaded.SourceChannels
	res.InputFrames = loaded.Frames()
	res.DurationMs = float64(loaded.Frames()) / 48.0

	cfg, presetID, wantConfig, cerr := resolveConfig(opts.ConfigFile, opts.Preset)
	if cerr != nil {
		return res, cerr
	}
	res.Preset = presetID

	blocks := make([][]byte, len(loaded.Blocks))
	if len(blocks) > 0 {
		flat := make([]byte, len(blocks)*protocol.AudioBytes)
		for i := range loaded.Blocks {
			off := i * protocol.AudioBytes
			copy(flat[off:off+protocol.AudioBytes], loaded.Blocks[i][:])
			blocks[i] = flat[off : off+protocol.AudioBytes]
		}
	}

	var (
		rxMu      sync.Mutex
		rxSamples = make([]int16, 0, len(loaded.Stereo48k)+protocol.AudioFrames*8)
		asrMu     sync.Mutex
		asrEvents = make([]asrEventJSON, 0, 8)
	)
	appendBlock := func(block []byte) {
		rxMu.Lock()
		defer rxMu.Unlock()
		for i := range protocol.AudioFrames {
			l := int16(binary.LittleEndian.Uint16(block[i*4 : i*4+2]))
			r := int16(binary.LittleEndian.Uint16(block[i*4+2 : i*4+4]))
			rxSamples = append(rxSamples, l, r)
		}
	}

	c, nerr := client.NewClient(client.Options{
		BindAddr: opts.Listen,
		Target:   opts.Board,
		OnAudio:  appendBlock,
		OnASR: func(r protocol.ASRResult) {
			text := r.Text
			if !utf8.ValidString(text) {
				text = strings.ToValidUTF8(text, "\uFFFD")
			}
			lang := decodeASRLang(r.Language)
			ev := asrEventJSON{
				ResultSeq:     r.ResultSeq,
				WindowStartMs: r.WindowStartMs,
				WindowEndMs:   r.WindowEndMs,
				Status:        r.Status,
				Final:         r.Flags&protocol.ASRFlagFinal != 0,
				Language:      lang,
				Text:          text,
				AtMs:          uint32(time.Since(start).Milliseconds()),
			}
			asrMu.Lock()
			asrEvents = append(asrEvents, ev)
			asrMu.Unlock()
		},
	})
	if nerr != nil {
		return res, nerr
	}
	defer c.Close()

	c.Start()
	var ackInfo client.AckInfo
	haveAck := false
	if wantConfig {
		seq, aerr := c.ApplyConfig(cfg)
		if aerr != nil {
			c.Stop()
			return res, aerr
		}
		ackInfo, aerr = waitConfigAck(c, seq, 2*time.Second)
		haveAck = true
		if aerr != nil {
			c.Stop()
			_ = c.Close()
			asrMu.Lock()
			res.ASRResults = append(res.ASRResults, asrEvents...)
			res.ASRCount = len(res.ASRResults)
			asrMu.Unlock()
			fillResultFromState(&res, c.Snapshot(), nil, loaded)
			res.ConfigAck = &configAckJSON{
				RefSeq:  ackInfo.RefSeq,
				Status:  ackInfo.Status,
				OK:      ackInfo.OK,
				Timeout: ackInfo.Timeout,
				Message: ackInfo.Message,
			}
			return res, aerr
		}
	}

	if serr := c.SetInput(blocks); serr != nil {
		c.Stop()
		return res, serr
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = loaded.Duration() + 10*time.Second
		if timeout < 10*time.Second {
			timeout = 10 * time.Second
		}
	}
	deadline := time.Now().Add(timeout)
	var runErr error
	for {
		snap := c.Snapshot()
		if snap.Phase == client.PhaseFinished {
			break
		}
		if snap.Phase == client.PhaseDisconnected {
			runErr = errors.New(snap.LastError)
			break
		}
		if time.Now().After(deadline) {
			runErr = fmt.Errorf("等待流结束超时（phase=%s）", snap.Phase)
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if runErr == nil {
		// Allow the remaining STOP retries to leave the socket before closing.
		time.Sleep(120 * time.Millisecond)
	}

	// Stop the engine loops before reading the collected samples.
	_ = c.Close()
	finalSnap := c.Snapshot()

	rxMu.Lock()
	outSamples := append([]int16(nil), rxSamples...)
	rxMu.Unlock()

	if runErr == nil && len(outSamples) == 0 {
		runErr = errors.New("未收到任何回传音频")
	}
	if len(outSamples) > 0 {
		if werr := audio.WriteWAVFile(opts.Out, audio.TargetRate, audio.TargetChannels, outSamples); werr != nil {
			if runErr == nil {
				runErr = fmt.Errorf("写入输出 WAV 失败：%w", werr)
			}
		} else {
			res.Output = opts.Out
			res.OutputFrames = len(outSamples) / audio.TargetChannels
		}
	}

	asrMu.Lock()
	res.ASRResults = append(res.ASRResults, asrEvents...)
	res.ASRCount = len(res.ASRResults)
	asrMu.Unlock()
	fillResultFromState(&res, finalSnap, outSamples, loaded)
	if haveAck {
		res.ConfigAck = &configAckJSON{
			RefSeq:  ackInfo.RefSeq,
			Status:  ackInfo.Status,
			OK:      ackInfo.OK,
			Timeout: ackInfo.Timeout,
			Message: ackInfo.Message,
		}
	}
	return res, runErr
}

func fillResultFromState(res *e2eResult, snap client.State, outSamples []int16, loaded *audio.Loaded) {
	res.Session = snap.Session
	res.TxPackets = snap.TxAudioPackets
	res.TxDataBlocks = snap.TxDataBlocks
	res.TxZeroBlocks = snap.TxZeroBlocks
	res.RxPackets = snap.RxAudioPackets
	res.RxBlocks = snap.RxBlocks
	res.Lost = snap.RxMissing
	res.Reordered = snap.Reordered
	res.Duplicate = snap.Duplicate
	res.Late = snap.Late
	res.Underrun = snap.Underruns
	res.Clipped = snap.Status.ClippedSamples
	res.RTTMs = snap.RTTMs
	res.EstimatedLatencyMs = snap.EstimatedLatencyMs
	res.OutputFrames = len(outSamples) / audio.TargetChannels
	if snap.HaveStatus {
		res.BoardStatus = &boardStatusJSON{
			UptimeMs:        snap.Status.UptimeMs,
			Session:         snap.Status.Session,
			RxAudioPackets:  snap.Status.RxAudioPackets,
			RxLost:          snap.Status.RxLost,
			RxReordered:     snap.Status.RxReordered,
			TxAudioPackets:  snap.Status.TxAudioPackets,
			TxDropped:       snap.Status.TxDropped,
			ProcessingUsAvg: snap.Status.ProcessingUsAvg,
			ProcessingUsMax: snap.Status.ProcessingUsMax,
			ClippedSamples:  snap.Status.ClippedSamples,
			ConfigSeq:       snap.Status.ConfigSeq,
			ModelVersion:    snap.Status.ModelVersion,
			PLReady:         snap.StatusFlags.PLReady,
			NoiseReady:      snap.StatusFlags.NoiseReady,
			NoiseLearning:   snap.StatusFlags.NoiseLearning,
			ASRReady:        snap.StatusFlags.ASRReady,
			StreamActive:    snap.StatusFlags.StreamActive,
			DenoiseActive:   snap.StatusFlags.DenoiseActive,
			VocalActive:     snap.StatusFlags.VocalActive,
			ASRActive:       snap.StatusFlags.ASRActive,
		}
	}
	if len(outSamples) > 0 {
		if frames, ok := clickLatency(loaded.Stereo48k, outSamples); ok {
			ms := float64(frames) / 48.0
			res.LatencyMS = &ms
			res.LatencyFrames = &frames
		}
	}
}

func decodeASRLang(lang [8]byte) string {
	n := len(lang)
	for i, b := range lang {
		if b == 0 {
			n = i
			break
		}
	}
	s := strings.TrimSpace(string(lang[:n]))
	if s == "" {
		return "unknown"
	}
	return s
}

func waitConfigAck(c *client.Client, seq uint32, timeout time.Duration) (client.AckInfo, error) {
	deadline := time.Now().Add(timeout)
	for {
		snap := c.Snapshot()
		if !snap.ConfigPending && snap.HaveAck && snap.LastAck.RefSeq == seq {
			if !snap.LastAck.OK {
				return snap.LastAck, fmt.Errorf("配置被拒绝：%s（错误码 %d）", snap.LastAck.Message, snap.LastAck.Status)
			}
			return snap.LastAck, nil
		}
		if snap.Phase == client.PhaseDisconnected {
			return snap.LastAck, errors.New(snap.LastError)
		}
		if time.Now().After(deadline) {
			return client.AckInfo{}, errors.New("等待配置 ACK 超时")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func resolveConfig(configPath, presetFlag string) (protocol.Config, string, bool, error) {
	if configPath == "" && presetFlag == "" {
		return protocol.Config{}, "", false, nil
	}
	var file *configFileJSON
	if configPath != "" {
		raw, err := os.ReadFile(configPath)
		if err != nil {
			return protocol.Config{}, "", false, fmt.Errorf("读取配置失败：%w", err)
		}
		var f configFileJSON
		if err := json.Unmarshal(raw, &f); err != nil {
			return protocol.Config{}, "", false, fmt.Errorf("解析配置 JSON 失败：%w", err)
		}
		file = &f
	}
	cfg := protocol.Config{Version: protocol.ConfigVersion}
	if file != nil {
		if file.Vocal != nil {
			cfg.VocalEnabled = *file.Vocal
		}
		if file.Denoise != nil {
			cfg.DenoiseEnabled = *file.Denoise
		}
		if file.ASR != nil {
			cfg.ASREnabled = *file.ASR
		}
		if file.ASRVocalSource != nil {
			cfg.ASRVocalSource = *file.ASRVocalSource
		}
		if file.DenoiseStrength != nil {
			if *file.DenoiseStrength < 0 || *file.DenoiseStrength > 100 {
				return cfg, "", false, fmt.Errorf("denoise_strength %d out of range 0..100", *file.DenoiseStrength)
			}
			cfg.DenoiseStrength = uint8(*file.DenoiseStrength)
		}
		if file.NoiseLearn != nil {
			cfg.NoiseLearn = *file.NoiseLearn
		}
	}

	presetID := ""
	switch {
	case presetFlag != "":
		presetID = presetFlag
	case file != nil && len(file.Stages) > 0:
		presetID = "custom"
		stages, err := convertStages(file.Stages)
		if err != nil {
			return cfg, "", false, err
		}
		cfg.Stages = stages
	case file != nil && file.Preset != "":
		presetID = file.Preset
	case file != nil:
		presetID = "custom"
	}
	if presetFlag != "" || (file != nil && len(file.Stages) == 0 && file.Preset != "") {
		p, ok := protocol.PresetByID(presetID)
		if !ok {
			return cfg, "", false, fmt.Errorf("未知预设 %q", presetID)
		}
		cfg.Stages = append([]protocol.Stage(nil), p.Stages...)
	}
	if err := protocol.ValidateConfig(cfg); err != nil {
		return cfg, presetID, false, fmt.Errorf("配置校验失败：%w", err)
	}
	return cfg, presetID, true, nil
}

func convertStages(list []stageJSON) ([]protocol.Stage, error) {
	if len(list) > protocol.MaxStages {
		return nil, fmt.Errorf("滤波器级数 %d 超过上限 %d", len(list), protocol.MaxStages)
	}
	out := make([]protocol.Stage, 0, len(list))
	for i, s := range list {
		st := protocol.Stage{
			Enabled: true,
			Type:    protocol.StageLowpass,
			FcHz:    1000,
			Q:       0.70710678,
			GainDB:  0,
		}
		if s.Enabled != nil {
			st.Enabled = *s.Enabled
		}
		if len(s.Type) > 0 && string(s.Type) != "null" {
			t, err := parseStageType(s.Type)
			if err != nil {
				return nil, fmt.Errorf("stage %d: %w", i, err)
			}
			st.Type = t
		}
		if s.FcHz != nil {
			st.FcHz = float32(*s.FcHz)
		}
		if s.Q != nil {
			st.Q = float32(*s.Q)
		}
		if s.GainDB != nil {
			st.GainDB = float32(*s.GainDB)
		}
		out = append(out, st)
	}
	return out, nil
}

func parseStageType(raw json.RawMessage) (protocol.StageType, error) {
	var num int
	if err := json.Unmarshal(raw, &num); err == nil {
		if num < 0 || num > int(protocol.StageHighShelf) {
			return 0, fmt.Errorf("unsupported stage type %d", num)
		}
		return protocol.StageType(num), nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return 0, fmt.Errorf("stage type must be a number or string")
	}
	s = strings.ToUpper(strings.TrimSpace(s))
	switch s {
	case "LP", "LOWPASS", "LOW_PASS", "LOW-PASS":
		return protocol.StageLowpass, nil
	case "HP", "HIGHPASS", "HIGH_PASS", "HIGH-PASS":
		return protocol.StageHighpass, nil
	case "BP", "BANDPASS", "BAND_PASS", "BAND-PASS":
		return protocol.StageBandpass, nil
	case "PEQ", "PEAKING", "PEAKINGEQ", "PEAKING_EQ", "EQ":
		return protocol.StagePeakingEQ, nil
	case "LOWSHELF", "LOW_SHELF", "LOW-SHELF", "LS":
		return protocol.StageLowShelf, nil
	case "HIGHSHELF", "HIGH_SHELF", "HIGH-SHELF", "HS":
		return protocol.StageHighShelf, nil
	}
	if n, err := strconv.Atoi(s); err == nil {
		if n < 0 || n > int(protocol.StageHighShelf) {
			return 0, fmt.Errorf("unsupported stage type %d", n)
		}
		return protocol.StageType(n), nil
	}
	return 0, fmt.Errorf("unknown stage type %q", s)
}

// clickLatency finds the first significant transient in the input and output
// and returns the output-vs-input frame offset. It returns ok=false when the
// input has no clear transient (not a click file).
func clickLatency(inSamples, outSamples []int16) (frames int, ok bool) {
	inFrames := len(inSamples) / audio.TargetChannels
	outFrames := len(outSamples) / audio.TargetChannels
	if inFrames == 0 || outFrames == 0 {
		return 0, false
	}
	abs16 := func(v int16) int {
		if v < 0 {
			return -int(v)
		}
		return int(v)
	}
	peak := 0
	for i := range inFrames {
		l := abs16(inSamples[i*2])
		r := abs16(inSamples[i*2+1])
		if l > peak {
			peak = l
		}
		if r > peak {
			peak = r
		}
	}
	if peak < 500 {
		return 0, false
	}
	inThresh := peak / 2
	outThresh := peak / 4
	inIdx := -1
	for i := range inFrames {
		if abs16(inSamples[i*2]) >= inThresh || abs16(inSamples[i*2+1]) >= inThresh {
			inIdx = i
			break
		}
	}
	if inIdx < 0 {
		return 0, false
	}
	outIdx := -1
	for i := range outFrames {
		if abs16(outSamples[i*2]) >= outThresh || abs16(outSamples[i*2+1]) >= outThresh {
			outIdx = i
			break
		}
	}
	if outIdx < 0 {
		return 0, false
	}
	return outIdx - inIdx, true
}
