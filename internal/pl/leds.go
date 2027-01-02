package pl

// LED logical bit masks (bit3..bit0 = LED4..LED1).
const (
	LEDStream     uint8 = 1 << 0
	LEDProcessing uint8 = 1 << 1
	LEDASR        uint8 = 1 << 2
	LEDAttention  uint8 = 1 << 3
)

// LEDState is the board state that drives the 4 LEDs.
type LEDState struct {
	StreamActive      bool
	HasEnabledEQStage bool
	VocalEnabled      bool
	DenoiseEnabled    bool
	NoiseReady        bool
	ASREnabled        bool
	ASRReady          bool
	LastConfigError   uint8
	ASRError          bool // most recent ASR request failed/timed out
}

// LEDBits maps board state to the 4-bit LEDS register value:
//
//	bit0 stream active
//	bit1 processing: enabled EQ stage || vocal || (denoise && noise_ready)
//	bit2 ASR: asr_enable && asr_ready
//	bit3 attention: last_config_error != 0 || (denoise && !noise_ready)
//	      || (asr_enable && !asr_ready) || recent ASR error
func LEDBits(s LEDState) uint8 {
	var bits uint8
	if s.StreamActive {
		bits |= LEDStream
	}
	if s.HasEnabledEQStage || s.VocalEnabled || (s.DenoiseEnabled && s.NoiseReady) {
		bits |= LEDProcessing
	}
	if s.ASREnabled && s.ASRReady {
		bits |= LEDASR
	}
	if s.LastConfigError != 0 ||
		(s.DenoiseEnabled && !s.NoiseReady) ||
		(s.ASREnabled && !s.ASRReady) ||
		s.ASRError {
		bits |= LEDAttention
	}
	return bits
}
