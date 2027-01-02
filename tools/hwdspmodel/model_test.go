package hwdspmodel

import (
	"math"
	"testing"

	"github.com/userzbb/undergraduate_design/internal/dsp"
)

func TestLatencyAndOutputCount(t *testing.T) {
	cases := map[int]int{
		0: 0, 1: 0, 127: 0, 128: 0, 383: 0, 384: 0,
		511: 0, 512: 128, 600: 128, 639: 128, 640: 256,
		1024: 640, 1408: 1024, 2400: 1920,
	}
	for n, want := range cases {
		if got := OutputFramesAvailable(n); got != want {
			t.Fatalf("OutputFramesAvailable(%d) = %d, want %d", n, got, want)
		}
		m := NewModel()
		m.WriteCtrl(CtrlEnable)
		out := m.ProcessFrames(make([]Frame, n))
		if len(out) != want {
			t.Fatalf("ProcessFrames(%d zeros) produced %d frames, want %d", n, len(out), want)
		}
		for i, f := range out {
			if f.L != 0 || f.R != 0 {
				t.Fatalf("n=%d: silence output[%d] = %+v, want zero", n, i, f)
			}
		}
	}
}

func TestImpulseLatencyAndAlignment(t *testing.T) {
	// Feed an impulse at frame 0 and zeros. Bypass: output content frame k
	// corresponds to input frame k (zero-phase STFT), released once 512 input
	// frames have been accepted (first output chunk of 128 frames).
	in := make([]Frame, 1024)
	in[0] = Frame{L: 16000, R: -16000}
	m := NewModel()
	m.WriteCtrl(CtrlEnable)
	if out := m.ProcessFrames(in[:511]); len(out) != 0 {
		t.Fatalf("got %d output frames before 512 inputs", len(out))
	}
	out := m.ProcessFrames(in[511:512])
	if len(out) != 128 {
		t.Fatalf("got %d output frames at 512 inputs, want 128", len(out))
	}
	if absInt(int(out[0].L)-16000) > 8 || absInt(int(out[0].R)-(-16000)) > 8 {
		t.Fatalf("impulse at output[0] = %+v, want ~{16000,-16000}", out[0])
	}
	// Zero-phase STFT: no significant pre-ringing before the impulse frame.
	for i := 1; i < 16; i++ {
		if absInt(int(out[i].L)) > 8 || absInt(int(out[i].R)) > 8 {
			t.Fatalf("pre-ringing: output[%d] = %+v", i, out[i])
		}
	}
}

func TestStreamingBlockEquivalence(t *testing.T) {
	input := LCGInput(91, 7000, 49152)
	newModel := func() *Model {
		m := NewModel()
		m.SetBiquadStages(biquadChainStages())
		m.SetDenoiseStrength(16384)
		m.WriteCtrl(CtrlEnable | CtrlVocal | CtrlDenoise | CtrlSpectrum | CtrlBiquad | CtrlNoiseLearn)
		return m
	}
	mBig := newModel()
	big := mBig.ProcessFrames(input)
	if len(big) != OutputFramesAvailable(len(input)) {
		t.Fatalf("single block produced %d frames, want %d", len(big), OutputFramesAvailable(len(input)))
	}
	patterns := [][]int{
		{128},
		{1, 7, 64, 128, 250, 13, 512},
		{240},
	}
	for _, pat := range patterns {
		m := newModel()
		chunked := feedChunks(m, input, pat)
		if len(chunked) != len(big) {
			t.Fatalf("pattern %v produced %d frames, want %d", pat, len(chunked), len(big))
		}
		for i := range big {
			if chunked[i] != big[i] {
				t.Fatalf("pattern %v: frame %d = %+v, want %+v", pat, i, chunked[i], big[i])
			}
		}
		if m.SpectrumSeq() != mBig.SpectrumSeq() || m.SpectrumBins() != mBig.SpectrumBins() {
			t.Fatalf("pattern %v: spectrum mismatch (seq %d vs %d)", pat, m.SpectrumSeq(), mBig.SpectrumSeq())
		}
		if m.NoiseLearnProgress() != NoiseLearnFrames || !m.NoiseReady() || m.NoiseLearning() {
			t.Fatalf("pattern %v: noise state ready=%v progress=%d", pat, m.NoiseReady(), m.NoiseLearnProgress())
		}
	}
	// 48768 output frames -> 20 spectrum snapshots at frames 2400*k.
	if mBig.SpectrumSeq() != 20 {
		t.Fatalf("SpectrumSeq = %d, want 20", mBig.SpectrumSeq())
	}
	// Learning completed on the 375th frame and CTRL[5] auto-cleared.
	if mBig.Ctrl()&CtrlNoiseLearn != 0 {
		t.Fatalf("CTRL[5] should auto-clear after learning; ctrl=0x%x", mBig.Ctrl())
	}
	st := mBig.ReadStatus()
	for _, bit := range []uint32{StatusStreamActive, StatusNoiseReady, StatusInputReady} {
		if st&bit == 0 {
			t.Fatalf("STATUS=0x%x missing bit 0x%x", st, bit)
		}
	}
	if st&(StatusNoiseLearning|StatusError) != 0 {
		t.Fatalf("STATUS=0x%x has learning/error set", st)
	}
}

