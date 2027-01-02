package audio

import (
	"encoding/base64"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func writeToneWAV(t *testing.T, dir, name string, rate int) string {
	t.Helper()
	frames := rate / 5 // 200 ms
	samples := make([]int16, frames*2)
	for i := range frames {
		v := int16(16000 * math.Sin(2*math.Pi*440*float64(i)/float64(rate)))
		samples[i*2] = v
		samples[i*2+1] = v
	}
	data, err := EncodeWAV(rate, 2, samples)
	if err != nil {
		t.Fatalf("EncodeWAV: %v", err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write wav: %v", err)
	}
	return path
}

func TestFFmpegFormats(t *testing.T) {
	if !FFmpegAvailable() {
		t.Skip("ffmpeg not on PATH; multi-format decode smoke test skipped")
	}
	dir := t.TempDir()
	src48 := writeToneWAV(t, dir, "tone48.wav", 48000)
	src44 := writeToneWAV(t, dir, "tone44.wav", 44100)

	cases := []struct {
		ext     string
		src     string
		codec   string
		rate    int
		wantMin int
	}{
		{".flac", src48, "flac", 48000, 4800},
		{".ogg", src48, "libvorbis", 48000, 4800},
		{".m4a", src48, "aac", 48000, 4800},
		{".aac", src48, "aac", 48000, 4800},
		{".opus", src48, "libopus", 48000, 4800},
		{".flac", src44, "flac", 44100, 4800},
	}
	for _, c := range cases {
		out := filepath.Join(dir, "tone"+c.ext)
		cmd := exec.Command("ffmpeg", "-v", "error", "-y", "-i", c.src, "-c:a", c.codec, out)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg encode %s (%s): %v: %s", c.ext, c.codec, err, string(b))
		}
		loaded, err := LoadFile(out)
		if err != nil {
			t.Fatalf("LoadFile(%s): %v", c.ext, err)
		}
		if loaded.Decoder != "ffmpeg" {
			t.Fatalf("%s decoder = %q, want ffmpeg", c.ext, loaded.Decoder)
		}
		if loaded.Format != c.ext[1:] {
			t.Fatalf("%s format = %q", c.ext, loaded.Format)
		}
		if loaded.SourceChannels != 2 {
			t.Fatalf("%s source channels = %d, want 2", c.ext, loaded.SourceChannels)
		}
		if loaded.SourceSampleRate != 0 && loaded.SourceSampleRate != c.rate {
			t.Fatalf("%s source rate = %d, want %d", c.ext, loaded.SourceSampleRate, c.rate)
		}
		if loaded.Frames() < c.wantMin || loaded.Frames() > 48000 {
			t.Fatalf("%s frames = %d", c.ext, loaded.Frames())
		}
		if len(loaded.Blocks) != (loaded.Frames()+FramesPerBlock-1)/FramesPerBlock {
			t.Fatalf("%s block count = %d", c.ext, len(loaded.Blocks))
		}
		peak := int16(0)
		for _, s := range loaded.Stereo48k {
			if s > peak {
				peak = s
			}
		}
		if peak < 1000 {
			t.Fatalf("%s decoded peak = %d, want audible tone", c.ext, peak)
		}
	}
}

func TestFFmpegUnicodePath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "中文 目录")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	wavPath := writeToneWAV(t, dir, "测试 音频.wav", 48000)
	loaded, err := LoadFile(wavPath)
	if err != nil {
		t.Fatalf("LoadFile unicode wav: %v", err)
	}
	if loaded.Decoder != "go" || loaded.Frames() == 0 {
		t.Fatalf("unicode wav loaded = %+v", loaded)
	}
	if !FFmpegAvailable() {
		t.Skip("ffmpeg not on PATH; unicode ffmpeg smoke test skipped")
	}
	flacPath := filepath.Join(dir, "中文 歌曲.flac")
	cmd := exec.Command("ffmpeg", "-v", "error", "-y", "-i", wavPath, "-c:a", "flac", flacPath)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg flac unicode: %v: %s", err, string(b))
	}
	loaded, err = LoadFile(flacPath)
	if err != nil {
		t.Fatalf("LoadFile unicode flac: %v", err)
	}
	if loaded.Decoder != "ffmpeg" || len(loaded.Blocks) == 0 {
		t.Fatalf("unicode flac loaded = %+v", loaded)
	}
}

func TestMissingFFmpegError(t *testing.T) {
	emptyDir := t.TempDir()
	t.Setenv("PATH", emptyDir)

	// WAV and MP3 still decode with the pure-Go fallback.
	dir := t.TempDir()
	wavPath := writeToneWAV(t, dir, "tone.wav", 48000)
	if loaded, err := LoadFile(wavPath); err != nil || loaded.Decoder != "go" {
		t.Fatalf("pure-go wav with empty PATH: loaded=%+v err=%v", loaded, err)
	}
	rawMP3, err := base64.StdEncoding.DecodeString(testMP3Base64)
	if err != nil {
		t.Fatalf("base64 mp3: %v", err)
	}
	mp3Path := filepath.Join(dir, "tone.mp3")
	if err := os.WriteFile(mp3Path, rawMP3, 0o644); err != nil {
		t.Fatal(err)
	}
	if loaded, err := LoadFile(mp3Path); err != nil || loaded.Decoder != "go" {
		t.Fatalf("pure-go mp3 with empty PATH: loaded=%+v err=%v", loaded, err)
	}

	// A format requiring ffmpeg reports ErrFFmpegMissing.
	flacPath := filepath.Join(dir, "needffmpeg.flac")
	if err := os.WriteFile(flacPath, []byte("not really flac"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = LoadFile(flacPath)
	if !errors.Is(err, ErrFFmpegMissing) {
		t.Fatalf("missing ffmpeg err = %v, want ErrFFmpegMissing", err)
	}
	if FFmpegAvailable() {
		t.Fatal("FFmpegAvailable true with empty PATH")
	}
}
