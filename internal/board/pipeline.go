package board

import (
	"math"
	"time"

	"github.com/userzbb/undergraduate_design/internal/hwdsp"
	"github.com/userzbb/undergraduate_design/internal/protocol"
)

func clampSample(v float64) int16 {
	r := math.Round(v)
	if r > math.MaxInt16 {
		return math.MaxInt16
	}
	if r < math.MinInt16 {
		return math.MinInt16
	}
	return int16(r)
}

// processInputBlockLocked runs one 240-frame stereo input block through the
// DSP chain (vocal -> denoise -> biquad), taps spectrum and ASR, and sends the
// processed output block.
func (s *Server) processInputBlockLocked(in []int16, now uint32) {
	start := time.Now()
	s.dspClean = false
	for i := range audioBlockFrames {
		s.blkL[i] = float64(in[2*i])
		s.blkR[i] = float64(in[2*i+1])
	}

	if s.hwActive {
		if s.processHWBlockLocked(in, now, start) {
			return
		}
		// Hardware failed mid-block: fallbackToCPULocked already reset the
		// CPU chain and cleared the HW flags; process this block on CPU.
	}

	// Main STFT path: vocal (if enabled) -> noise learning / denoise.
	fn := func(lRe, lIm, rRe, rIm []float64) {
		if s.cfg.VocalEnabled {
			s.vocal.ProcessFrame(lRe, lIm, rRe, rIm)
		}
		if s.noiseLearn {
			s.denoise.AccumulateFrame(lRe, lIm, rRe, rIm)
			s.learnCount++
			if s.learnCount >= noiseLearnFrames {
				s.finishNoiseLearningLocked()
			}
		} else if s.cfg.DenoiseEnabled && s.noiseReady {
			s.denoise.ProcessFrame(lRe, lIm, rRe, rIm, s.cfg.DenoiseStrength)
		}
	}
	outL, outR := s.stft.Process(s.blkL, s.blkR, fn)
	s.fifoL = append(s.fifoL, outL...)
	s.fifoR = append(s.fifoR, outR...)
	if len(s.fifoL) < audioBlockFrames {
		// Should not happen with the prefilled latency FIFO; pad defensively.
		s.fifoL = append(s.fifoL, make([]float64, audioBlockFrames-len(s.fifoL))...)
		s.fifoR = append(s.fifoR, make([]float64, audioBlockFrames-len(s.fifoR))...)
	}
	copy(s.preL, s.fifoL[:audioBlockFrames])
	copy(s.preR, s.fifoR[:audioBlockFrames])
	s.dropFIFO(audioBlockFrames)

	// ASR vocal-only path: compute vocal+denoise STFT for ASR without
	// altering playback output when VocalEnabled is false.
	if s.needASRVocalOnlyLocked() {
		s.processASRVocalPathLocked()
	}

	// Biquad EQ and final int16 clamp (preL/preR are pre-EQ floats).
	for i := range audioBlockFrames {
		fl, fr := s.chain.ProcessStereoFloat(s.preL[i], s.preR[i])
		s.outPCM[2*i] = s.chain.ClampInt16(fl)
		s.outPCM[2*i+1] = s.chain.ClampInt16(fr)
	}

	// Spectrum tap from the final output.
	s.spectrum.PushInterleaved(s.outPCM)

	// ASR tap.
	if s.cfg.ASREnabled && s.asrReady() {
		if s.cfg.ASRVocalSource {
			if s.cfg.VocalEnabled {
				for i := range audioBlockFrames {
					s.asrMono[i] = clampSample(0.5 * (s.preL[i] + s.preR[i]))
				}
			} else {
				for i := range audioBlockFrames {
					s.asrMono[i] = clampSample(0.5 * (s.asrPreL[i] + s.asrPreR[i]))
				}
			}
			s.appendASRTapLocked(nil, s.asrMono)
		} else {
			s.appendASRTapLocked(in, nil)
		}
	}

	s.inputFrames += audioBlockFrames
	s.outputFrames += audioBlockFrames
	s.recordProcSince(start)

	// Send output audio block.
	s.sendAudioLocked(now)
	s.updateLEDsLocked()
}

func (s *Server) recordProcSince(start time.Time) {
	elapsed := time.Since(start).Microseconds()
	if elapsed < 0 {
		elapsed = 0
	}
	if elapsed > math.MaxUint32 {
		elapsed = math.MaxUint32
	}
	s.recordProcLocked(uint32(elapsed))
}

// needASRVocalOnlyLocked reports the edge case where ASR wants the vocal
// stream but the main playback path must stay unprocessed (VocalEnabled false).
func (s *Server) needASRVocalOnlyLocked() bool {
	return s.cfg.ASREnabled && s.asrReady() && s.cfg.ASRVocalSource && !s.cfg.VocalEnabled
}