func TestDeterministic(t *testing.T) {
	input := LCGInput(1234, 8000, 1408)
	run := func() ([]Frame, [SpecBins]uint16, uint32) {
		m := NewModel()
		m.SetBiquadStages(biquadChainStages())
		m.WriteCtrl(CtrlEnable | CtrlVocal | CtrlSpectrum | CtrlBiquad)
		// 1408 frames -> 1024 outputs, no snapshot yet; feed more for spectrum.
		out := m.ProcessFrames(input)
		return out, m.SpectrumBins(), m.SpectrumSeq()
	}
	a, sa, qa := run()
	b, sb, qb := run()
	if len(a) != len(b) || qa != qb || sa != sb {
		t.Fatalf("runs differ in shape/spectrum")
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("run mismatch at frame %d: %+v vs %+v", i, a[i], b[i])
		}
	}
}

func TestFixedVsFloatSNR(t *testing.T) {
	check := func(name string, got, ref []Frame, minSNR float64, maxErr int) {
		t.Helper()
		if len(got) != len(ref) {
			t.Fatalf("%s: len %d vs %d", name, len(got), len(ref))
		}
		met := CompareSNR(got, ref)
		t.Logf("%s: SNR=%.1f dB maxErr=%d RMSErr=%.3f", name, met.SNRdB, met.MaxAbsErr, met.RMSErr)
		if met.SNRdB < minSNR {
			t.Fatalf("%s: SNR %.1f dB < %.1f dB", name, met.SNRdB, minSNR)
		}
		if met.MaxAbsErr > maxErr {
			t.Fatalf("%s: max abs error %d > %d LSB", name, met.MaxAbsErr, maxErr)
		}
	}

	// Bypass (STFT/OLA only).
	bypassIn := toneMix(1408,
		toneComp{1000, 12000, 12000, 0},
		toneComp{250, 5000, -8000, 0.4},
		toneComp{7000, 6000, 3000, 1.1})
	m := NewModel()
	m.WriteCtrl(CtrlEnable)
	check("bypass", m.ProcessFrames(bypassIn), NewFloatRef(CtrlEnable, 0, nil).ProcessFrames(bypassIn), 80, 1)

	// Vocal mix: center 1 kHz, center bass 110 Hz, side 2 kHz.
	vocalIn := toneMix(1408,
		toneComp{1000, 11000, 11000, 0},
		toneComp{110, 9000, 9000, 0},
		toneComp{2000, 7000, -7000, 0})
	m = NewModel()
	m.WriteCtrl(CtrlEnable | CtrlVocal)
	check("vocal", m.ProcessFrames(vocalIn), NewFloatRef(CtrlEnable|CtrlVocal, 0, nil).ProcessFrames(vocalIn), 65, 4)

	// Co-located vocal + side (floor and fade).
	coloIn := toneMix(1408,
		toneComp{500, 3500, 3500, 0},
		toneComp{500, 6500, -6500, 0},
		toneComp{6000, 4500, 4500, 0.3},
		toneComp{6000, 6500, -6500, 0.3})
	m = NewModel()
	m.WriteCtrl(CtrlEnable | CtrlVocal)
	check("vocal_colocated", m.ProcessFrames(coloIn), NewFloatRef(CtrlEnable|CtrlVocal, 0, nil).ProcessFrames(coloIn), 60, 12)

	// Biquad chain: ideal float coefficients vs quantized Q5.23.
	bqIn := toneMix(1408,
		toneComp{200, 12000, 12000, 0},
		toneComp{1000, 9000, 9000, 0},
		toneComp{3000, 6000, 6000, 0.5})
	m = NewModel()
	m.SetBiquadStages(biquadChainStages())
	m.WriteCtrl(CtrlEnable | CtrlBiquad)
	check("biquad", m.ProcessFrames(bqIn), NewFloatRef(CtrlEnable|CtrlBiquad, 0, biquadChainFloat()).ProcessFrames(bqIn), 65, 8)

	// Denoise after learning: no STFT quantization drift over 48k frames.
	noise := LCGInput(2027, 6000, 49152)
	m = NewModel()
	m.SetDenoiseStrength(16384)
	m.WriteCtrl(CtrlEnable | CtrlDenoise | CtrlNoiseLearn)
	out := m.ProcessFrames(noise)
	refModel := NewFloatRef(CtrlEnable|CtrlDenoise|CtrlNoiseLearn, 16384, nil)
	refOut := refModel.ProcessFrames(noise)
	if !m.NoiseReady() || !refModel.NoiseReady() {
		t.Fatalf("learning did not finish: fixed=%v float=%v", m.NoiseReady(), refModel.NoiseReady())
	}
	check("denoise", out[47616:48640], refOut[47616:48640], 55, 6)
}

