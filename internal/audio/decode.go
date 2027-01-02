// Package audio decodes WAV/MP3 sources into the fixed 48 kHz stereo S16LE
// stream used by the ZAS1 protocol and provides Windows playback via winmm.
package audio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hajimehoshi/go-mp3"

	"github.com/userzbb/undergraduate_design/internal/protocol"
)

const (
	TargetRate     = protocol.AudioRate
	TargetChannels = protocol.AudioCh
	FramesPerBlock = protocol.AudioFrames
	BlockBytes     = protocol.AudioBytes
)

var (
	ErrEmptyAudio          = errors.New("audio: empty input")
	ErrUnsupported         = errors.New("audio: unsupported format")
	ErrCorrupt             = errors.New("audio: corrupt data")
	ErrPlaybackUnsupported = errors.New("audio: playback is only supported on Windows")
	ErrFFmpegMissing       = errors.New("audio: ffmpeg not found on PATH (pure-Go decoding supports WAV/MP3 only)")
)

// Block is one 5 ms (240 frame) 48 kHz stereo S16LE audio block.
type Block [BlockBytes]byte

// PCM holds decoded samples normalized to [-1, 1] with full scale = 32768.
// Integer PCM sample -32768 maps to -1.0; +32767 maps to 32767/32768.
type PCM struct {
	Format     string
	SampleRate int
	Channels   int
	Samples    []float32 // interleaved, len == Frames*Channels
}

// Frames returns the number of sample frames in the PCM buffer.
func (p *PCM) Frames() int {
	if p == nil || p.Channels <= 0 {
		return 0
	}
	return len(p.Samples) / p.Channels
}

// Duration returns the source duration.
func (p *PCM) Duration() time.Duration {
	if p == nil || p.SampleRate <= 0 {
		return 0
	}
	return time.Duration(int64(p.Frames()) * int64(time.Second) / int64(p.SampleRate))
}

// Loaded is a fully decoded source converted to 48 kHz stereo S16LE and split
// into protocol-sized blocks.
type Loaded struct {
	Format           string
	Decoder          string // "go" (pure Go WAV/MP3) or "ffmpeg"
	SourceSampleRate int
	SourceChannels   int
	SourceFrames     int
	Stereo48k        []int16 // 48 kHz stereo interleaved
	Blocks           []Block
}

// Frames returns the number of 48 kHz stereo frames.
func (l *Loaded) Frames() int {
	if l == nil {
		return 0
	}
	return len(l.Stereo48k) / TargetChannels
}

// Duration returns the 48 kHz stereo duration.
func (l *Loaded) Duration() time.Duration {
	return time.Duration(int64(l.Frames()) * int64(time.Second) / TargetRate)
}

// LoadBytes decodes WAV or MP3 data and converts it to 48 kHz stereo blocks.
func LoadBytes(name string, data []byte) (*Loaded, error) {
	pcm, err := DecodeBytes(name, data)
	if err != nil {
		return nil, err
	}
	stereo := To48kStereo(pcm)
	return &Loaded{
		Format:           pcm.Format,
		Decoder:          "go",
		SourceSampleRate: pcm.SampleRate,
		SourceChannels:   pcm.Channels,
		SourceFrames:     pcm.Frames(),
		Stereo48k:        stereo,
		Blocks:           SplitBlocks(stereo),
	}, nil
}

// DecodeFile decodes a WAV or MP3 file into normalized PCM at its native rate.
func DecodeFile(path string) (*PCM, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return DecodeBytes(path, data)
}

// DecodeBytes decodes WAV or MP3 data into normalized PCM at its native rate.
// Content sniffing takes precedence over the file extension.
func DecodeBytes(name string, data []byte) (*PCM, error) {
	if len(data) == 0 {
		return nil, ErrEmptyAudio
	}
	if len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WAVE" {
		return ParseWAV(data)
	}
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".wav":
		return ParseWAV(data)
	case ".mp3":
		return DecodeMP3(data)
	default:
		// Unknown extension: attempt MP3 after the WAV sniff failed.
		return DecodeMP3(data)
	}
}

