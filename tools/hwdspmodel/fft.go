package hwdspmodel

// Fixed-point radix-2 decimation-in-time FFT sharing one twiddle table.
//
// Data: int32 arrays holding signed 24-bit Q2.21 values.
// Twiddles: int32 Q2.16 (18-bit signed, 1.0 = 65536) from twRe1024/twIm1024.
// N=512 uses the 1024 table with stride 2; N=1024 with stride 1.
//
// Forward (both N): every stage scales by 1/2 (round-half-up), so a 512-point
// forward transform returns X/512.
// Inverse (N=512 only in the pipeline): twiddles are conjugated and stages
// 3,5,7,9 (1-based) scale by 1/2, so the inverse output is (1/16)*IDFT_sum(F).
// With F = X/512 the net synthesis output equals x_windowed/16, which the OLA
// gain (32/3 = 16 * 2/3) restores.

var rev512 = bitReverseTable(512)
var rev1024 = bitReverseTable(1024)

func bitReverseTable(n int) []int32 {
	bits := 0
	for 1<<bits < n {
		bits++
	}
	rev := make([]int32, n)
	for i := range n {
		r := 0
		x := i
		for b := 0; b < bits; b++ {
			r = (r << 1) | (x & 1)
			x >>= 1
		}
		rev[i] = int32(r)
	}
	return rev
}

// fftFixed transforms re/im in place. len(re) must be 512 or 1024 and equal
// len(im); inverse is only defined for 512.
func fftFixed(re, im []int32, inverse bool) {
	n := len(re)
	var rev []int32
	switch n {
	case 512:
		rev = rev512
	case 1024:
		rev = rev1024
		if inverse {
			panic("hwdsp: inverse fixed FFT is only defined for N=512")
		}
	default:
		panic("hwdsp: unsupported fixed FFT size")
	}
	for i := range n {
		j := int(rev[i])
		if j > i {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	stride := len(twRe1024) / (n / 2) // 512 -> 2, 1024 -> 1
	stage := 0
	for size := 2; size <= n; size <<= 1 {
		stage++
		half := size >> 1
		step := n / size
		// Forward scales every stage; inverse scales stages 3,5,7,9.
		shift := !inverse || (stage >= 3 && stage%2 == 1)
		for start := 0; start < n; start += size {
			for j := 0; j < half; j++ {
				idx := j * step * stride
				wr := int64(twRe1024[idx])
				wi := int64(twIm1024[idx])
				if !inverse {
					wi = -wi
				}
				a := start + j
				b := a + half
				ar, ai := int64(re[a]), int64(im[a])
				br, bi := int64(re[b]), int64(im[b])
				tr := sat24(rshiftRound(br*wr-bi*wi, 16))
				ti := sat24(rshiftRound(br*wi+bi*wr, 16))
				var a0, a1, b0, b1 int64
				if shift {
					a0 = rshiftRound(ar+int64(tr), 1)
					a1 = rshiftRound(ai+int64(ti), 1)
					b0 = rshiftRound(ar-int64(tr), 1)
					b1 = rshiftRound(ai-int64(ti), 1)
				} else {
					a0 = ar + int64(tr)
					a1 = ai + int64(ti)
					b0 = ar - int64(tr)
					b1 = ai - int64(ti)
				}
				re[a], im[a] = sat24(a0), sat24(a1)
				re[b], im[b] = sat24(b0), sat24(b1)
			}
		}
	}
}