// processASRVocalPathLocked runs the dedicated CPU vocal(+denoise) STFT used
// only for the ASR tap when VocalEnabled is false. It never alters playback.
func (s *Server) processASRVocalPathLocked() {
	fn := func(lRe, lIm, rRe, rIm []float64) {
		s.asrVocal.ProcessFrame(lRe, lIm, rRe, rIm)
		if s.cfg.DenoiseEnabled && s.noiseReady {
			s.asrDenoise.ProcessFrame(lRe, lIm, rRe, rIm, s.cfg.DenoiseStrength)
		}
	}
	aL, aR := s.asrStft.Process(s.blkL, s.blkR, fn)
	s.asrFifoL = append(s.asrFifoL, aL...)
	s.asrFifoR = append(s.asrFifoR, aR...)
	if len(s.asrFifoL) < audioBlockFrames {
		s.asrFifoL = append(s.asrFifoL, make([]float64, audioBlockFrames-len(s.asrFifoL))...)
		s.asrFifoR = append(s.asrFifoR, make([]float64, audioBlockFrames-len(s.asrFifoR))...)
	}
	copy(s.asrPreL, s.asrFifoL[:audioBlockFrames])
	copy(s.asrPreR, s.asrFifoR[:audioBlockFrames])
	s.dropASRFIFO(audioBlockFrames)
}

// processHWBlockLocked runs one 240-frame block through the hardware DSP
// backend. It returns true when the block was sent; false means the backend
// failed and fallbackToCPULocked already switched to the CPU chain.
func (s *Server) processHWBlockLocked(in []int16, now uint32, start time.Time) bool {
	hw := s.opt.HW
	if hw == nil {
		s.fallbackToCPULocked("backend missing")
		return false
	}
	// The hardware output stream carries the same fixed 512-frame delay as
	// the Go STFT + latency FIFO path, so no extra alignment is applied.
	if err := hw.Process(in, s.outPCM); err != nil {
		s.fallbackToCPULocked("process: " + err.Error())
		return false
	}
	st, err := hw.Status()
	if err != nil {
		s.fallbackToCPULocked("status: " + err.Error())
		return false
	}
	if st&hwdsp.StatusError != 0 {
		s.fallbackToCPULocked("audio_dsp overflow/error status")
		return false
	}
	if s.noiseLearn {
		progress := hw.LearnProgress()
		s.learnCount = progress
		if progress >= hwdsp.NoiseFrames || st&hwdsp.StatusNoiseReady != 0 {
			s.noiseLearn = false
			s.learnCount = 0
			s.noiseReady = true
			s.lastConfigError = 0
		}
	}
	// Keep the CPU spectrum analyzer warm for a fallback; telemetry while
	// active reads the hardware bins at 0x3000 in sendSpectrumLocked.
	s.spectrum.PushInterleaved(s.outPCM)

	if s.cfg.ASREnabled && s.asrReady() {
		switch {
		case s.cfg.ASRVocalSource && s.cfg.VocalEnabled:
			// No hardware ASR-tap context: feed the ASR tap from the main
			// hardware output (post-EQ mono mix).
			for i := range audioBlockFrames {
				s.asrMono[i] = clampSample(0.5 * (float64(s.outPCM[2*i]) + float64(s.outPCM[2*i+1])))
			}
			s.appendASRTapLocked(nil, s.asrMono)
		case s.cfg.ASRVocalSource: // && !VocalEnabled
			// Vocal-only ASR edge case keeps the existing CPU STFT path.
			s.processASRVocalPathLocked()
			for i := range audioBlockFrames {
				s.asrMono[i] = clampSample(0.5 * (s.asrPreL[i] + s.asrPreR[i]))
			}
			s.appendASRTapLocked(nil, s.asrMono)
		default:
			s.appendASRTapLocked(in, nil)
		}
	}

	s.inputFrames += audioBlockFrames
	s.outputFrames += audioBlockFrames
	s.recordProcSince(start)

	s.sendAudioLocked(now)
	s.updateLEDsLocked()
	return true
}

// dropFIFO removes n frames from the playback pre-EQ FIFOs while compacting
// the remainder so backing storage is reused (no per-block allocation).
func (s *Server) dropFIFO(n int) {
	remain := len(s.fifoL) - n
	copy(s.fifoL, s.fifoL[n:])
	s.fifoL = s.fifoL[:remain]
	copy(s.fifoR, s.fifoR[n:])
	s.fifoR = s.fifoR[:remain]
}

func (s *Server) dropASRFIFO(n int) {
	remain := len(s.asrFifoL) - n
	copy(s.asrFifoL, s.asrFifoL[n:])
	s.asrFifoL = s.asrFifoL[:remain]
	copy(s.asrFifoR, s.asrFifoR[n:])
	s.asrFifoR = s.asrFifoR[:remain]
}

func (s *Server) sendAudioLocked(now uint32) {
	payload := make([]byte, protocol.AudioBytes)
	encodeAudio(payload, s.outPCM)
	pkt, err := protocol.EncodePacket(protocol.TypeAudioBoard2PC, 0, s.session, s.outputSeq, now, payload)
	s.outputSeq++
	if err != nil {
		s.txDropped++
		return
	}
	if err := s.sendPacketLocked(pkt); err != nil {
		s.txDropped++
		return
	}
	s.txAudioPackets++
}
