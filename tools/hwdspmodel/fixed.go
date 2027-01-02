// Package hwdsp is the fixed-point reference model for the hardware DSP
// accelerator (audio_dsp_top, AXI4-Stream + AXI DMA, contract hw-dsp v1.0).
//
// It emulates the intended RTL integer arithmetic bit-exactly:
//   - STFT 512 Hann hop 128 (latency 512 frames), FFT data 24-bit Q2.21
//   - vocal extraction: low-cut 70-180 Hz smoothstep, mask floor 0.70 over
//     150-4000 Hz, 0.6/0.4 mask smoothing
//   - denoise: 375-frame noise learn, spectral subtraction (6/4 power
//     smoothing, sqrt gain, gain floor 0.1)
//   - 6-stage biquad, data Q8.16, coefficients Q4.20
//   - 1024-point spectrum (512 bins) every 2400 output frames
//   - S16 clamp
//
// See specs/001-audio-studio/contracts/hw-dsp.md and docs/hw-dsp.md.
package hwdspmodel

import "math"

// Global constants fixed by the contract.
const (
	SampleRate = 48000

	FrameSize = 512 // STFT frame size
	Hop       = 128 // STFT hop
	Latency   = 512 // algorithmic latency in frames (4 hops)
	Bins      = FrameSize/2 + 1

	NoiseLearnFrames = 375 // frames accumulated per noise profile (1 s)

	SpecFrameSize = 1024
	SpecBins      = SpecFrameSize / 2 // 512 bins, 0..24 kHz
	SpecPeriod    = 2400              // output frames per spectrum update (20 Hz)

	BiquadStages = 6
)

// Fixed-point formats (bits are raw integers; "1.0" reference value in parens).
const (
	Q21 = 21 // spectral / STFT sample domain: signed 24-bit Q2.21 (1.0 = 2^21)
	Q16 = 16 // twiddles (18-bit Q2.16), masks (u17 Q1.16), gains (u17 Q1.16), time data Q8.16
	Q23 = 23 // biquad coefficients: signed 28-bit Q5.23 in low 28 bits of the 32-bit register (1.0 = 2^23, range +-16)
	Q15 = 15 // Hann windows: signed 16-bit Q1.15 (1.0 = 32767)
)

// Fixed arithmetic constants derived from the contract.
const (
	// Mask smoothing: 0.6/0.4 in Q1.16 (sum is exactly 65536).
	smoothPrev uint32 = 39322
	smoothCur  uint32 = 26214

	// floor(0.70 * 65536) = 45875 (0.6999969); maximum of vocalFloorQ16[].
	maskFloor uint32 = 45875

	// Minimum denoise gain 0.1 in Q1.16: round(0.1 * 65536) = 6554.
	gainFloor uint32 = 6554

	// Reconstruction gain: inverse FFT has 4 right-shifts (1/16), so the OLA
	// output is scaled by 16 * invGain = 16 * (1/1.5) = 32/3 in Q6.16.
	olaGainQ16 int64 = 699051 // round(32/3 * 65536)

	// FFT widths.
	fftDataBits  = 24
	fftSatMax    = (1 << (fftDataBits - 1)) - 1
	fftSatMin    = -(1 << (fftDataBits - 1))
	olaSatMax    = (1 << 25) - 1
	olaSatMin    = -(1 << 25)
	bqSatMax32   = (1 << 31) - 1
	bqSatMin32   = -(1 << 31)
	coefSatMax   = (1 << 27) - 1 // Q5.23 coefficient payload limit (signed 28-bit, max +15.999999)
	coefSatMin   = -(1 << 27)
	bqFracData   = 24 // biquad sample format Q8.24 (signed 32-bit, 1.0 = 1<<24)
	bqFracCoef   = 23 // biquad coefficient format Q5.23 (signed 28-bit, 1.0 = 1<<23)
	strengthMax  = 32768
	noiseEpsQ28  = 1 // 1 LSB of UQ4.28
	vocalPwrMax  = 0xFFFFFFFF
	maskOneQ16   = 65536
	noiseEpsQ28U = uint64(noiseEpsQ28)
)

// Package-level windows/twiddles from tables.go:
//   hann512, hann1024 [N]int16 Q1.15
//   twRe1024, twIm1024 [512]int32 Q2.16 (full circle 1024; N=512 uses stride 2)
//   lowCutBin1 uint32 (Q1.16 weight at bin 1)

// rshiftRound is round-half-up arithmetic right shift: (v + 2^(s-1)) >> s.
func rshiftRound(v int64, s uint) int64 {
	return (v + (int64(1) << (s - 1))) >> s
}

// rshiftRoundU is the unsigned form of rshiftRound.
func rshiftRoundU(v uint64, s uint) uint64 {
	return (v + (uint64(1) << (s - 1))) >> s
}

