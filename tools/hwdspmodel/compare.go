package hwdspmodel

import "math"

// SNRMetrics summarizes the difference between a fixed-point output stream
// (got) and a reference stream (ref).
type SNRMetrics struct {
	N         int     // number of frames compared
	MaxAbsErr int     // maximum |got-ref| over both channels, in S16 LSB
	RMSErr    float64 // RMS error in S16 LSB
	SigRMS    float64 // RMS of ref in S16 LSB
	SNRdB     float64 // 10*log10(signal energy / error energy); +Inf if identical, -Inf if ref silent
}

// CompareSNR compares got against ref over min(len(got),len(ref)) frames.
func CompareSNR(got, ref []Frame) SNRMetrics {
	n := len(got)
	if len(ref) < n {
		n = len(ref)
	}
	var sigE, errE float64
	maxErr := 0
	for i := range n {
		for _, d := range [2]int32{int32(got[i].L) - int32(ref[i].L), int32(got[i].R) - int32(ref[i].R)} {
			a := int(d)
			if a < 0 {
				a = -a
			}
			if a > maxErr {
				maxErr = a
			}
			errE += float64(d) * float64(d)
		}
		sigE += float64(ref[i].L)*float64(ref[i].L) + float64(ref[i].R)*float64(ref[i].R)
	}
	m := SNRMetrics{N: n, MaxAbsErr: maxErr}
	if n > 0 {
		m.RMSErr = math.Sqrt(errE / float64(2*n))
		m.SigRMS = math.Sqrt(sigE / float64(2*n))
	}
	switch {
	case n == 0:
		m.SNRdB = 0
	case errE == 0:
		m.SNRdB = math.Inf(1)
	case sigE == 0:
		m.SNRdB = math.Inf(-1)
	default:
		m.SNRdB = 10 * math.Log10(sigE/errE)
	}
	return m
}

// MaxAbsDiff returns the maximum absolute per-channel S16 difference.
func MaxAbsDiff(got, ref []Frame) int {
	return CompareSNR(got, ref).MaxAbsErr
}
