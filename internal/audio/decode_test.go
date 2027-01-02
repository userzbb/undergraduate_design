package audio

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"math"
	"testing"
)

// 100 ms 1 kHz stereo 44.1 kHz MP3 (32 kbps), generated with ffmpeg.
const testMP3Base64 = "SUQzBAAAAAAAI1RTU0UAAAAPAAADTGF2ZjYzLjE2LjEwMAAAAAAAAAAAAAAA//tQZAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAASW5mbwAAAA8AAAAFAAAC2gBtbW1tbW1tbW1tbW1tbW1tbW1tkpKSkpKSkpKSkpKSkpKSkpKSkpK2tra2tra2tra2tra2tra2tra2ttvb29vb29vb29vb29vb29vb29vb//////////////////////////8AAAAATGF2YzYzLjI0AAAAAAAAAAAAAAAAJAMGAAAAAAAAAtq4sIWOAAAAAAAAAAAAAAAAAAAAAP/7EGQAAAB6CdWFICAIAAANIKAAAQPgM1IZkoAAAAA0gwAAAHd3d33Siw7BWAuDcPz1BCVP9//65lbfSW9fZ4LLmGYaA8zn7AUC+HQa4VBXxEeVA/5G4H2RNUTFEuhhGAc1FSwSysBQ//sSZAqD8IUIWac0AAoAAA0g4AABAgQlOAAPgqAAADSAAAAEywIwRFTsgSUth6z1ixWAoy14wgnz2QAThhV7OqWVhU62cIEhTmU2IXOWyyohkZOw5ZgpJAN2qgi9jMsANkHgP1prQMC4//sQZByP8IIJTgAD4KoAAA0gAAABAdwlOAAPgqgAADSAAAAEGAEyo0MgVf9/HIlMZ9GaKAkl2V4nLDFjbqbQvC2uATEWcbyceAiIsBwqCvxEejMzdVaFAVjYUBcKAioSTEFNRTQuMKr/+xJkLoPweQlOgAHgqgAADSAAAAECACFilNGAKAAANIKAAASqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqr/+xBkQQABNg7UBmVAAAAADSDAAAABvCsgHDEAKAAANIOAAASqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqg=="

func wavHeader(format, channels, bits uint16, rate uint32, dataLen int) []byte {
	align := int(channels) * int(bits/8)
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+dataLen))
	b.WriteString("WAVE")
	b.WriteString("fmt ")
	binary.Write(&b, binary.LittleEndian, uint32(16))
	binary.Write(&b, binary.LittleEndian, format)
	binary.Write(&b, binary.LittleEndian, channels)
	binary.Write(&b, binary.LittleEndian, rate)
	binary.Write(&b, binary.LittleEndian, rate*uint32(align))
	binary.Write(&b, binary.LittleEndian, uint16(align))
	binary.Write(&b, binary.LittleEndian, bits)
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(dataLen))
	return b.Bytes()
}

func buildWAV(format, channels, bits uint16, rate uint32, payload []byte) []byte {
	out := wavHeader(format, channels, bits, rate, len(payload))
	return append(out, payload...)
}

func encodePayload(format, bits uint16, samples ...[]int32) []byte {
	// samples are per channel, equal length.
	var out bytes.Buffer
	n := 0
	if len(samples) > 0 {
		n = len(samples[0])
	}
	for i := range n {
		for _, ch := range samples {
			v := ch[i]
			if format == 3 {
				binary.Write(&out, binary.LittleEndian, math.Float32frombits(uint32(int32(v))))
				continue
			}
			switch bits {
			case 16:
				binary.Write(&out, binary.LittleEndian, int16(v))
			case 24:
				u := uint32(v)
				out.Write([]byte{byte(u), byte(u >> 8), byte(u >> 16)})
			case 32:
				binary.Write(&out, binary.LittleEndian, int32(v))
			}
		}
	}
	return out.Bytes()
}

func floatBits(f float32) int32 { return int32(math.Float32bits(f)) }