// ParseWAV parses a RIFF/WAVE buffer. Supported: PCM 16/24/32-bit and IEEE
// float32, mono or stereo. Malformed or unsupported files return an error.
func ParseWAV(data []byte) (*PCM, error) {
	if len(data) < 12 {
		return nil, fmt.Errorf("%w: wav too short (%d bytes)", ErrCorrupt, len(data))
	}
	if string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return nil, fmt.Errorf("%w: not a RIFF/WAVE file", ErrCorrupt)
	}

	var (
		haveFmt    bool
		haveData   bool
		formatTag  uint16
		channels   uint16
		sampleRate uint32
		blockAlign uint16
		bits       uint16
		audioData  []byte
	)

	off := 12
	for off+8 <= len(data) {
		id := string(data[off : off+4])
		size := binary.LittleEndian.Uint32(data[off+4 : off+8])
		off += 8
		if uint64(off)+uint64(size) > uint64(len(data)) {
			return nil, fmt.Errorf("%w: chunk %q truncated", ErrCorrupt, id)
		}
		chunk := data[off : off+int(size)]
		switch id {
		case "fmt ":
			if len(chunk) < 16 {
				return nil, fmt.Errorf("%w: fmt chunk too short (%d)", ErrCorrupt, len(chunk))
			}
			formatTag = binary.LittleEndian.Uint16(chunk[0:2])
			channels = binary.LittleEndian.Uint16(chunk[2:4])
			sampleRate = binary.LittleEndian.Uint32(chunk[4:8])
			blockAlign = binary.LittleEndian.Uint16(chunk[12:14])
			bits = binary.LittleEndian.Uint16(chunk[14:16])
			if formatTag == 0xFFFE { // WAVE_FORMAT_EXTENSIBLE
				if len(chunk) < 40 {
					return nil, fmt.Errorf("%w: extensible fmt chunk too short (%d)", ErrCorrupt, len(chunk))
				}
				if binary.LittleEndian.Uint16(chunk[16:18]) < 22 {
					return nil, fmt.Errorf("%w: bad extensible fmt size", ErrCorrupt)
				}
				formatTag = binary.LittleEndian.Uint16(chunk[24:26])
				if formatTag != 1 && formatTag != 3 {
					return nil, fmt.Errorf("%w: extensible subformat 0x%04x", ErrUnsupported, formatTag)
				}
			}
			haveFmt = true
		case "data":
			audioData = chunk
			haveData = true
		}
		off += int(size)
		if size%2 == 1 {
			off++
		}
	}

	if !haveFmt {
		return nil, fmt.Errorf("%w: missing fmt chunk", ErrCorrupt)
	}
	if !haveData {
		return nil, fmt.Errorf("%w: missing data chunk", ErrCorrupt)
	}
	if channels != 1 && channels != 2 {
		return nil, fmt.Errorf("%w: %d channels", ErrUnsupported, channels)
	}
	if sampleRate == 0 || sampleRate > 384000 {
		return nil, fmt.Errorf("%w: sample rate %d", ErrUnsupported, sampleRate)
	}
	if formatTag != 1 && formatTag != 3 {
		return nil, fmt.Errorf("%w: wav format 0x%04x", ErrUnsupported, formatTag)
	}
	if formatTag == 3 && bits != 32 {
		return nil, fmt.Errorf("%w: float wav must be 32-bit, got %d", ErrUnsupported, bits)
	}
	if formatTag == 1 && bits != 16 && bits != 24 && bits != 32 {
		return nil, fmt.Errorf("%w: pcm wav %d-bit", ErrUnsupported, bits)
	}
	wantAlign := int(channels) * int(bits/8)
	if int(blockAlign) != wantAlign {
		return nil, fmt.Errorf("%w: block align %d, want %d", ErrCorrupt, blockAlign, wantAlign)
	}
	if len(audioData) == 0 {
		return nil, fmt.Errorf("%w: wav has no audio data", ErrEmptyAudio)
	}
	if len(audioData)%wantAlign != 0 {
		return nil, fmt.Errorf("%w: data size %d not a multiple of block align %d", ErrCorrupt, len(audioData), wantAlign)
	}

	frames := len(audioData) / wantAlign
	samples := make([]float32, frames*int(channels))
	isFloat := formatTag == 3
	bytesPerSample := int(bits / 8)
	for f := 0; f < frames; f++ {
		base := f * wantAlign
		for c := 0; c < int(channels); c++ {
			raw := audioData[base+c*bytesPerSample : base+(c+1)*bytesPerSample]
			var v float32
			switch {
			case isFloat:
				fv := math.Float32frombits(binary.LittleEndian.Uint32(raw))
				if math.IsNaN(float64(fv)) || math.IsInf(float64(fv), 0) {
					return nil, fmt.Errorf("%w: non-finite float sample at frame %d", ErrCorrupt, f)
				}
				v = fv
			case bits == 16:
				v = float32(int16(binary.LittleEndian.Uint16(raw))) / 32768.0
			case bits == 24:
				u := uint32(raw[0]) | uint32(raw[1])<<8 | uint32(raw[2])<<16
				if u&0x800000 != 0 {
					u |= 0xFF000000
				}
				v = float32(int32(u)) / 8388608.0
			case bits == 32:
				v = float32(int32(binary.LittleEndian.Uint32(raw))) / 2147483648.0
			}
			samples[f*int(channels)+c] = v
		}
	}

	return &PCM{
		Format:     "wav",
		SampleRate: int(sampleRate),
		Channels:   int(channels),
		Samples:    samples,
	}, nil
}