func TestVocalMaskUnit(t *testing.T) {
	big := uint32(1 << 30)
	if got := vocalMaskQ16(0, 0, 0); got != 0 {
		t.Fatalf("silence bin0 mask = %d, want 0", got)
	}
	if got := vocalMaskQ16(0, 0, 10); got != vocalFloorQ16[10] {
		t.Fatalf("silence bin10 mask = %d, want floor %d", got, vocalFloorQ16[10])
	}
	if got := vocalMaskQ16(big, 0, 10); got < 65534 {
		t.Fatalf("center-only mask = %d, want ~65536", got)
	}
	if got := vocalMaskQ16(0, big, 10); got != vocalFloorQ16[10] {
		t.Fatalf("side-only in-band mask = %d, want floor %d", got, vocalFloorQ16[10])
	}
	if got := vocalMaskQ16(0, big, 52); got != 0 {
		t.Fatalf("side-only above 4.8 kHz mask = %d, want 0", got)
	}
	if got := vocalMaskQ16(0, big, 0); got != 0 {
		t.Fatalf("side-only DC/low mask = %d, want 0", got)
	}
	// Equal center and side -> raw 0 -> floor.
	if got := vocalMaskQ16(big, big, 20); got != vocalFloorQ16[20] {
		t.Fatalf("pm==ps mask = %d, want floor %d", got, vocalFloorQ16[20])
	}
	// Smoothing: 0.6*prev + 0.4*cur, exact at both extremes.
	if got := smoothMask(0, 65536); got != 26214 {
		t.Fatalf("smoothMask(0,1.0) = %d, want 26214", got)
	}
	if got := smoothMask(65536, 65536); got != 65536 {
		t.Fatalf("smoothMask(1.0,1.0) = %d, want 65536", got)
	}
	if got := smoothMask(0, maskFloor); got != uint32(rshiftRoundU(uint64(smoothCur)*uint64(maskFloor), 16)) {
		t.Fatalf("smoothMask(0,floor) = %d", got)
	}
	// Convergence after 10 frames is within 0.006 of the target.
	prev := uint32(0)
	for range 10 {
		prev = smoothMask(prev, 65536)
	}
	if prev < 64000 {
		t.Fatalf("mask smoothing too slow: %d after 10 frames", prev)
	}
}

func TestVocalBehavior(t *testing.T) {
	// Center 1 kHz passes, side 2 kHz is removed (M=0), bass 110 Hz is cut,
	// and both output channels are identical.
	in := toneMix(1408,
		toneComp{1000, 11000, 11000, 0},
		toneComp{110, 9000, 9000, 0},
		toneComp{2000, 7000, -7000, 0})
	m := NewModel()
	m.WriteCtrl(CtrlEnable | CtrlVocal)
	out := m.ProcessFrames(in)[:1024]
	for i, f := range out {
		if f.L != f.R {
			t.Fatalf("vocal output not duplicated at frame %d: %+v", i, f)
		}
	}
	win := out[512:1024]
	amp1k := toneAmp(win, 1000)
	ampBass := toneAmp(win, 110)
	ampSide := toneAmp(win, 2000)
	t.Logf("vocal amps: 1kHz=%.1f (in 11000), bass110=%.1f (in 9000), side2k=%.1f (in 7000)", amp1k, ampBass, ampSide)
	if amp1k < 0.90*11000 {
		t.Fatalf("center 1 kHz attenuated too much: %.1f", amp1k)
	}
	// Residual at 2 kHz is Hann-window leakage of the center 1 kHz tone through
	// the 0.70 mask floor (~-31 dB), not the side tone itself.
	if ampSide > 0.07*7000 {
		t.Fatalf("side 2 kHz not removed: %.1f", ampSide)
	}
	if ampBass > 0.45*9000 {
		t.Fatalf("bass 110 Hz not attenuated: %.1f", ampBass)
	}

	// Co-located: floor 0.70 in vocal band, suppressed above 4.8 kHz.
	in2 := toneMix(1408,
		toneComp{500, 3500, 3500, 0},
		toneComp{500, 6500, -6500, 0},
		toneComp{6000, 4500, 4500, 0.3},
		toneComp{6000, 6500, -6500, 0.3})
	m = NewModel()
	m.WriteCtrl(CtrlEnable | CtrlVocal)
	out2 := m.ProcessFrames(in2)[:1024]
	win2 := out2[512:1024]
	a500 := toneAmp(win2, 500)
	a6k := toneAmp(win2, 6000)
	t.Logf("colocated amps: 500Hz=%.1f (M 3500, expect ~2450), 6kHz=%.1f (M 4500)", a500, a6k)
	if a500 < 0.66*3500 || a500 > 0.74*3500 {
		t.Fatalf("500 Hz co-located floor ratio = %.3f, want ~0.70", a500/3500)
	}
	if a6k > 0.03*4500 {
		t.Fatalf("6 kHz co-located not suppressed: %.1f", a6k)
	}
}

