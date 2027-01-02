package main

import (
	"strings"
	"testing"
)

func TestValidateBoardAddress(t *testing.T) {
	good := []string{"192.168.7.2:9100", "127.0.0.1:1", "localhost:9100", "[::1]:9100", " 192.168.7.2:9100 "}
	for _, a := range good {
		if err := validateBoardAddress(a); err != nil {
			t.Fatalf("validateBoardAddress(%q) = %v, want nil", a, err)
		}
	}
	bad := []string{"", "192.168.7.2", "192.168.7.2:", ":9100", "192.168.7.2:0", "192.168.7.2:70000", "192.168.7.2:abc"}
	for _, a := range bad {
		if err := validateBoardAddress(a); err == nil {
			t.Fatalf("validateBoardAddress(%q) succeeded, want error", a)
		}
	}
}

func TestMonoWarning(t *testing.T) {
	if monoWarning(2) != "" {
		t.Fatal("stereo source produced mono warning")
	}
	w := monoWarning(1)
	if !strings.Contains(w, "单声道") || !strings.Contains(w, "人声提取") {
		t.Fatalf("mono warning = %q", w)
	}
}

func TestDecoderLabel(t *testing.T) {
	if got := decoderLabel("flac", "ffmpeg"); got != "FLAC / ffmpeg" {
		t.Fatalf("decoderLabel flac = %q", got)
	}
	if got := decoderLabel("wav", "go"); got != "WAV / 纯 Go" {
		t.Fatalf("decoderLabel wav = %q", got)
	}
}
