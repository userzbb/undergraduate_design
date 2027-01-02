// Command audio-noded is the AX7Z020 board daemon: ZAS1 UDP stream server,
// DSP (vocal extraction, spectral-subtraction denoise, biquad EQ, spectrum),
// ASR HTTP client and PL LED status control.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/userzbb/undergraduate_design/internal/asr"
	"github.com/userzbb/undergraduate_design/internal/board"
	"github.com/userzbb/undergraduate_design/internal/pl"
)

type flexUint64 struct {
	value uint64
	set   bool
}

func (f *flexUint64) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" {
		return nil
	}
	if strings.HasPrefix(s, "\"") {
		var str string
		if err := json.Unmarshal(b, &str); err != nil {
			return err
		}
		v, err := strconv.ParseUint(strings.TrimSpace(str), 0, 64)
		if err != nil {
			return fmt.Errorf("invalid pl_base %q: %w", str, err)
		}
		f.value = v
		f.set = true
		return nil
	}
	var v uint64
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	f.value = v
	f.set = true
	return nil
}

type fileConfig struct {
	UDP         string     `json:"udp"`
	DevMem      string     `json:"devmem"`
	PLBase      flexUint64 `json:"pl_base"`
	ASRURL      string     `json:"asr_url"`
	ASRLanguage string     `json:"asr_language"`
}

type options struct {
	udpAddr     string
	devmem      string
	plBase      uint64
	configPath  string
	asrURL      string
	asrLanguage string
}

func loadFileConfig(path string, logf func(string, ...any)) (fileConfig, bool) {
	var fc fileConfig
	if strings.TrimSpace(path) == "" {
		return fc, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			logf("config %s: %v", path, err)
		}
		return fc, false
	}
	if err := json.Unmarshal(data, &fc); err != nil {
		logf("config %s: parse error: %v", path, err)
		return fc, false
	}
	return fc, true
}

func main() {
	logger := log.New(os.Stderr, "audio-noded: ", log.LstdFlags|log.Lmicroseconds)
	logf := logger.Printf

	opts := options{}
	flag.StringVar(&opts.udpAddr, "udp", ":9100", "UDP listen address")
	flag.StringVar(&opts.devmem, "devmem", "/dev/mem", "/dev/mem path for PL audio_ctrl")
	flag.Uint64Var(&opts.plBase, "pl-base", pl.DefaultBase, "PL audio_ctrl base address (e.g. 0x40000000)")
	flag.StringVar(&opts.configPath, "config", "/etc/audio-noded/config.json", "optional JSON config file")
	flag.StringVar(&opts.asrURL, "asr-url", "", "PC local ASR service base URL (empty disables ASR), e.g. http://192.168.7.1:8765")
	flag.StringVar(&opts.asrLanguage, "asr-language", "auto", "ASR language: auto|zh|en")
	// Deprecated architecture-A flags: accepted and ignored so old service
	// invocations do not fail.
	var ignoreSoftwareKWS bool
	var ignoreModel string
	flag.BoolVar(&ignoreSoftwareKWS, "software-kws", false, "deprecated/ignored (KWS removed in architecture B)")
	flag.StringVar(&ignoreModel, "model", "", "deprecated/ignored (KWS model removed in architecture B)")
	flag.Parse()

	setFlags := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })

	if fc, ok := loadFileConfig(opts.configPath, logf); ok {
		if !setFlags["udp"] && fc.UDP != "" {
			opts.udpAddr = fc.UDP
		}
		if !setFlags["devmem"] && fc.DevMem != "" {
			opts.devmem = fc.DevMem
		}
		if !setFlags["pl-base"] && fc.PLBase.set {
			opts.plBase = fc.PLBase.value
		}
		if !setFlags["asr-url"] && fc.ASRURL != "" {
			opts.asrURL = fc.ASRURL
		}
		if !setFlags["asr-language"] && fc.ASRLanguage != "" {
			opts.asrLanguage = fc.ASRLanguage
		}
	}

	if !asr.ValidLanguage(opts.asrLanguage) {
		logf("invalid --asr-language %q (want auto|zh|en)", opts.asrLanguage)
		os.Exit(2)
	}

	// PL audio_ctrl access; failure is non-fatal (pl_ready=0, LEDs disabled).
	var plDev pl.Device
	if d, err := pl.OpenDevMem(opts.devmem, opts.plBase); err != nil {
		logf("PL unavailable: %v; pl_ready=0 (audio continues, LEDs disabled)", err)
	} else {
		plDev = d
		if d.Ready() {
			logf("PL audio_ctrl ready: id=0x%08x version=0x%08x (base 0x%x via %s)", d.ID(), d.Version(), opts.plBase, opts.devmem)
		} else {
			logf("PL audio_ctrl not ready: id=0x%08x version=0x%08x (want id=0x%08x version=0x%08x); pl_ready=0", d.ID(), d.Version(), pl.ExpectedID, pl.ExpectedVersion)
		}
	}
	if plDev != nil {
		defer func() {
			if err := plDev.Close(); err != nil {
				logf("PL close: %v", err)
			}
		}()
	}

	asrClient, err := asr.NewClient(opts.asrURL, opts.asrLanguage, asr.DefaultTimeout)
	if err != nil {
		logf("ASR config invalid: %v; ASR disabled", err)
		asrClient = nil
	} else if asrClient.Configured() {
		logf("ASR service: %s (language=%s, timeout=%s)", opts.asrURL, asrClient.Language(), asrClient.Timeout())
	} else {
		logf("ASR service not configured (--asr-url empty); CONFIG ASR enable will return ACK status 6")
	}

	srv := board.New(board.Options{
		Address: opts.udpAddr,
		PL:      plDev,
		ASR:     asrClient,
		Logger:  logger,
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	done := make(chan error, 1)
	go func() {
		done <- srv.ListenAndServe(ctx)
	}()
	select {
	case <-ctx.Done():
		logf("shutdown signal received")
	case err := <-done:
		if err != nil {
			logf("server stopped: %v", err)
			os.Exit(1)
		}
		return
	}
	// Give ServeConn a moment to observe cancellation and close the socket.
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			logf("server shutdown: %v", err)
		}
	case <-time.After(time.Second):
		logf("shutdown timeout")
	}
	logf("stopped")
}