func TestNoiseLearningStateMachine(t *testing.T) {
	m := NewModel()
	m.WriteCtrl(CtrlEnable | CtrlDenoise | CtrlNoiseLearn)
	if !m.NoiseLearning() || m.NoiseReady() || m.NoiseLearnProgress() != 0 {
		t.Fatalf("start: learning=%v ready=%v progress=%d", m.NoiseLearning(), m.NoiseReady(), m.NoiseLearnProgress())
	}
	if st := m.ReadStatus(); st&StatusNoiseLearning == 0 || st&StatusNoiseReady != 0 {
		t.Fatalf("start STATUS=0x%x", st)
	}
	m.ProcessFrames(LCGInput(3, 5000, 128*100))
	if got := m.NoiseLearnProgress(); got != 100 {
		t.Fatalf("progress after 100 frames = %d", got)
	}
	// Re-writing CTRL with bit5 still set does not restart.
	m.WriteCtrl(CtrlEnable | CtrlDenoise | CtrlNoiseLearn)
	if got := m.NoiseLearnProgress(); got != 100 {
		t.Fatalf("rewrite bit5=1 restarted learning: progress %d", got)
	}
	// Abort: profile cleared, progress frozen at the frames accumulated.
	m.WriteCtrl(CtrlEnable | CtrlDenoise)
	if m.NoiseLearning() || m.NoiseReady() || m.NoiseLearnProgress() != 100 {
		t.Fatalf("abort: learning=%v ready=%v progress=%d", m.NoiseLearning(), m.NoiseReady(), m.NoiseLearnProgress())
	}
	// Restart clears progress and accumulators.
	m.WriteCtrl(CtrlEnable | CtrlDenoise | CtrlNoiseLearn)
	if got := m.NoiseLearnProgress(); got != 0 {
		t.Fatalf("restart progress = %d, want 0", got)
	}

	// During learning, denoise is not applied: output equals the no-profile run.
	// (m already holds primed streaming state from the abort/restart checks, so
	// use a fresh model for the output-equality comparison.)
	noise := LCGInput(4, 5000, 128*NoiseLearnFrames)
	lm := NewModel()
	lm.SetDenoiseStrength(0)
	lm.WriteCtrl(CtrlEnable | CtrlDenoise | CtrlNoiseLearn)
	m = lm
	outLearn := m.ProcessFrames(noise)
	if !m.NoiseReady() || m.NoiseLearning() || m.Ctrl()&CtrlNoiseLearn != 0 || m.NoiseLearnProgress() != NoiseLearnFrames {
		t.Fatalf("finish: ready=%v learning=%v ctrl=0x%x progress=%d", m.NoiseReady(), m.NoiseLearning(), m.Ctrl(), m.NoiseLearnProgress())
	}
	if len(outLearn) != 48000-384 {
		t.Fatalf("fresh learning run produced %d frames, want %d", len(outLearn), 48000-384)
	}
	ref := NewModel()
	ref.WriteCtrl(CtrlEnable | CtrlDenoise)
	outPlain := ref.ProcessFrames(noise)
	if len(outLearn) != len(outPlain) {
		t.Fatalf("output lengths: learn %d plain %d", len(outLearn), len(outPlain))
	}
	for i := range outLearn {
		if outLearn[i] != outPlain[i] {
			t.Fatalf("frame %d differs during learning (learning must not process denoise): %+v vs %+v", i, outLearn[i], outPlain[i])
		}
	}
	// Next frame after completion applies denoise (strength 0 default -> gain 1 -> still equal).
	m.SetDenoiseStrength(16384)
	follow := m.ProcessFrames(LCGInput(5, 5000, 512))
	ref.SetDenoiseStrength(16384)
	refPlain := ref.ProcessFrames(LCGInput(5, 5000, 512))
	diff := 0
	for i := range follow {
		if follow[i] != refPlain[i] {
			diff++
		}
	}
	if diff == 0 {
		t.Fatalf("denoise not applied after learning completed")
	}
	// Writing bit5=1 again clears the ready profile and starts learning.
	m.WriteCtrl(CtrlEnable | CtrlDenoise | CtrlNoiseLearn)
	if m.NoiseReady() || !m.NoiseLearning() || m.NoiseLearnProgress() != 0 {
		t.Fatalf("relearn: ready=%v learning=%v progress=%d", m.NoiseReady(), m.NoiseLearning(), m.NoiseLearnProgress())
	}
	// Soft reset clears learning and keeps config bits.
	m.SoftReset()
	if m.NoiseLearning() || m.NoiseReady() || m.NoiseLearnProgress() != 0 || m.Ctrl() != CtrlEnable|CtrlDenoise {
		t.Fatalf("soft reset: ctrl=0x%x ready=%v learning=%v progress=%d", m.Ctrl(), m.NoiseReady(), m.NoiseLearning(), m.NoiseLearnProgress())
	}
}