// DecodeMP3 decodes MP3 data using go-mp3. The decoder always yields 16-bit
// stereo PCM at the stream's native sample rate.
func DecodeMP3(data []byte) (*PCM, error) {
	if len(data) == 0 {
		return nil, ErrEmptyAudio
	}
	dec, err := mp3.NewDecoder(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: mp3: %v", ErrCorrupt, err)
	}
	rate := dec.SampleRate()
	if rate <= 0 || rate > 384000 {
		return nil, fmt.Errorf("%w: mp3 sample rate %d", ErrUnsupported, rate)
	}
	raw, err := io.ReadAll(dec)
	if err != nil {
		return nil, fmt.Errorf("%w: mp3 decode: %v", ErrCorrupt, err)
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("%w: mp3 has no audio frames", ErrEmptyAudio)
	}
	if len(raw)%4 != 0 {
		return nil, fmt.Errorf("%w: mp3 decoded %d bytes, not frame aligned", ErrCorrupt, len(raw))
	}
	frames := len(raw) / 4
	samples := make([]float32, frames*2)
	for i := 0; i < frames*2; i++ {
		s := int16(binary.LittleEndian.Uint16(raw[i*2 : i*2+2]))
		samples[i] = float32(s) / 32768.0
	}
	return &PCM{
		Format:     "mp3",
		SampleRate: rate,
		Channels:   2,
		Samples:    samples,
	}, nil
}

// To48kStereo resamples any mono/stereo source to 48 kHz stereo S16LE with
// linear interpolation. Integer and float sources are already normalized.
func To48kStereo(src *PCM) []int16 {
	if src == nil || src.SampleRate <= 0 || (src.Channels != 1 && src.Channels != 2) {
		return nil
	}
	inFrames := src.Frames()
	if inFrames == 0 {
		return nil
	}
	outFrames := int((int64(inFrames)*int64(TargetRate) + int64(src.SampleRate)/2) / int64(src.SampleRate))
	if outFrames < 1 {
		outFrames = 1
	}
	out := make([]int16, outFrames*TargetChannels)
	ch := src.Channels
	samples := src.Samples

	if src.SampleRate == TargetRate {
		if ch == 1 {
			for i := 0; i < inFrames; i++ {
				v := toS16(samples[i])
				out[i*2] = v
				out[i*2+1] = v
			}
		} else {
			for i := 0; i < inFrames*2; i++ {
				out[i] = toS16(samples[i])
			}
		}
		return out
	}

	step := float64(src.SampleRate) / float64(TargetRate)
	for i := 0; i < outFrames; i++ {
		pos := float64(i) * step
		i0 := int(pos)
		if i0 >= inFrames {
			i0 = inFrames - 1
		}
		frac := pos - float64(i0)
		if frac < 0 {
			frac = 0
		}
		i1 := i0 + 1
		if i1 >= inFrames {
			i1 = inFrames - 1
		}
		var l, r float32
		if ch == 1 {
			l = lerp(samples[i0], samples[i1], frac)
			r = l
		} else {
			l = lerp(samples[i0*2], samples[i1*2], frac)
			r = lerp(samples[i0*2+1], samples[i1*2+1], frac)
		}
		out[i*2] = toS16(l)
		out[i*2+1] = toS16(r)
	}
	return out
}

