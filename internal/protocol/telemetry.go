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
	FlagKWSReady      uint32 = 1 << 3
	FlagStreamActive  uint32 = 1 << 4
	FlagDenoiseActive uint32 = 1 << 5
	FlagVocalActive   uint32 = 1 << 6
	FlagKWSActive     uint32 = 1 << 7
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

// KWS labels are fixed by the contract.
var KWSLabels = [KWSClasses]string{
	"yes", "no", "up", "down", "left", "right", "on", "off", "stop", "go", "unknown",
}

// KWSResult is the 24-byte KWS_RESULT payload.
type KWSResult struct {
	SampleIndex   uint32
	Label         uint8
	Confidence    uint8
	VAD           bool
	Probabilities [KWSClasses]uint8
}

func EncodeKWS(r KWSResult) ([]byte, error) {
	if r.Label >= KWSClasses {
		return nil, fmt.Errorf("protocol: kws label %d", r.Label)
	}
	if r.Confidence > 100 {
		return nil, fmt.Errorf("protocol: kws confidence %d", r.Confidence)
	}
	b := make([]byte, KWSSize)
	binary.LittleEndian.PutUint32(b[0:4], r.SampleIndex)
	b[4] = r.Label
	b[5] = r.Confidence
	if r.VAD {
		b[6] = 1
	}
	copy(b[8:19], r.Probabilities[:])
	return b, nil
}

func DecodeKWS(payload []byte) (KWSResult, error) {
	if len(payload) != KWSSize {
		return KWSResult{}, fmt.Errorf("protocol: kws payload %d", len(payload))
	}
	r := KWSResult{
		SampleIndex: binary.LittleEndian.Uint32(payload[0:4]),
		Label:       payload[4],
		Confidence:  payload[5],
		VAD:         payload[6] != 0,
	}
	if r.Label >= KWSClasses {
		return KWSResult{}, fmt.Errorf("protocol: kws label %d", r.Label)
	}
	if r.Confidence > 100 {
		return KWSResult{}, fmt.Errorf("protocol: kws confidence %d", r.Confidence)
	}
	if payload[7] != 0 {
		return KWSResult{}, fmt.Errorf("protocol: kws reserved=%d", payload[7])
	}
	copy(r.Probabilities[:], payload[8:19])
	for _, v := range payload[19:24] {
		if v != 0 {
			return KWSResult{}, fmt.Errorf("protocol: kws reserved2 nonzero")
		}
	}
	return r, nil
}
