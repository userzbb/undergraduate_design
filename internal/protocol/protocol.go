// Package protocol implements the ZAS1 UDP wire format shared by the
// Windows client and the board daemon.
package protocol

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

const (
	Magic          = "ZAS1"
	HeaderSize     = 32
	MaxPacket      = HeaderSize + SpectrumSize
	AudioRate      = 48000
	AudioCh        = 2
	AudioFrames    = 240
	AudioBytes     = AudioFrames * AudioCh * 2
	BlockMillis    = 5
	ConfigSize     = 128
	AckSize        = 8
	ControlSize    = 4
	StatusSize     = 64
	SpectrumBins   = 512
	SpectrumSize   = 8 + SpectrumBins*2
	ASRPayloadSize = 1024
	ASRTextMax     = 1000
	PingSize       = 8
	PongSize       = 8
	ConfigVersion  = 1
	AckVersion     = 1
)

// PacketType values are part of the v1 protocol contract.
type PacketType uint8

const (
	TypeAudioPC2Board PacketType = 1
	TypeAudioBoard2PC PacketType = 2
	TypeConfig        PacketType = 3
	TypeAck           PacketType = 4
	TypeStatus        PacketType = 5
	TypeSpectrum      PacketType = 6
	// 7 is reserved (former KWS result, removed in favor of ASR)
	TypeControl   PacketType = 8
	TypePing      PacketType = 9
	TypePong      PacketType = 10
	TypeASRResult PacketType = 11
)

func (t PacketType) String() string {
	switch t {
	case TypeAudioPC2Board:
		return "AUDIO_PC2BOARD"
	case TypeAudioBoard2PC:
		return "AUDIO_BOARD2PC"
	case TypeConfig:
		return "CONFIG"
	case TypeAck:
		return "ACK"
	case TypeStatus:
		return "STATUS"
	case TypeSpectrum:
		return "SPECTRUM"
	case TypeASRResult:
		return "ASR_RESULT"
	case TypeControl:
		return "CONTROL"
	case TypePing:
		return "PING"
	case TypePong:
		return "PONG"
	default:
		return fmt.Sprintf("TYPE_%d", uint8(t))
	}
}

// ExpectedPayloadSize returns the fixed payload size for a known packet type.
func ExpectedPayloadSize(t PacketType) (int, bool) {
	switch t {
	case TypeAudioPC2Board, TypeAudioBoard2PC:
		return AudioBytes, true
	case TypeConfig:
		return ConfigSize, true
	case TypeAck:
		return AckSize, true
	case TypeStatus:
		return StatusSize, true
	case TypeSpectrum:
		return SpectrumSize, true
	case TypeASRResult:
		return ASRPayloadSize, true
	case TypeControl:
		return ControlSize, true
	case TypePing:
		return PingSize, true
	case TypePong:
		return PongSize, true
	default:
		return 0, false
	}
}

// Header is the 32-byte common ZAS1 header.
type Header struct {
	Type        PacketType
	Flags       uint8
	Session     uint32
	Seq         uint32
	TimestampMs uint32
	PayloadLen  uint32
}

// Encode writes the 32-byte header into dst. dst must be at least HeaderSize.
func (h Header) Encode(dst []byte) error {
	if len(dst) < HeaderSize {
		return fmt.Errorf("protocol: header buffer too small: %d", len(dst))
	}
	copy(dst[0:4], Magic)
	dst[4] = byte(h.Type)
	dst[5] = h.Flags
	binary.LittleEndian.PutUint16(dst[6:8], HeaderSize)
	binary.LittleEndian.PutUint32(dst[8:12], h.Session)
	binary.LittleEndian.PutUint32(dst[12:16], h.Seq)
	binary.LittleEndian.PutUint32(dst[16:20], h.TimestampMs)
	binary.LittleEndian.PutUint32(dst[20:24], h.PayloadLen)
	binary.LittleEndian.PutUint32(dst[24:28], 0)
	binary.LittleEndian.PutUint32(dst[28:32], 0)
	return nil
}