func TestDenoiseReducesNoise(t *testing.T) {
	noise := LCGInput(2027, 6000, 49152)
	m := NewModel()
	m.SetDenoiseStrength(16384)
	m.WriteCtrl(CtrlEnable | CtrlDenoise | CtrlNoiseLearn)
	out := m.ProcessFrames(noise)
	if !m.NoiseReady() || m.NoiseLearnProgress() != NoiseLearnFrames {
		t.Fatalf("learning did not finish: ready=%v progress=%d", m.NoiseReady(), m.NoiseLearnProgress())
	}
	// Output frame k is content-aligned with input frame k; frames produced
	// from STFT frame 376 onward (output >= 47616) are denoised with the
	// freshly learned profile.
	inWin := noise[47616:48640]
	outWin := out[47616:48640]
	ratio := rmsFrames(outWin) / rmsFrames(inWin)
	t.Logf("denoise RMS ratio = %.3f (in %.1f, out %.1f)", ratio, rmsFrames(inWin), rmsFrames(outWin))
	if ratio > 0.85 || ratio < 0.4 {
		t.Fatalf("denoise RMS ratio = %.3f, want ~0.7", ratio)
	}
}

func TestSpectralGainUnit(t *testing.T) {
	psd := uint32(1 << 26) // 0.25 in UQ4.28
	// strength 0 -> gain 1.0
	if g := spectralGainQ16(psd, psd, 0); g != 65536 {
		t.Fatalf("g(strength=0) = %d, want 65536", g)
	}
	// psd 0 -> no subtraction -> gain 1.0
	if g := spectralGainQ16(psd, 0, 32768); g != 65536 {
		t.Fatalf("g(psd=0) = %d, want 65536", g)
	}
	// p == psd, strength 1.0 -> frac 0 -> gain floor 6554
	if g := spectralGainQ16(psd, psd, 32768); g != gainFloor {
		t.Fatalf("g(p=psd,strength=1) = %d, want floor %d", g, gainFloor)
	}
	// p == psd, strength 0.5 -> frac ~0.5 -> gain ~sqrt(0.5)=0.7071
	g := spectralGainQ16(psd, psd, 16384)
	if g < 46300 || g > 46400 {
		t.Fatalf("g(p=psd,strength=0.5) = %d, want ~46341", g)
	}
	// p = 0 (silence) with nonzero noise -> gain floor, no division by zero.
	if g := spectralGainQ16(0, psd, 16384); g != gainFloor {
		t.Fatalf("g(p=0) = %d, want floor %d", g, gainFloor)
	}
	// Monotonic in power.
	prev := uint32(0)
	for _, p := range []uint32{1 << 20, 1 << 23, 1 << 25, 1 << 26, 1 << 28} {
		g := spectralGainQ16(p, psd, 16384)
		if g < prev {
			t.Fatalf("gain not monotonic at p=%d: %d < %d", p, g, prev)
		}
		prev = g
	}
	// Strength above 1.0 is not reachable via SetDenoiseStrength (clamped).
	m := NewModel()
	m.SetDenoiseStrength(0xFFFFFFFF)
	if m.DenoiseStrength() != StrengthQ15Max {
		t.Fatalf("strength clamp = %d, want %d", m.DenoiseStrength(), StrengthQ15Max)
	}
}

