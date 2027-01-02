package protocol

import (
	"encoding/binary"
	"fmt"
)

// StatusFlags bit positions in Status.Flags.
const (
	FlagPLReady       uint32 = 1 << 0
	FlagNoiseReady    uint32 = 1 << 1
	FlagNoiseLearning uint32 = 1 << 2
	FlagASRReady      uint32 = 1 << 3
	FlagStreamActive  uint32 = 1 << 4
	FlagDenoiseActive uint32 = 1 << 5
	FlagVocalActive   uint32 = 1 << 6
	FlagASRActive     uint32 = 1 << 7
	// FlagHWReady reports that the board hardware DSP probe succeeded
	// (audio_dsp ID/VERSION + AXI DMA + coherent DMA buffer).
	FlagHWReady uint32 = 1 << 8
	// FlagHWActive reports that the current stream is processed by the
	// hardware DSP path; cleared on CPU fallback.
	FlagHWActive uint32 = 1 << 9
)

// Status is the 64-byte STATUS payload.
type Status struct {
	UptimeMs        uint32
	Session         uint32
	RxAudioPackets  uint32
	RxLost          uint32
	RxReordered     uint32
	TxAudioPackets  uint32
	TxDropped       uint32
	ProcessingUsAvg uint32
	ProcessingUsMax uint32
	ClippedSamples  uint32
	Flags           uint32
	ConfigSeq       uint32
	ModelVersion    uint32
	Reserved        [3]uint32
}

func (s Status) HasFlag(flag uint32) bool { return s.Flags&flag != 0 }

// EncodeStatus serializes Status into exactly 64 bytes.
func EncodeStatus(s Status) []byte {
	b := make([]byte, StatusSize)
	le := binary.LittleEndian
	le.PutUint32(b[0:4], s.UptimeMs)
	le.PutUint32(b[4:8], s.Session)
	le.PutUint32(b[8:12], s.RxAudioPackets)
	le.PutUint32(b[12:16], s.RxLost)
	le.PutUint32(b[16:20], s.RxReordered)
	le.PutUint32(b[20:24], s.TxAudioPackets)
	le.PutUint32(b[24:28], s.TxDropped)
	le.PutUint32(b[28:32], s.ProcessingUsAvg)
	le.PutUint32(b[32:36], s.ProcessingUsMax)
	le.PutUint32(b[36:40], s.ClippedSamples)
	le.PutUint32(b[40:44], s.Flags)
	le.PutUint32(b[44:48], s.ConfigSeq)
	le.PutUint32(b[48:52], s.ModelVersion)
	for i := 0; i < 3; i++ {
		le.PutUint32(b[52+i*4:56+i*4], s.Reserved[i])
	}
	return b
}

func DecodeStatus(payload []byte) (Status, error) {
	if len(payload) != StatusSize {
		return Status{}, fmt.Errorf("protocol: status payload %d", len(payload))
	}
	le := binary.LittleEndian
	s := Status{
		UptimeMs:        le.Uint32(payload[0:4]),
		Session:         le.Uint32(payload[4:8]),
		RxAudioPackets:  le.Uint32(payload[8:12]),
		RxLost:          le.Uint32(payload[12:16]),
		RxReordered:     le.Uint32(payload[16:20]),
		TxAudioPackets:  le.Uint32(payload[20:24]),
		TxDropped:       le.Uint32(payload[24:28]),
		ProcessingUsAvg: le.Uint32(payload[28:32]),
		ProcessingUsMax: le.Uint32(payload[32:36]),
		ClippedSamples:  le.Uint32(payload[36:40]),
		Flags:           le.Uint32(payload[40:44]),
		ConfigSeq:       le.Uint32(payload[44:48]),
		ModelVersion:    le.Uint32(payload[48:52]),
	}
	for i := 0; i < 3; i++ {
		s.Reserved[i] = le.Uint32(payload[52+i*4 : 56+i*4])
	}
	return s, nil
}