// DecodeHeader parses and validates a 32-byte header.
func DecodeHeader(src []byte) (Header, error) {
	if len(src) < HeaderSize {
		return Header{}, errors.New("protocol: short header")
	}
	if string(src[0:4]) != Magic {
		return Header{}, fmt.Errorf("protocol: bad magic %q", string(src[0:4]))
	}
	if got := binary.LittleEndian.Uint16(src[6:8]); got != HeaderSize {
		return Header{}, fmt.Errorf("protocol: bad header_len %d", got)
	}
	return Header{
		Type:        PacketType(src[4]),
		Flags:       src[5],
		Session:     binary.LittleEndian.Uint32(src[8:12]),
		Seq:         binary.LittleEndian.Uint32(src[12:16]),
		TimestampMs: binary.LittleEndian.Uint32(src[16:20]),
		PayloadLen:  binary.LittleEndian.Uint32(src[20:24]),
	}, nil
}

// EncodePacket builds a complete ZAS1 datagram. It validates the payload size
// for known packet types; unknown types are allowed only through EncodePacketRaw.
func EncodePacket(t PacketType, flags uint8, session, seq, timestampMs uint32, payload []byte) ([]byte, error) {
	if expected, ok := ExpectedPayloadSize(t); ok && len(payload) != expected {
		return nil, fmt.Errorf("protocol: %s payload length %d, want %d", t, len(payload), expected)
	}
	if len(payload)+HeaderSize > MaxPacket {
		return nil, fmt.Errorf("protocol: packet too large: %d", len(payload)+HeaderSize)
	}
	out := make([]byte, HeaderSize+len(payload))
	h := Header{Type: t, Flags: flags, Session: session, Seq: seq, TimestampMs: timestampMs, PayloadLen: uint32(len(payload))}
	if err := h.Encode(out); err != nil {
		return nil, err
	}
	copy(out[HeaderSize:], payload)
	return out, nil
}

// DecodePacket parses a complete datagram and returns a copy of payload.
func DecodePacket(buf []byte) (Header, []byte, error) {
	h, err := DecodeHeader(buf)
	if err != nil {
		return Header{}, nil, err
	}
	total := HeaderSize + int(h.PayloadLen)
	if h.PayloadLen > uint32(MaxPacket-HeaderSize) {
		return Header{}, nil, fmt.Errorf("protocol: payload too large: %d", h.PayloadLen)
	}
	if len(buf) != total {
		return Header{}, nil, fmt.Errorf("protocol: datagram length %d, header says %d", len(buf), total)
	}
	if expected, ok := ExpectedPayloadSize(h.Type); ok && int(h.PayloadLen) != expected {
		return Header{}, nil, fmt.Errorf("protocol: %s payload length %d, want %d", h.Type, h.PayloadLen, expected)
	}
	payload := make([]byte, h.PayloadLen)
	copy(payload, buf[HeaderSize:])
	return h, payload, nil
}

// ValidateAudioPayload checks the fixed PCM block length.
func ValidateAudioPayload(payload []byte) error {
	if len(payload) != AudioBytes {
		return fmt.Errorf("protocol: audio payload %d, want %d", len(payload), AudioBytes)
	}
	return nil
}

// Ping is the 8-byte PING payload.
type Ping struct {
	ClientMs uint32
}

func EncodePing(p Ping) []byte {
	b := make([]byte, PingSize)
	binary.LittleEndian.PutUint32(b[0:4], p.ClientMs)
	return b
}

func DecodePing(payload []byte) (Ping, error) {
	if len(payload) != PingSize {
		return Ping{}, fmt.Errorf("protocol: ping payload %d", len(payload))
	}
	return Ping{ClientMs: binary.LittleEndian.Uint32(payload[0:4])}, nil
}

// Pong is the 8-byte PONG payload.
type Pong struct {
	ClientMs uint32
	BoardMs  uint32
}

func EncodePong(p Pong) []byte {
	b := make([]byte, PongSize)
	binary.LittleEndian.PutUint32(b[0:4], p.ClientMs)
	binary.LittleEndian.PutUint32(b[4:8], p.BoardMs)
	return b
}