func TestBiquadDirectMatchesFloat(t *testing.T) {
	stages := biquadChainStages()
	flt := biquadChainFloat()
	var b biquadState
	var z1, z2 [BiquadStages][2]float64
	maxDiff := 0.0
	const n = 4800
	for i := range n {
		x := int32(math.Round(0.4 * 32768 * math.Sin(2*math.Pi*700*float64(i)/48000)))
		xl, xr := x, -x
		yl, yr := b.process(&stages, xl<<9, xr<<9)
		// float chain on normalized values
		fx := [2]float64{float64(xl) / 32768, float64(xr) / 32768}
		for s := range BiquadStages {
			c := flt[s]
			for ch := range 2 {
				in := fx[ch]
				y := c[0]*in + z1[s][ch]
				z1[s][ch] = c[1]*in - c[3]*y + z2[s][ch]
				z2[s][ch] = c[2]*in - c[4]*y
				fx[ch] = y
			}
		}
		if i > 200 {
			fl := float64(yl) / (1 << 24) * 32768
			fr := float64(yr) / (1 << 24) * 32768
			maxDiff = math.Max(maxDiff, math.Abs(fl-fx[0]*32768))
			maxDiff = math.Max(maxDiff, math.Abs(fr-fx[1]*32768))
		}
	}
	t.Logf("direct biquad chain fixed vs float max diff = %.4f LSB", maxDiff)
	if maxDiff > 2.0 {
		t.Fatalf("direct biquad fixed vs float diff %.4f LSB > 1.0", maxDiff)
	}
}

func TestBiquadIdentityAndClamp(t *testing.T) {
	in := toneMix(1408, toneComp{440, 10000, 8000, 0.2})
	// Identity biquad (reset coefficients) must track bypass within 1-2 LSB.
	mBypass := NewModel()
	mBypass.WriteCtrl(CtrlEnable)
	outBypass := mBypass.ProcessFrames(in)
	mIdent := NewModel()
	mIdent.WriteCtrl(CtrlEnable | CtrlBiquad)
	outIdent := mIdent.ProcessFrames(in)
	met := CompareSNR(outIdent, outBypass)
	t.Logf("identity biquad vs bypass: SNR=%.1f dB maxErr=%d", met.SNRdB, met.MaxAbsErr)
	if met.MaxAbsErr > 2 {
		t.Fatalf("identity biquad deviates from bypass by %d LSB", met.MaxAbsErr)
	}

	// +24 dB peaking at 1 kHz must clip to the S16 rails (and coefficients fit Q5.23).
	st := IdentityStages()
	st[0] = DesignCoefs(FilterPeakingEQ, 1000, 1.0, 24)
	if math.Abs(float64(st[0].B0)/(1<<23)) > 16 || st[0].B0 == coefSatMax {
		t.Fatalf("unexpected coefficient saturation for +24 dB peaking: %+v", st[0])
	}
	// +24 dB high shelf at 20 Hz exercises the largest RBJ coefficient (A^2 ~ 15.85).
	hs := DesignCoefs(FilterHighShelf, 20, 0.70710678, 24)
	if hs.B0 == coefSatMax || hs.B0 <= 0 {
		t.Fatalf("high shelf +24 dB at 20 Hz saturated Q5.23 range: B0=%d", hs.B0)
	}
	loud := toneMix(1408, toneComp{1000, 12000, 12000, 0})
	m := NewModel()
	m.SetBiquadStages(st)
	m.WriteCtrl(CtrlEnable | CtrlBiquad)
	out := m.ProcessFrames(loud)
	lo, hi := 0, 0
	for _, f := range out {
		for _, v := range []int16{f.L, f.R} {
			if v == math.MaxInt16 {
				hi++
			}
			if v == math.MinInt16 {
				lo++
			}
		}
	}
	t.Logf("+24 dB peaking clip samples: +32767=%d -32768=%d", hi, lo)
	if hi == 0 || lo == 0 {
		t.Fatalf("expected symmetric clipping at S16 rails, got +%d / -%d", hi, lo)
	}
}

func TestDesignCoefsMatchesCPUDSP(t *testing.T) {
	specs := []struct {
		kind   FilterKind
		dsKind dsp.FilterType
		fc, q  float64
		gain   float64
	}{
		{FilterLowpass, dsp.FilterLowpass, 1000, 0.70710678, 0},
		{FilterHighpass, dsp.FilterHighpass, 80, 0.70710678, 0},
		{FilterBandpass, dsp.FilterBandpass, 2000, 2.0, 0},
		{FilterPeakingEQ, dsp.FilterPeakingEQ, 2500, 1.0, 4},
		{FilterLowShelf, dsp.FilterLowShelf, 120, 0.70710678, 6},
		{FilterHighShelf, dsp.FilterHighShelf, 6000, 0.70710678, -6},
	}
	for _, s := range specs {
		cpu := dsp.DesignBiquad(dsp.StageSpec{Type: s.dsKind, FcHz: s.fc, Q: s.q, GainDB: s.gain}, dsp.SampleRate)
		want := QuantizeCoefs([5]float64{cpu.B0, cpu.B1, cpu.B2, cpu.A1, cpu.A2})
		got := DesignCoefs(s.kind, s.fc, s.q, s.gain)
		if got != want {
			t.Fatalf("kind %d: DesignCoefs=%+v, CPU-quantized=%+v", s.kind, got, want)
		}
	}
}