func satRange(v, lo, hi int64) int64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// sat24 saturates to signed 24 bits (Q2.21 / Q8.16 / Q4.20 payload range).
func sat24(v int64) int32 {
	return int32(satRange(v, fftSatMin, fftSatMax))
}

// satI32 saturates to signed 32 bits (biquad data Q8.24).
func satI32(v int64) int32 {
	return int32(satRange(v, bqSatMin32, bqSatMax32))
}

// sat26 saturates to signed 26 bits (OLA accumulator Q4.21).
func sat26(v int64) int32 {
	return int32(satRange(v, olaSatMin, olaSatMax))
}

// satU32 saturates to unsigned 32 bits (UQ4.28 power values).
func satU32(v int64) uint32 {
	if v < 0 {
		return 0
	}
	if v > int64(vocalPwrMax) {
		return vocalPwrMax
	}
	return uint32(v)
}

// satU32FromU64 saturates a uint64 to unsigned 32 bits.
func satU32U(v uint64) uint32 {
	if v > uint64(vocalPwrMax) {
		return vocalPwrMax
	}
	return uint32(v)
}

// clamp16 rounds and saturates to signed 16-bit PCM.
func clamp16(v int64) int16 {
	if v > math.MaxInt16 {
		return math.MaxInt16
	}
	if v < math.MinInt16 {
		return math.MinInt16
	}
	return int16(v)
}

// isqrt returns floor(sqrt(x)).
func isqrt(x uint64) uint64 {
	if x == 0 {
		return 0
	}
	r := uint64(math.Sqrt(float64(x)))
	for (r+1)*(r+1) <= x && r < (1<<32)-1 {
		r++
	}
	for r*r > x {
		r--
	}
	return r
}

// powerQ28 returns |re + j*im|^2 in UQ4.28 (saturated) from Q2.21 components.
func powerQ28(re, im int32) uint32 {
	sq := uint64(int64(re)*int64(re)) + uint64(int64(im)*int64(im))
	return satU32U(rshiftRoundU(sq, 14))
}

// spectralGainQ16 computes the denoise gain for one bin:
//
//	an    = satU32(round(strengthQ15 * psdQ28 / 2^15))
//	frac  = an >= den ? 0 : floor((den - an) << 16 / den),  den = p + 1
//	g     = max(floor(sqrt(frac << 16)), gainFloor)
func spectralGainQ16(pQ28, psdQ28, strengthQ15 uint32) uint32 {
	an := satU32U(rshiftRoundU(uint64(strengthQ15)*uint64(psdQ28), 15))
	den := uint64(pQ28) + noiseEpsQ28U
	var frac uint64
	if uint64(an) >= den {
		frac = 0
	} else {
		frac = ((den - uint64(an)) << 16) / den
		if frac > maskOneQ16 {
			frac = maskOneQ16
		}
	}
	g := isqrt(frac << 16)
	if g > maskOneQ16 {
		g = maskOneQ16
	}
	if g < uint64(gainFloor) {
		g = uint64(gainFloor)
	}
	return uint32(g)
}

// vocalMaskQ16 computes the unsmoothed (pre-smoothing) vocal target mask in
// UQ1.16 for bin k (bin center frequency k * 93.75 Hz):
//
//	raw    = pm <= ps ? 0 : min(floor(((pm-ps) << 16) / (pm+ps+1)), 65536)
//	floored = max(raw, vocalFloorQ16[k])     // 0.70 * band(k), band = 1 in 200..4000 Hz
//	mask   = round(floored * vocalWeightQ16[k] / 2^16)  // low-cut smoothstep 70-180 Hz
func vocalMaskQ16(pm, ps uint32, k int) uint32 {
	var raw uint64
	if pm > ps {
		num := uint64(pm-ps) << 16
		den := uint64(pm) + uint64(ps) + 1
		raw = num / den
		if raw > maskOneQ16 {
			raw = maskOneQ16
		}
	}
	m := uint32(raw)
	if fl := vocalFloorQ16[k]; m < fl {
		m = fl
	}
	w := vocalWeightQ16[k]
	if w >= maskOneQ16 {
		return m
	}
	return uint32(rshiftRoundU(uint64(m)*uint64(w), 16))
}

// smoothMask applies the 0.6*prev + 0.4*cur smoothing in UQ1.16.
func smoothMask(prev, cur uint32) uint32 {
	v := uint64(smoothPrev)*uint64(prev) + uint64(smoothCur)*uint64(cur) + (1 << 15)
	v >>= 16
	if v > maskOneQ16 {
		v = maskOneQ16
	}
	return uint32(v)
}

// smoothPower applies the same 0.6/0.4 smoothing to a UQ4.28 power value.
func smoothPower(prev, cur uint32) uint32 {
	v := (uint64(smoothPrev)*uint64(prev) + uint64(smoothCur)*uint64(cur) + (1 << 15)) >> 16
	return satU32U(v)
}