// EncodeSpectrum serializes the 512 magnitude bins into 1032 bytes.
func EncodeSpectrum(sampleIndex uint32, mags []uint16) ([]byte, error) {
	if len(mags) != SpectrumBins {
		return nil, fmt.Errorf("protocol: spectrum bins %d, want %d", len(mags), SpectrumBins)
	}
	b := make([]byte, SpectrumSize)
	le := binary.LittleEndian
	le.PutUint32(b[0:4], sampleIndex)
	le.PutUint16(b[4:6], SpectrumBins)
	le.PutUint16(b[6:8], 0)
	for i, m := range mags {
		le.PutUint16(b[8+i*2:10+i*2], m)
	}
	return b, nil
}

func DecodeSpectrum(payload []byte) (uint32, []uint16, error) {
	if len(payload) != SpectrumSize {
		return 0, nil, fmt.Errorf("protocol: spectrum payload %d", len(payload))
	}
	le := binary.LittleEndian
	if got := le.Uint16(payload[4:6]); got != SpectrumBins {
		return 0, nil, fmt.Errorf("protocol: spectrum bins %d, want %d", got, SpectrumBins)
	}
	if got := le.Uint16(payload[6:8]); got != 0 {
		return 0, nil, fmt.Errorf("protocol: spectrum reserved=%d", got)
	}
	mags := make([]uint16, SpectrumBins)
	for i := range mags {
		mags[i] = le.Uint16(payload[8+i*2 : 10+i*2])
	}
	return le.Uint32(payload[0:4]), mags, nil
}

// ASR result statuses and flags.
const (
	ASRStatusOK    uint8 = 0
	ASRStatusError uint8 = 1
	ASRStatusEmpty uint8 = 2
	ASRFlagFinal   uint8 = 1
)

// ASRResult is the 1024-byte ASR_RESULT payload carrying one subtitle window.
type ASRResult struct {
	ResultSeq     uint32
	WindowStartMs uint32
	WindowEndMs   uint32
	TextLen       uint16
	Status        uint8
	Flags         uint8
	Language      [8]byte
	Text          string
}

func EncodeASR(r ASRResult) ([]byte, error) {
	if len(r.Text) > ASRTextMax {
		return nil, fmt.Errorf("protocol: asr text length %d", len(r.Text))
	}
	text := []byte(r.Text)
	if len(text) > ASRTextMax {
		return nil, fmt.Errorf("protocol: asr text length %d", len(text))
	}
	lang := r.Language[:]
	for i, b := range lang {
		if b == 0 {
			break
		}
		if b < 0x20 || b > 0x7e {
			return nil, fmt.Errorf("protocol: asr language byte %d", b)
		}
		lang[i] = b
	}
	b := make([]byte, ASRPayloadSize)
	le := binary.LittleEndian
	le.PutUint32(b[0:4], r.ResultSeq)
	le.PutUint32(b[4:8], r.WindowStartMs)
	le.PutUint32(b[8:12], r.WindowEndMs)
	le.PutUint16(b[12:14], uint16(len(text)))
	b[14] = r.Status
	b[15] = r.Flags
	copy(b[16:24], r.Language[:])
	copy(b[24:24+len(text)], text)
	return b, nil
}

func DecodeASR(payload []byte) (ASRResult, error) {
	if len(payload) != ASRPayloadSize {
		return ASRResult{}, fmt.Errorf("protocol: asr payload %d", len(payload))
	}
	le := binary.LittleEndian
	n := int(le.Uint16(payload[12:14]))
	if n > ASRTextMax {
		return ASRResult{}, fmt.Errorf("protocol: asr text length %d", n)
	}
	r := ASRResult{
		ResultSeq:     le.Uint32(payload[0:4]),
		WindowStartMs: le.Uint32(payload[4:8]),
		WindowEndMs:   le.Uint32(payload[8:12]),
		TextLen:       uint16(n),
		Status:        payload[14],
		Flags:         payload[15],
	}
	copy(r.Language[:], payload[16:24])
	for i, b := range r.Language {
		if b == 0 {
			break
		}
		if b < 0x20 || b > 0x7e {
			return ASRResult{}, fmt.Errorf("protocol: asr language byte %d", b)
		}
		_ = i
	}
	r.Text = string(payload[24 : 24+n])
	return r, nil
}