func lerp(a, b float32, t float64) float32 {
	return a + (b-a)*float32(t)
}

func toS16(v float32) int16 {
	if math.IsNaN(float64(v)) {
		return 0
	}
	f := math.Round(float64(v) * 32768.0)
	if f > 32767 {
		return 32767
	}
	if f < -32768 {
		return -32768
	}
	return int16(f)
}

// SplitBlocks splits 48 kHz stereo S16LE samples into 240-frame (960 B)
// blocks. The final partial block is zero-padded.
func SplitBlocks(samples []int16) []Block {
	frames := len(samples) / TargetChannels
	if frames == 0 {
		return nil
	}
	nBlocks := (frames + FramesPerBlock - 1) / FramesPerBlock
	blocks := make([]Block, nBlocks)
	for bi := 0; bi < nBlocks; bi++ {
		start := bi * FramesPerBlock
		end := start + FramesPerBlock
		if end > frames {
			end = frames
		}
		var b Block
		for f := start; f < end; f++ {
			off := (f - start) * 4
			binary.LittleEndian.PutUint16(b[off:off+2], uint16(samples[f*2]))
			binary.LittleEndian.PutUint16(b[off+2:off+4], uint16(samples[f*2+1]))
		}
		blocks[bi] = b
	}
	return blocks
}

// EncodeWAV builds a standard 16-bit PCM RIFF/WAVE file from interleaved samples.
func EncodeWAV(sampleRate, channels int, samples []int16) ([]byte, error) {
	if channels != 1 && channels != 2 {
		return nil, fmt.Errorf("audio: unsupported channel count %d", channels)
	}
	if sampleRate <= 0 {
		return nil, fmt.Errorf("audio: invalid sample rate %d", sampleRate)
	}
	dataSize := len(samples) * 2
	out := make([]byte, 44+dataSize)
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], uint32(36+dataSize))
	copy(out[8:12], "WAVE")
	copy(out[12:16], "fmt ")
	binary.LittleEndian.PutUint32(out[16:20], 16)
	binary.LittleEndian.PutUint16(out[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(out[22:24], uint16(channels))
	binary.LittleEndian.PutUint32(out[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(out[28:32], uint32(sampleRate*channels*2))
	binary.LittleEndian.PutUint16(out[32:34], uint16(channels*2))
	binary.LittleEndian.PutUint16(out[34:36], 16)
	copy(out[36:40], "data")
	binary.LittleEndian.PutUint32(out[40:44], uint32(dataSize))
	for i, s := range samples {
		binary.LittleEndian.PutUint16(out[44+i*2:46+i*2], uint16(s))
	}
	return out, nil
}

// WriteWAVFile writes interleaved 16-bit PCM samples as a RIFF/WAVE file.
func WriteWAVFile(path string, sampleRate, channels int, samples []int16) error {
	data, err := EncodeWAV(sampleRate, channels, samples)
	if err != nil {
		return err
	}
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, data, 0o644)
}

// S16LEBytes converts interleaved int16 samples to little-endian bytes.
func S16LEBytes(samples []int16) []byte {
	out := make([]byte, len(samples)*2)
	for i, s := range samples {
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], uint16(s))
	}
	return out
}