func TestParseWAVFormats(t *testing.T) {
	type tc struct {
		name     string
		format   uint16
		bits     uint16
		channels uint16
		rate     uint32
		payload  []byte
		wantL    float32
		wantR    float32
		frames   int
	}
	cases := []tc{
		{
			name: "pcm16 stereo 48k", format: 1, bits: 16, channels: 2, rate: 48000,
			// L = 0, 16384 ; R = -32768, 32767
			payload: encodePayload(1, 16, []int32{0, 16384}, []int32{-32768, 32767}),
			wantL:   0, wantR: -1.0, frames: 2,
		},
		{
			name: "pcm24 mono 44.1k", format: 1, bits: 24, channels: 1, rate: 44100,
			payload: encodePayload(1, 24, []int32{4194304, -8388608}), // 0.5, -1.0
			wantL:   0.5, wantR: -1.0, frames: 2,
		},
		{
			name: "pcm32 stereo 96k", format: 1, bits: 32, channels: 2, rate: 96000,
			payload: encodePayload(1, 32, []int32{1073741824, 2147483647}, []int32{-1073741824, 0}),
			wantL:   0.5, wantR: -0.5, frames: 2,
		},
		{
			name: "float32 stereo 48k", format: 3, bits: 32, channels: 2, rate: 48000,
			payload: encodePayload(3, 32,
				[]int32{floatBits(0.25), floatBits(-1.0)},
				[]int32{floatBits(-0.5), floatBits(0.75)}),
			wantL: 0.25, wantR: -0.5, frames: 2,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wav := buildWAV(c.format, c.channels, c.bits, c.rate, c.payload)
			pcm, err := ParseWAV(wav)
			if err != nil {
				t.Fatalf("ParseWAV: %v", err)
			}
			if pcm.SampleRate != int(c.rate) || pcm.Channels != int(c.channels) {
				t.Fatalf("format = rate %d ch %d, want %d/%d", pcm.SampleRate, pcm.Channels, c.rate, c.channels)
			}
			if pcm.Frames() != c.frames {
				t.Fatalf("frames = %d, want %d", pcm.Frames(), c.frames)
			}
			if math.Abs(float64(pcm.Samples[0]-c.wantL)) > 1e-5 {
				t.Fatalf("sample L0 = %v, want %v", pcm.Samples[0], c.wantL)
			}
			if math.Abs(float64(pcm.Samples[1]-c.wantR)) > 1e-5 {
				t.Fatalf("sample 1 = %v, want %v", pcm.Samples[1], c.wantR)
			}
		})
	}
}

func TestParseWAVRejectsInvalid(t *testing.T) {
	valid := buildWAV(1, 2, 16, 48000, encodePayload(1, 16, []int32{1, 2}, []int32{3, 4}))
	cases := []struct {
		name string
		data func() []byte
	}{
		{"too short", func() []byte { return []byte("RIFF") }},
		{"bad magic", func() []byte { d := append([]byte(nil), valid...); d[0] = 'X'; return d }},
		{"bad wave id", func() []byte { d := append([]byte(nil), valid...); d[8] = 'X'; return d }},
		{"missing data", func() []byte {
			d := wavHeader(1, 2, 16, 48000, 4)
			return d
		}},
		{"missing fmt", func() []byte {
			var b bytes.Buffer
			b.WriteString("RIFF")
			binary.Write(&b, binary.LittleEndian, uint32(4+8+4))
			b.WriteString("WAVE")
			b.WriteString("data")
			binary.Write(&b, binary.LittleEndian, uint32(4))
			binary.Write(&b, binary.LittleEndian, uint32(0))
			return b.Bytes()
		}},
		{"unsupported format", func() []byte { return buildWAV(2, 2, 16, 48000, encodePayload(1, 16, []int32{1}, []int32{2})) }},
		{"unsupported 8-bit", func() []byte { return buildWAV(1, 2, 8, 48000, []byte{1, 2, 3, 4}) }},
		{"unsupported float64", func() []byte { return buildWAV(3, 2, 64, 48000, make([]byte, 16)) }},
		{"three channels", func() []byte {
			payload := make([]byte, 6)
			return buildWAV(1, 3, 16, 48000, payload)
		}},
		{"zero sample rate", func() []byte {
			d := append([]byte(nil), valid...)
			binary.LittleEndian.PutUint32(d[24:28], 0)
			return d
		}},
		{"bad block align", func() []byte {
			d := append([]byte(nil), valid...)
			binary.LittleEndian.PutUint16(d[32:34], 2)
			return d
		}},
		{"empty data", func() []byte { return buildWAV(1, 2, 16, 48000, nil) }},
		{"truncated data", func() []byte {
			d := append([]byte(nil), valid...)
			return d[:len(d)-2]
		}},
		{"data not frame aligned", func() []byte {
			return buildWAV(1, 2, 16, 48000, []byte{1, 2, 3})
		}},
		{"nan float", func() []byte {
			payload := encodePayload(3, 32, []int32{int32(math.Float32bits(float32(math.NaN())))}, []int32{0})
			return buildWAV(3, 2, 32, 48000, payload)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := ParseWAV(c.data()); err == nil {
				t.Fatalf("ParseWAV(%s) succeeded, want error", c.name)
			}
		})
	}
}

