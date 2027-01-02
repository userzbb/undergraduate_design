package audio

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// FFmpegAvailable reports whether an ffmpeg executable is on PATH.
func FFmpegAvailable() bool {
	_, err := exec.LookPath("ffmpeg")
	return err == nil
}

// LoadFile decodes a supported audio file into 48 kHz stereo S16LE blocks.
//
// Pure-Go decoding handles WAV and MP3. Other formats (FLAC, OGG, AAC, M4A,
// Opus, ...) are decoded through the ffmpeg CLI to raw 48 kHz stereo S16LE.
// If pure-Go decoding fails for a WAV/MP3-like file and ffmpeg is available,
// ffmpeg is tried as a fallback.
func LoadFile(path string) (*Loaded, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%w: %q is a directory", ErrUnsupported, path)
	}
	ext := strings.ToLower(filepath.Ext(path))

	sniff, _ := readSniff(path, 12)
	isWAV := len(sniff) >= 12 && string(sniff[0:4]) == "RIFF" && string(sniff[8:12]) == "WAVE"
	pureGo := isWAV || ext == ".wav" || ext == ".mp3"

	if pureGo {
		loaded, goErr := loadFilePureGo(path)
		if goErr == nil {
			return loaded, nil
		}
		if FFmpegAvailable() {
			if loaded, ffErr := loadFileFFmpeg(path, ext); ffErr == nil {
				return loaded, nil
			}
			return nil, goErr
		}
		if ext == ".wav" || isWAV {
			return nil, goErr
		}
		// MP3-like file that pure Go could not decode and no ffmpeg available.
		return nil, fmt.Errorf("%w: %v", ErrFFmpegMissing, goErr)
	}

	if !FFmpegAvailable() {
		name := strings.TrimPrefix(ext, ".")
		if name == "" {
			name = "unknown"
		}
		return nil, fmt.Errorf("%w: cannot decode .%s without ffmpeg", ErrFFmpegMissing, name)
	}
	return loadFileFFmpeg(path, ext)
}

func loadFilePureGo(path string) (*Loaded, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return LoadBytes(path, data)
}

func readSniff(path string, n int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, n)
	k, err := f.Read(buf)
	if err != nil && k == 0 {
		return nil, err
	}
	return buf[:k], nil
}

func loadFileFFmpeg(path, ext string) (*Loaded, error) {
	cmd := exec.Command("ffmpeg", "-v", "error", "-i", path, "-f", "s16le", "-ac", "2", "-ar", "48000", "-")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, ErrFFmpegMissing
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("%w: ffmpeg decode failed: %s", ErrCorrupt, msg)
	}
	out := stdout.Bytes()
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: ffmpeg produced no audio", ErrEmptyAudio)
	}
	if len(out)%4 != 0 {
		return nil, fmt.Errorf("%w: ffmpeg output %d bytes is not stereo S16LE aligned", ErrCorrupt, len(out))
	}
	frames := len(out) / 4
	samples := make([]int16, frames*2)
	for i := range samples {
		samples[i] = int16(binary.LittleEndian.Uint16(out[i*2 : i*2+2]))
	}
	format := strings.TrimPrefix(strings.ToLower(ext), ".")
	if format == "" {
		format = "audio"
	}
	srcRate, srcChannels := probeFFprobe(path)
	return &Loaded{
		Format:           format,
		Decoder:          "ffmpeg",
		SourceSampleRate: srcRate,
		SourceChannels:   srcChannels,
		SourceFrames:     frames,
		Stereo48k:        samples,
		Blocks:           SplitBlocks(samples),
	}, nil
}

// probeFFprobe returns the source sample rate and channel count when ffprobe is
// available; failures are non-fatal (0, 0).
func probeFFprobe(path string) (int, int) {
	cmd := exec.Command("ffprobe", "-v", "error", "-select_streams", "a:0",
		"-show_entries", "stream=sample_rate,channels", "-of", "json", path)
	out, err := cmd.Output()
	if err != nil {
		return 0, 0
	}
	var parsed struct {
		Streams []struct {
			SampleRate string `json:"sample_rate"`
			Channels   int    `json:"channels"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil || len(parsed.Streams) == 0 {
		return 0, 0
	}
	rate, _ := strconv.Atoi(parsed.Streams[0].SampleRate)
	return rate, parsed.Streams[0].Channels
}