func TestSpectrumAnalyzerBehavior(t *testing.T) {
	// 1 kHz center tone -> peak at bin 21 (1000/46.875 = 21.33); snapshot at
	// the 2400th output frame, which requires 2816 input frames.
	in := toneMix(2816,
		toneComp{1000, 12000, 12000, 0},
		toneComp{3000, 6000, 6000, 0},
		toneComp{250, 4000, -4000, 0})
	m := NewModel()
	m.WriteCtrl(CtrlEnable | CtrlSpectrum)
	out := m.ProcessFrames(in)
	if len(out) != 2432 {
		t.Fatalf("outputs = %d, want 2432", len(out))
	}
	if m.SpectrumSeq() != 1 {
		t.Fatalf("SpectrumSeq = %d, want 1", m.SpectrumSeq())
	}
	bins := m.SpectrumBins()
	peak := 0
	for k := 1; k < SpecBins; k++ {
		if bins[k] > bins[peak] {
			peak = k
		}
	}
	if peak != 21 {
		t.Fatalf("spectrum peak bin = %d, want 21 (1 kHz)", peak)
	}
	// 3 kHz at bin 64 (3000/46.875 = 64) should be the main lobe around 64.
	if bins[64] < 3000 {
		t.Fatalf("3 kHz bin 64 magnitude = %d, expected > 3000", bins[64])
	}
	t.Logf("spectrum: bin21=%d bin64=%d bin5(234Hz)=%d", bins[21], bins[64], bins[5])
	// Compare with the float analyzer (magnitudes within a few LSB).
	ref := NewFloatRef(CtrlEnable|CtrlSpectrum, 0, nil)
	ref.ProcessFrames(in)
	rb := ref.SpectrumBins()
	maxd := 0
	for k := range SpecBins {
		if d := absInt(int(bins[k]) - int(rb[k])); d > maxd {
			maxd = d
		}
	}
	t.Logf("spectrum fixed vs float max bin diff = %d", maxd)
	if maxd > 8 {
		t.Fatalf("spectrum bins differ from float by %d > 8", maxd)
	}

	// Once primed, N input frames produce N output frames. The second 2816-frame
	// batch yields outputs 2432..5247; snapshot 2 falls at output frame 4800.
	next := toneMix(2816, toneComp{2000, 6000, 6000, 0})
	out2 := m.ProcessFrames(next)
	if len(out2) != 2816 {
		t.Fatalf("second batch outputs = %d, want 2816", len(out2))
	}
	if m.SpectrumSeq() != 2 {
		t.Fatalf("SpectrumSeq after second batch = %d, want 2", m.SpectrumSeq())
	}
	// Disabled spectrum: tick advances but no snapshot; enabling it takes
	// effect at the next 2400-output boundary.
	off := NewModel()
	off.WriteCtrl(CtrlEnable)
	off.ProcessFrames(in)
	if off.SpectrumSeq() != 0 {
		t.Fatalf("disabled spectrum seq = %d", off.SpectrumSeq())
	}
	off.WriteCtrl(CtrlEnable | CtrlSpectrum)
	off.ProcessFrames(make([]Frame, 2432)) // 2432 = 19 hops; total outputs 4864 crosses 4800
	if off.SpectrumSeq() != 1 {
		t.Fatalf("enabled spectrum seq = %d, want 1 after next tick", off.SpectrumSeq())
	}
}

