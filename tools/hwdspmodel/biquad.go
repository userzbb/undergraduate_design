package hwdspmodel

import "math"

// Coefs holds one normalized (a0 = 1) biquad stage quantized to signed 24-bit
// Q5.23 (signed 28-bit payload in the low 28 bits of the register; 1.0 =
// 1<<23, range +-16). B0,B1,B2,A1,A2 match the Go normalized form:
//
//	y[n] = B0*x[n] + B1*x[n-1] + B2*x[n-2] - A1*y[n-1] - A2*y[n-2]
type Coefs struct {
	B0, B1, B2, A1, A2 int32
}

// Stages is the fixed 6-stage coefficient set (offset 0x0020..0x0097).
type Stages [BiquadStages]Coefs

// IdentityStages returns reset coefficients: b0 = 1.0, everything else 0.
func IdentityStages() Stages {
	var s Stages
	for i := range s {
		s[i].B0 = 1 << Q23
	}
	return s
}

// FilterKind matches the ZAS1 Stage type enum (0..5).
type FilterKind int

const (
	FilterLowpass FilterKind = iota
	FilterHighpass
	FilterBandpass
	FilterPeakingEQ
	FilterLowShelf
	FilterHighShelf
)

// DesignCoefsFloat computes RBJ Audio EQ Cookbook coefficients (normalized,
// a0 = 1) for 48 kHz. Same formulas as internal/dsp.DesignBiquad.
func DesignCoefsFloat(kind FilterKind, fcHz, q, gainDB float64) [5]float64 {
	const fs = float64(SampleRate)
	fc := fcHz
	if fc < 1 {
		fc = 1
	}
	if fc > fs/2-1 {
		fc = fs/2 - 1
	}
	if q <= 0 {
		q = math.Sqrt2 / 2
	}
	w0 := 2 * math.Pi * fc / fs
	cosw := math.Cos(w0)
	sinw := math.Sin(w0)
	alpha := sinw / (2 * q)
	a0 := 1 + alpha
	var b0, b1, b2, a1, a2 float64
	switch kind {
	case FilterLowpass:
		b0 = (1 - cosw) / 2
		b1 = 1 - cosw
		b2 = (1 - cosw) / 2
		a1 = -2 * cosw
		a2 = 1 - alpha
	case FilterHighpass:
		b0 = (1 + cosw) / 2
		b1 = -(1 + cosw)
		b2 = (1 + cosw) / 2
		a1 = -2 * cosw
		a2 = 1 - alpha
	case FilterBandpass:
		b0 = alpha
		b1 = 0
		b2 = -alpha
		a1 = -2 * cosw
		a2 = 1 - alpha
	case FilterPeakingEQ:
		A := math.Pow(10, gainDB/40)
		b0 = 1 + alpha*A
		b1 = -2 * cosw
		b2 = 1 - alpha*A
		a0 = 1 + alpha/A
		a1 = -2 * cosw
		a2 = 1 - alpha/A
	case FilterLowShelf:
		A := math.Pow(10, gainDB/40)
		s := 2 * math.Sqrt(A) * alpha
		b0 = A * ((A + 1) - (A-1)*cosw + s)
		b1 = 2 * A * ((A - 1) - (A+1)*cosw)
		b2 = A * ((A + 1) - (A-1)*cosw - s)
		a0 = (A + 1) + (A-1)*cosw + s
		a1 = -2 * ((A - 1) + (A+1)*cosw)
		a2 = (A + 1) + (A-1)*cosw - s
	case FilterHighShelf:
		A := math.Pow(10, gainDB/40)
		s := 2 * math.Sqrt(A) * alpha
		b0 = A * ((A + 1) + (A-1)*cosw + s)
		b1 = -2 * A * ((A - 1) + (A+1)*cosw)
		b2 = A * ((A + 1) + (A-1)*cosw - s)
		a0 = (A + 1) - (A-1)*cosw + s
		a1 = 2 * ((A - 1) - (A+1)*cosw)
		a2 = (A + 1) - (A-1)*cosw - s
	default:
		return [5]float64{1, 0, 0, 0, 0}
	}
	inv := 1 / a0
	return [5]float64{b0 * inv, b1 * inv, b2 * inv, a1 * inv, a2 * inv}
}

// QuantizeCoefs rounds float coefficients to Q4.20 signed 24-bit.
func QuantizeCoefs(f [5]float64) Coefs {
	q := func(v float64) int32 {
		r := math.Round(v * (1 << Q23))
		if r > coefSatMax {
			r = coefSatMax
		}
		if r < coefSatMin {
			r = coefSatMin
		}
		return int32(r)
	}
	return Coefs{B0: q(f[0]), B1: q(f[1]), B2: q(f[2]), A1: q(f[3]), A2: q(f[4])}
}

// DesignCoefs designs and quantizes one stage.
func DesignCoefs(kind FilterKind, fcHz, q, gainDB float64) Coefs {
	return QuantizeCoefs(DesignCoefsFloat(kind, fcHz, q, gainDB))
}

// biquadState holds per-stage, per-channel direct-form-II-transposed states.
// Data is signed 32-bit Q8.24 (1.0 = 2^24); coefficients are Q4.20; products
// and states are signed 64-bit in units of 2^-47 (Q23.47). With |x| <= 2^31
// and |coef| <= 2^27 each product is <= 2^58 and states stay below 2^60, so
// the int64 accumulator cannot overflow.
type biquadState struct {
	s1 [BiquadStages][2]int64
	s2 [BiquadStages][2]int64
}

func (b *biquadState) reset() {
	*b = biquadState{}
}

// process runs one stereo sample (Q8.24 signed 32-bit) through all 6 stages:
//
//	acc = x*B0 + s1
//	y   = sat32(round(acc / 2^23))            // Q8.24 output
//	n1  = x*B1 - A1*y + s2
//	n2  = x*B2 - A2*y
//	s1, s2 = n1, n2
func (b *biquadState) process(stages *Stages, l, r int32) (int32, int32) {
	x := [2]int64{int64(l), int64(r)}
	for s := range BiquadStages {
		c := stages[s]
		for ch := range 2 {
			in := x[ch]
			acc := in*int64(c.B0) + b.s1[s][ch]
			y := int64(satI32(rshiftRound(acc, bqFracCoef))) // Q23.47 -> Q8.24
			n1 := in*int64(c.B1) - int64(c.A1)*y + b.s2[s][ch]
			n2 := in*int64(c.B2) - int64(c.A2)*y
			b.s1[s][ch] = n1
			b.s2[s][ch] = n2
			x[ch] = y
		}
	}
	return int32(x[0]), int32(x[1])
}
