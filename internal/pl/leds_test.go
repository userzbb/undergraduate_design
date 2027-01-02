package pl

import "testing"

// TestLEDBitsAllSixteenCombinations exercises all 16 LED4..LED1 patterns.
func TestLEDBitsAllSixteenCombinations(t *testing.T) {
	for want := uint8(0); want < 16; want++ {
		st := LEDState{
			StreamActive:      want&LEDStream != 0,
			HasEnabledEQStage: want&LEDProcessing != 0,
			ASREnabled:        want&LEDASR != 0,
			ASRReady:          want&LEDASR != 0,
			// Avoid alert triggers when bit3 is 0.
			DenoiseEnabled:  false,
			NoiseReady:      true,
			LastConfigError: 0,
			ASRError:        false,
		}
		if want&LEDAttention != 0 {
			st.LastConfigError = 1
		}
		if got := LEDBits(st); got != want {
			t.Errorf("pattern %04b: LEDBits = %04b", want, got)
		}
	}
}

func TestLEDBitsProcessingSources(t *testing.T) {
	base := LEDState{NoiseReady: true}
	st := base
	st.HasEnabledEQStage = true
	if LEDBits(st) != LEDProcessing {
		t.Errorf("EQ stage did not set processing bit")
	}
	st = base
	st.VocalEnabled = true
	if LEDBits(st) != LEDProcessing {
		t.Errorf("vocal did not set processing bit")
	}
	st = base
	st.DenoiseEnabled = true
	st.NoiseReady = true
	if LEDBits(st) != LEDProcessing {
		t.Errorf("denoise ready did not set processing bit")
	}
	// Denoise enabled without noise profile: no processing bit, attention set.
	st = base
	st.DenoiseEnabled = true
	st.NoiseReady = false
	if got := LEDBits(st); got != LEDAttention {
		t.Errorf("denoise unlearned pattern = %04b, want %04b", got, LEDAttention)
	}
	// Disabled stage does not count (HasEnabledEQStage false already covered).
}

func TestLEDBitsAttentionSources(t *testing.T) {
	// Config error sets attention.
	if got := LEDBits(LEDState{NoiseReady: true, LastConfigError: 3}); got != LEDAttention {
		t.Errorf("config error pattern = %04b", got)
	}
	// ASR enabled but not ready: bit2 off, attention on.
	if got := LEDBits(LEDState{NoiseReady: true, ASREnabled: true, ASRReady: false}); got != LEDAttention {
		t.Errorf("asr not ready pattern = %04b", got)
	}
	// ASR enabled and ready: bit2 on, no attention.
	if got := LEDBits(LEDState{NoiseReady: true, ASREnabled: true, ASRReady: true}); got != LEDASR {
		t.Errorf("asr ready pattern = %04b", got)
	}
	// ASR failure sets attention while bit2 stays on.
	if got := LEDBits(LEDState{NoiseReady: true, ASREnabled: true, ASRReady: true, ASRError: true}); got != LEDASR|LEDAttention {
		t.Errorf("asr error pattern = %04b", got)
	}
	// Full combination 1111.
	full := LEDState{
		StreamActive: true, HasEnabledEQStage: true, ASREnabled: true, ASRReady: true,
		NoiseReady: true, LastConfigError: 2,
	}
	if got := LEDBits(full); got != 0x0F {
		t.Errorf("full pattern = %04b", got)
	}
	// Idle with nothing enabled = 0000.
	if got := LEDBits(LEDState{NoiseReady: true}); got != 0 {
		t.Errorf("idle pattern = %04b", got)
	}
}
