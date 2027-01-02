package board

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/userzbb/undergraduate_design/internal/asr"
	"github.com/userzbb/undergraduate_design/internal/protocol"
)

const (
	asrWindowFrames = 480000 // 10 s at 48 kHz
	asrStepFrames   = 96000  // 2 s at 48 kHz
	asrWindowMs     = 10000
	asrFramesPerMs  = 48 // 48000 / 1000
)

// resetASRTapLocked restarts the ASR tap ring at the current stream position.
func (s *Server) resetASRTapLocked(resetSeq bool) {
	s.asrGen++
	s.asrTapPos = 0
	s.asrTapCount = 0
	s.asrTapFrames = 0
	s.asrTapStart = s.inputFrames
	s.asrNextAtFrames = asrWindowFrames
	if s.cfg.ASRVocalSource {
		s.asrChannels = 1
	} else {
		s.asrChannels = 2
	}
	if resetSeq {
		s.asrResultSeq = 0
	}
}

// resetASRVocalPathLocked clears the dedicated ASR vocal/denoise STFT path.
func (s *Server) resetASRVocalPathLocked() {
	s.asrStft.Reset()
	s.asrVocal.Reset()
	s.asrDenoise.ResetSmoothing()
	if s.noiseReady {
		if prof := s.denoise.Profile(); len(prof[0]) > 0 {
			_ = s.asrDenoise.SetProfile(prof)
		}
	} else {
		s.asrDenoise.ResetProfile()
	}
	s.asrFifoL = fillLatency(s.asrFifoL, s.asrStft.Latency())
	s.asrFifoR = fillLatency(s.asrFifoR, s.asrStft.Latency())
}

// appendASRTapLocked appends one 240-frame block to the ASR tap ring and
// triggers a 10 s window request every 2 s once 10 s has been buffered.
//   - raw (stereo): raw is interleaved 240-frame int16 input, mono is nil.
//   - vocal (mono): mono is 240 int16 samples, raw is nil.
func (s *Server) appendASRTapLocked(raw []int16, mono []int16) {
	if s.asrChannels == 2 {
		if len(raw) < audioBlockSamples {
			return
		}
		for i := range audioBlockFrames {
			base := s.asrTapPos * 2
			s.asrTap[base] = raw[2*i]
			s.asrTap[base+1] = raw[2*i+1]
			s.asrTapPos++
			if s.asrTapPos == asrWindowFrames {
				s.asrTapPos = 0
			}
			if s.asrTapCount < asrWindowFrames {
				s.asrTapCount++
			}
		}
	} else {
		if len(mono) < audioBlockFrames {
			return
		}
		for i := range audioBlockFrames {
			s.asrTap[s.asrTapPos] = mono[i]
			s.asrTapPos++
			if s.asrTapPos == asrWindowFrames {
				s.asrTapPos = 0
			}
			if s.asrTapCount < asrWindowFrames {
				s.asrTapCount++
			}
		}
	}
	s.asrTapFrames += audioBlockFrames
	if s.asrTapFrames >= asrWindowFrames && s.asrTapFrames >= s.asrNextAtFrames {
		winEndFrame := s.asrTapStart + s.asrTapFrames
		winStartFrame := winEndFrame - asrWindowFrames
		body := s.snapshotASRWindowLocked()
		s.launchASRLocked(winStartFrame/asrFramesPerMs, winEndFrame/asrFramesPerMs, body, s.asrChannels)
		s.asrNextAtFrames += asrStepFrames
	}
}

// snapshotASRWindowLocked copies the full 10 s ring into S16LE bytes in
// chronological order.
func (s *Server) snapshotASRWindowLocked() []byte {
	ch := s.asrChannels
	frames := asrWindowFrames
	body := make([]byte, frames*ch*2)
	out := 0
	pos := s.asrTapPos
	if s.asrTapCount < frames {
		// Not full; pad the missing leading frames with silence.
		missing := frames - s.asrTapCount
		for range missing * ch * 2 {
			body[out] = 0
			out++
		}
	}
	for i := range s.asrTapCount {
		fr := pos + i
		if fr >= frames {
			fr -= frames
		}
		base := fr * ch
		for c := range ch {
			v := uint16(s.asrTap[base+c])
			body[out] = byte(v)
			body[out+1] = byte(v >> 8)
			out += 2
		}
	}
	return body
}

