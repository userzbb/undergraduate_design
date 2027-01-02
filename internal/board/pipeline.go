package board

import (
	"math"
	"time"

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
	for i := range audioBlockFrames {
		s.blkL[i] = float64(in[2*i])
		s.blkR[i] = float64(in[2*i+1])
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
	needVocalOnly := s.cfg.ASREnabled && s.asrReady() && s.cfg.ASRVocalSource && !s.cfg.VocalEnabled
	if needVocalOnly {
		fn2 := func(lRe, lIm, rRe, rIm []float64) {
			s.asrVocal.ProcessFrame(lRe, lIm, rRe, rIm)
			if s.cfg.DenoiseEnabled && s.noiseReady {
				s.asrDenoise.ProcessFrame(lRe, lIm, rRe, rIm, s.cfg.DenoiseStrength)
			}
		}
		aL, aR := s.asrStft.Process(s.blkL, s.blkR, fn2)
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

	elapsed := time.Since(start).Microseconds()
	if elapsed < 0 {
		elapsed = 0
	}
	if elapsed > math.MaxUint32 {
		elapsed = math.MaxUint32
	}
	s.recordProcLocked(uint32(elapsed))

	// Send output audio block.
	s.sendAudioLocked(now)
	s.updateLEDsLocked()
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