func DecodePong(payload []byte) (Pong, error) {
	if len(payload) != PongSize {
		return Pong{}, fmt.Errorf("protocol: pong payload %d", len(payload))
	}
	return Pong{
		ClientMs: binary.LittleEndian.Uint32(payload[0:4]),
		BoardMs:  binary.LittleEndian.Uint32(payload[4:8]),
	}, nil
}

// Control commands.
type ControlCmd uint8

const (
	CmdStart    ControlCmd = 1
	CmdStop     ControlCmd = 2
	CmdResetDSP ControlCmd = 3
)

// EncodeControl builds the 4-byte CONTROL payload.
func EncodeControl(cmd ControlCmd) ([]byte, error) {
	if cmd < CmdStart || cmd > CmdResetDSP {
		return nil, fmt.Errorf("protocol: unknown control cmd %d", cmd)
	}
	b := make([]byte, ControlSize)
	b[0] = byte(cmd)
	return b, nil
}

func DecodeControl(payload []byte) (ControlCmd, error) {
	if len(payload) != ControlSize {
		return 0, fmt.Errorf("protocol: control payload %d", len(payload))
	}
	cmd := ControlCmd(payload[0])
	if cmd < CmdStart || cmd > CmdResetDSP {
		return 0, fmt.Errorf("protocol: unknown control cmd %d", cmd)
	}
	return cmd, nil
}

// ACK status codes.
const (
	StatusOK             uint8 = 0
	StatusBadVersion     uint8 = 1
	StatusBadStages      uint8 = 2
	StatusBadParams      uint8 = 3
	StatusNoStream       uint8 = 4
	StatusNoNoiseProfile uint8 = 5
	StatusASRUnavailable uint8 = 6
)

// Ack is the 8-byte ACK payload.
type Ack struct {
	Version uint16
	RefType uint8
	Status  uint8
	RefSeq  uint32
}

func EncodeAck(a Ack) []byte {
	b := make([]byte, AckSize)
	binary.LittleEndian.PutUint16(b[0:2], a.Version)
	b[2] = a.RefType
	b[3] = a.Status
	binary.LittleEndian.PutUint32(b[4:8], a.RefSeq)
	return b
}

func DecodeAck(payload []byte) (Ack, error) {
	if len(payload) != AckSize {
		return Ack{}, fmt.Errorf("protocol: ack payload %d", len(payload))
	}
	a := Ack{
		Version: binary.LittleEndian.Uint16(payload[0:2]),
		RefType: payload[2],
		Status:  payload[3],
		RefSeq:  binary.LittleEndian.Uint32(payload[4:8]),
	}
	if a.Version != AckVersion {
		return Ack{}, fmt.Errorf("protocol: ack version %d", a.Version)
	}
	return a, nil
}

func AckStatusText(status uint8) string {
	switch status {
	case StatusOK:
		return "ok"
	case StatusBadVersion:
		return "unsupported config version"
	case StatusBadStages:
		return "invalid stage count"
	case StatusBadParams:
		return "invalid parameter"
	case StatusNoStream:
		return "no active stream"
	case StatusNoNoiseProfile:
		return "noise profile not learned"
	case StatusASRUnavailable:
		return "ASR service unavailable"
	default:
		return fmt.Sprintf("unknown error %d", status)
	}
}

// StatusCodes maps a validation error to the protocol ACK status code.
func StatusCode(err error) uint8 {
	if err == nil {
		return StatusOK
	}
	switch {
	case errors.Is(err, ErrBadVersion):
		return StatusBadVersion
	case errors.Is(err, ErrBadStages):
		return StatusBadStages
	case errors.Is(err, ErrBadParams):
		return StatusBadParams
	default:
		return StatusBadParams
	}
}

// finite32 reports whether f is neither NaN nor Inf.
func finite32(f float32) bool {
	return !math.IsNaN(float64(f)) && !math.IsInf(float64(f), 0)
}