func TestParseWAVExtensible(t *testing.T) {
	// WAVE_FORMAT_EXTENSIBLE wrapping PCM16 stereo.
	payload := encodePayload(1, 16, []int32{0, 16384}, []int32{0, -16384})
	var fmtChunk bytes.Buffer
	binary.Write(&fmtChunk, binary.LittleEndian, uint16(0xFFFE))
	binary.Write(&fmtChunk, binary.LittleEndian, uint16(2))
	binary.Write(&fmtChunk, binary.LittleEndian, uint32(48000))
	binary.Write(&fmtChunk, binary.LittleEndian, uint32(48000*4))
	binary.Write(&fmtChunk, binary.LittleEndian, uint16(4))
	binary.Write(&fmtChunk, binary.LittleEndian, uint16(16))
	binary.Write(&fmtChunk, binary.LittleEndian, uint16(22)) // cbSize
	binary.Write(&fmtChunk, binary.LittleEndian, uint16(16)) // valid bits
	binary.Write(&fmtChunk, binary.LittleEndian, uint32(3))  // channel mask
	guid := []byte{1, 0, 0, 0, 0, 0, 0x10, 0, 0x80, 0, 0, 0xAA, 0, 0x38, 0x9B, 0x71}
	fmtChunk.Write(guid)
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(4+8+fmtChunk.Len()+8+len(payload)))
	b.WriteString("WAVE")
	b.WriteString("fmt ")
	binary.Write(&b, binary.LittleEndian, uint32(fmtChunk.Len()))
	b.Write(fmtChunk.Bytes())
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(len(payload)))
	b.Write(payload)

	pcm, err := ParseWAV(b.Bytes())
	if err != nil {
		t.Fatalf("ParseWAV extensible: %v", err)
	}
	if pcm.Channels != 2 || pcm.SampleRate != 48000 || pcm.Frames() != 2 {
		t.Fatalf("unexpected format: %+v", pcm)
	}
}

func TestDecodeMP3(t *testing.T) {
	raw, err := base64.StdEncoding.DecodeString(testMP3Base64)
	if err != nil {
		t.Fatalf("base64: %v", err)
	}
	pcm, err := DecodeBytes("tone.mp3", raw)
	if err != nil {
		t.Fatalf("DecodeBytes mp3: %v", err)
	}
	if pcm.Format != "mp3" || pcm.SampleRate != 44100 || pcm.Channels != 2 {
		t.Fatalf("decoded format = %s rate %d ch %d", pcm.Format, pcm.SampleRate, pcm.Channels)
	}
	if pcm.Frames() < 441 { // at least 10 ms of audio
		t.Fatalf("mp3 frames = %d, want >= 441", pcm.Frames())
	}
	peak := float32(0)
	for _, s := range pcm.Samples {
		if s > peak {
			peak = s
		} else if -s > peak {
			peak = -s
		}
	}
	if peak < 0.05 {
		t.Fatalf("mp3 peak = %v, want audible tone", peak)
	}
	stereo := To48kStereo(pcm)
	wantFrames := int((int64(pcm.Frames())*48000 + 22050) / 44100)
	if len(stereo) != wantFrames*2 {
		t.Fatalf("48k samples = %d, want %d", len(stereo), wantFrames*2)
	}
	blocks := SplitBlocks(stereo)
	if len(blocks) != (wantFrames+239)/240 {
		t.Fatalf("blocks = %d", len(blocks))
	}
}