func (s *Server) launchASRLocked(winStartMs, winEndMs uint32, body []byte, channels int) {
	client := s.opt.ASR
	if client == nil || !client.Configured() || s.lastAddr == nil || !s.hasLast {
		return
	}
	session := s.session
	gen := s.asrGen
	req := asr.Request{
		StartMs:  winStartMs,
		WindowMs: asrWindowMs,
		Rate:     protocol.AudioRate,
		Channels: channels,
		PCM:      body,
	}
	go func() {
		resp, err := client.Transcribe(context.Background(), req)
		s.handleASRResponse(session, gen, winStartMs, winEndMs, resp, err)
	}()
}

func (s *Server) handleASRResponse(session uint32, gen uint64, winStartMs, winEndMs uint32, resp asr.Response, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if session != s.session || gen != s.asrGen {
		return
	}
	if !s.streamActive || !s.cfg.ASREnabled || !s.asrReady() {
		return
	}
	s.deliverASRResultLocked(winStartMs, winEndMs, resp, err)
}

func (s *Server) deliverASRResultLocked(winStartMs, winEndMs uint32, resp asr.Response, err error) {
	lang := "unknown"
	res := protocol.ASRResult{
		ResultSeq:     s.asrResultSeq,
		WindowStartMs: winStartMs,
		WindowEndMs:   winEndMs,
		Flags:         protocol.ASRFlagFinal,
	}
	switch {
	case err != nil:
		res.Status = protocol.ASRStatusError
		res.Text = truncateUTF8(asrErrorText(err), protocol.ASRTextMax)
		lang = normalizeASRLanguage("", "")
		s.asrError = true
	case resp.Status != 0:
		text := resp.Text
		if strings.TrimSpace(text) == "" {
			text = resp.Error
		}
		if strings.TrimSpace(text) == "" {
			text = "ASR 服务返回错误"
		}
		res.Status = protocol.ASRStatusError
		res.Text = truncateUTF8(strings.ToValidUTF8(text, ""), protocol.ASRTextMax)
		lang = normalizeASRLanguage(resp.Language, s.opt.ASR.Language())
		s.asrError = true
	default:
		text := truncateUTF8(strings.ToValidUTF8(resp.Text, ""), protocol.ASRTextMax)
		lang = normalizeASRLanguage(resp.Language, s.opt.ASR.Language())
		if text == "" {
			res.Status = protocol.ASRStatusEmpty
		} else {
			res.Status = protocol.ASRStatusOK
			res.Text = text
		}
		s.asrError = false
	}
	res.Language = languageBytes(lang)
	s.asrResultSeq++
	payload, perr := protocol.EncodeASR(res)
	if perr != nil {
		s.logf("asr: encode result: %v", perr)
		s.updateLEDsLocked()
		return
	}
	now := s.now.NowMs()
	_ = s.sendTypedLocked(protocol.TypeASRResult, res.ResultSeq, now, payload)
	s.updateLEDsLocked()
}

func asrErrorText(err error) string {
	msg := err.Error()
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "timeout") || strings.Contains(lower, "deadline") {
		return "ASR 请求超时"
	}
	return "ASR 服务请求失败"
}

func normalizeASRLanguage(raw, configured string) string {
	l := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.HasPrefix(l, "zh"), l == "chinese", l == "cmn", l == "mandarin":
		return "zh"
	case strings.HasPrefix(l, "en"), l == "english":
		return "en"
	case l == "":
		if configured == "zh" || configured == "en" {
			return configured
		}
		return "unknown"
	default:
		return "unknown"
	}
}

func languageBytes(lang string) [8]byte {
	var out [8]byte
	for i := 0; i < len(lang) && i < len(out); i++ {
		out[i] = lang[i]
	}
	return out
}

// truncateUTF8 validifies and truncates s to at most max bytes without
// splitting a multi-byte UTF-8 sequence.
func truncateUTF8(s string, max int) string {
	s = strings.ToValidUTF8(s, "")
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