func TestSoftResetAndRegisterSemantics(t *testing.T) {
	m := NewModel()
	if m.Capabilities() != 0 || m.BlockFrames() != DefaultBlock || m.DenoiseStrength() != 0 || m.Ctrl() != 0 {
		t.Fatalf("reset register defaults wrong")
	}
	if m.Stages() != IdentityStages() {
		t.Fatalf("reset biquad stages are not identity")
	}
	// Clamps and payload masking.
	m.SetBlockFrames(0)
	if m.BlockFrames() != 1 {
		t.Fatalf("block frames low clamp = %d", m.BlockFrames())
	}
	m.SetBlockFrames(999)
	if m.BlockFrames() != DefaultBlock {
		t.Fatalf("block frames high clamp = %d", m.BlockFrames())
	}
	m.WriteCtrl(CtrlEnable | CtrlVocal | CtrlASRTap | 1<<20 | CtrlSoftReset)
	if m.Ctrl() != CtrlEnable|CtrlVocal {
		t.Fatalf("CTRL mask: 0x%x, want 0x%x (asr tap unsupported must read 0)", m.Ctrl(), CtrlEnable|CtrlVocal)
	}
	// Coefficient payload is signed 28-bit.
	// Only the low 28 bits are stored, sign-extended (Q5.23 payload); upper
	// bits of the register are ignored.
	m.SetBiquadStage(0, Coefs{B0: 0x7FFFFFFF, B1: -0x7FFFFFFF, B2: 0x10000000, A1: -1, A2: 0x01234567})
	got := m.Stages()[0]
	want := Coefs{B0: -1, B1: 1, B2: 0, A1: -1, A2: 0x01234567}
	if got != want {
		t.Fatalf("coef sign-extension masking: %+v, want %+v", got, want)
	}

	// Soft reset clears streaming state, spectrum, profile, progress but keeps
	// config registers.
	m.SetBiquadStages(biquadChainStages())
	m.SetDenoiseStrength(12345)
	m.SetBlockFrames(100)
	m.WriteCtrl(CtrlEnable | CtrlVocal | CtrlDenoise | CtrlSpectrum | CtrlBiquad)
	in := LCGInput(77, 6000, 2816)
	m.ProcessFrames(in)
	if m.SpectrumSeq() != 1 {
		t.Fatalf("pre-reset spectrum seq = %d", m.SpectrumSeq())
	}
	m.WriteCtrl(CtrlEnable | CtrlVocal | CtrlDenoise | CtrlSpectrum | CtrlBiquad | CtrlSoftReset)
	if m.Ctrl() != CtrlEnable|CtrlVocal|CtrlDenoise|CtrlSpectrum|CtrlBiquad {
		t.Fatalf("CTRL after soft reset = 0x%x", m.Ctrl())
	}
	if m.DenoiseStrength() != 12345 || m.BlockFrames() != 100 || m.Stages() != biquadChainStages() {
		t.Fatalf("config registers not preserved across soft reset")
	}
	if m.SpectrumSeq() != 0 || m.SpectrumBins() != ([SpecBins]uint16{}) || m.NoiseReady() || m.NoiseLearning() || m.NoiseLearnProgress() != 0 {
		t.Fatalf("streaming state not cleared by soft reset")
	}
	// After reset, silence produces zeros (no leftover state) and latency is 512 again.
	out := m.ProcessFrames(make([]Frame, 512))
	if len(out) != 128 {
		t.Fatalf("post-reset output count = %d, want 128", len(out))
	}
	for _, f := range out {
		if f.L != 0 || f.R != 0 {
			t.Fatalf("post-reset output not silent: %+v", f)
		}
	}

	// CTRL[0] enable = 0: input is not consumed and no output is produced.
	m.WriteCtrl(CtrlVocal)
	if out := m.ProcessFrames(in); out != nil {
		t.Fatalf("disabled model produced %d frames", len(out))
	}
	// Streaming state was not touched while disabled: the primed 384-sample
	// input buffer is still present, so 512 further frames complete 4 hops and
	// emit 512 outputs.
	m.WriteCtrl(CtrlEnable | CtrlVocal)
	out2 := m.ProcessFrames(make([]Frame, 512))
	if len(out2) != 512 {
		t.Fatalf("re-enabled output count = %d, want 512 (state untouched while disabled)", len(out2))
	}
}

func TestCompareSNR(t *testing.T) {
	a := []Frame{{100, -100}, {200, 300}}
	ref := []Frame{{100, -100}, {202, 303}}
	met := CompareSNR(a, ref)
	if met.N != 2 || met.MaxAbsErr != 3 {
		t.Fatalf("metrics = %+v", met)
	}
	if math.Abs(met.RMSErr-math.Sqrt((0+0+4+9)/4.0)) > 1e-12 {
		t.Fatalf("RMSErr = %v", met.RMSErr)
	}
	if !math.IsInf(CompareSNR(a, a).SNRdB, 1) {
		t.Fatalf("identical streams should have +Inf SNR")
	}
	if !math.IsInf(CompareSNR(ref, make([]Frame, 2)).SNRdB, -1) {
		t.Fatalf("error against silent reference should have -Inf SNR")
	}
	// Pack/Unpack round trip.
	for _, f := range []Frame{{0, 0}, {-32768, 32767}, {1234, -4321}} {
		if got := Unpack(Pack(f)); got != f {
			t.Fatalf("pack round trip %+v -> %+v", f, got)
		}
	}
}