func TestResample48kPassthrough(t *testing.T) {
	samples := make([]float32, 500*2)
	for i := range samples {
		samples[i] = float32((i%200)-100) / 32768.0
	}
	src := &PCM{Format: "wav", SampleRate: 48000, Channels: 2, Samples: samples}
	out := To48kStereo(src)
	if len(out) != len(samples) {
		t.Fatalf("len = %d, want %d", len(out), len(samples))
	}
	for i := range samples {
		if out[i] != int16(math.Round(float64(samples[i])*32768)) {
			t.Fatalf("sample %d = %d", i, out[i])
		}
	}
}

func TestResample96k(t *testing.T) {
	const n = 480
	samples := make([]float32, n*2)
	for i := range n {
		samples[i*2] = float32(50*i) / 32768.0
		samples[i*2+1] = float32(-50*i) / 32768.0
	}
	src := &PCM{SampleRate: 96000, Channels: 2, Samples: samples}
	out := To48kStereo(src)
	if len(out) != 240*2 {
		t.Fatalf("out samples = %d, want %d", len(out), 240*2)
	}
	for i := range 240 {
		if out[i*2] != int16(100*i) {
			t.Fatalf("L[%d] = %d, want %d", i, out[i*2], 100*i)
		}
		if out[i*2+1] != int16(-100*i) {
			t.Fatalf("R[%d] = %d, want %d", i, out[i*2+1], -100*i)
		}
	}
}

func TestResample44k1(t *testing.T) {
	const n = 441
	samples := make([]float32, n*2)
	for i := range n {
		samples[i*2] = float32(10*i) / 32768.0
		samples[i*2+1] = float32(10*i) / 32768.0
	}
	src := &PCM{SampleRate: 44100, Channels: 2, Samples: samples}
	out := To48kStereo(src)
	if len(out) != 480*2 {
		t.Fatalf("out samples = %d, want %d", len(out), 480*2)
	}
	// out[1]: pos = 44100/48000 = 0.91875 -> lerp(0, 10) = 9.1875 -> 9
	if out[2] != 9 {
		t.Fatalf("out frame 1 = %d, want 9", out[2])
	}
	// last output index 479: pos = 440.81 -> clamped to last frame 4400
	if out[479*2] != 4400 {
		t.Fatalf("last frame = %d, want 4400", out[479*2])
	}
	if out[3] != out[2] {
		t.Fatalf("mono-duplicated channels differ: %d vs %d", out[2], out[3])
	}
}

func TestResampleMonoAndShort(t *testing.T) {
	src := &PCM{SampleRate: 48000, Channels: 1, Samples: []float32{0, 0.5, -0.5}}
	out := To48kStereo(src)
	if len(out) != 6 {
		t.Fatalf("len = %d, want 6", len(out))
	}
	want := []int16{0, 0, 16384, 16384, -16384, -16384}
	for i := range want {
		if out[i] != want[i] {
			t.Fatalf("out[%d] = %d, want %d", i, out[i], want[i])
		}
	}
	short := &PCM{SampleRate: 96000, Channels: 2, Samples: []float32{0.5, 0.5}}
	got := To48kStereo(short)
	if len(got) != 2 || got[0] != 16384 {
		t.Fatalf("short resample = %v", got)
	}
	if gotEmpty := To48kStereo(&PCM{SampleRate: 48000, Channels: 2}); gotEmpty != nil {
		t.Fatalf("empty resample = %v", gotEmpty)
	}
}

func TestSplitBlocks(t *testing.T) {
	if got := SplitBlocks(nil); got != nil {
		t.Fatalf("SplitBlocks(nil) = %v", got)
	}
	// 481 frames -> 3 blocks: 240, 240, 1 frame + zero padding.
	samples := make([]int16, 481*2)
	for i := range samples {
		samples[i] = int16(i)
	}
	blocks := SplitBlocks(samples)
	if len(blocks) != 3 {
		t.Fatalf("blocks = %d, want 3", len(blocks))
	}
	if len(blocks[0]) != BlockBytes {
		t.Fatalf("block size = %d", len(blocks[0]))
	}
	if got := int16(binary.LittleEndian.Uint16(blocks[0][0:2])); got != 0 {
		t.Fatalf("b0 L0 = %d", got)
	}
	if got := int16(binary.LittleEndian.Uint16(blocks[0][958:960])); got != 479 {
		t.Fatalf("b0 last sample = %d, want 479", got)
	}
	if got := int16(binary.LittleEndian.Uint16(blocks[1][0:2])); got != 480 {
		t.Fatalf("b1 L0 = %d, want 480", got)
	}
	if got := int16(binary.LittleEndian.Uint16(blocks[2][0:2])); got != 960 {
		t.Fatalf("b2 L0 = %d, want 960", got)
	}
	for _, b := range blocks[2][4:] {
		if b != 0 {
			t.Fatal("tail padding not zero")
		}
	}
	// Exact multiple -> no extra empty block.
	if got := SplitBlocks(make([]int16, 480*2)); len(got) != 2 {
		t.Fatalf("480-frame blocks = %d, want 2", len(got))
	}
}

func TestLoadBytesPipeline(t *testing.T) {
	// 44.1 kHz mono PCM16, 441 frames -> 480 frames at 48 kHz stereo.
	mono := make([]int32, 441)
	for i := range mono {
		mono[i] = int32(i * 10)
	}
	payload := encodePayload(1, 16, mono)
	wav := buildWAV(1, 1, 16, 44100, payload)
	loaded, err := LoadBytes("mono.wav", wav)
	if err != nil {
		t.Fatalf("LoadBytes: %v", err)
	}
	if loaded.Format != "wav" || loaded.SourceChannels != 1 || loaded.SourceSampleRate != 44100 {
		t.Fatalf("loaded = %+v", loaded)
	}
	if loaded.Frames() != 480 {
		t.Fatalf("48k frames = %d, want 480", loaded.Frames())
	}
	for i := range loaded.Frames() {
		if loaded.Stereo48k[i*2] != loaded.Stereo48k[i*2+1] {
			t.Fatalf("frame %d not mono-duplicated", i)
		}
	}
	if len(loaded.Blocks) != 2 {
		t.Fatalf("blocks = %d, want 2", len(loaded.Blocks))
	}
}

func TestLoadBytesErrors(t *testing.T) {
	if _, err := LoadBytes("empty.wav", nil); !errors.Is(err, ErrEmptyAudio) {
		t.Fatalf("empty wav err = %v, want ErrEmptyAudio", err)
	}
	if _, err := LoadBytes("bad.wav", []byte("not audio data at all")); err == nil {
		t.Fatal("corrupt wav decoded without error")
	}
	if _, err := LoadBytes("bad.mp3", []byte("not mp3 data at all")); err == nil {
		t.Fatal("corrupt mp3 decoded without error")
	}
}

func TestEncodeWAVRoundtrip(t *testing.T) {
	samples := make([]int16, 240*2)
	for i := range samples {
		samples[i] = int16((i*37)%40000 - 20000)
	}
	data, err := EncodeWAV(48000, 2, samples)
	if err != nil {
		t.Fatalf("EncodeWAV: %v", err)
	}
	pcm, err := ParseWAV(data)
	if err != nil {
		t.Fatalf("ParseWAV: %v", err)
	}
	got := To48kStereo(pcm)
	if len(got) != len(samples) {
		t.Fatalf("len = %d, want %d", len(got), len(samples))
	}
	for i := range samples {
		if got[i] != samples[i] {
			t.Fatalf("sample %d = %d, want %d", i, got[i], samples[i])
		}
	}
}

func TestS16LEBytes(t *testing.T) {
	b := S16LEBytes([]int16{1, -1})
	if len(b) != 4 || b[0] != 1 || b[1] != 0 || b[2] != 0xFF || b[3] != 0xFF {
		t.Fatalf("bytes = %v", b)
	}
}
