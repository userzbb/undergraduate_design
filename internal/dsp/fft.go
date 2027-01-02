package dsp

import (
	"fmt"
	"math"
)

// FFTPlan holds precomputed tables for a fixed power-of-two transform length.
type FFTPlan struct {
	n      int
	rev    []int
	cosTab []float64
	sinTab []float64
}

// NewFFTPlan builds a plan for length n (must be a power of two, >= 2).
func NewFFTPlan(n int) (*FFTPlan, error) {
	if n < 2 || n&(n-1) != 0 {
		return nil, fmt.Errorf("dsp: FFT size %d is not a power of two >= 2", n)
	}
	bits := 0
	for 1<<bits < n {
		bits++
	}
	rev := make([]int, n)
	for i := 0; i < n; i++ {
		r := 0
		x := i
		for b := 0; b < bits; b++ {
			r = (r << 1) | (x & 1)
			x >>= 1
		}
		rev[i] = r
	}
	half := n / 2
	cosTab := make([]float64, half)
	sinTab := make([]float64, half)
	for k := 0; k < half; k++ {
		ang := 2 * math.Pi * float64(k) / float64(n)
		cosTab[k] = math.Cos(ang)
		sinTab[k] = math.Sin(ang)
	}
	return &FFTPlan{n: n, rev: rev, cosTab: cosTab, sinTab: sinTab}, nil
}

// Len returns the transform length.
func (p *FFTPlan) Len() int { return p.n }

// Forward performs an in-place complex forward FFT on re/im (length p.n).
func (p *FFTPlan) Forward(re, im []float64) {
	p.transform(re, im, false, false)
}

// Inverse performs an in-place complex inverse FFT on re/im (length p.n),
// including the 1/n scaling.
func (p *FFTPlan) Inverse(re, im []float64) {
	p.transform(re, im, true, true)
}

func (p *FFTPlan) transform(re, im []float64, inverse, scale bool) {
	n := p.n
	for i := 0; i < n; i++ {
		j := p.rev[i]
		if j > i {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		half := size >> 1
		step := n / size
		for start := 0; start < n; start += size {
			k := 0
			for j := 0; j < half; j++ {
				wr := p.cosTab[k]
				wi := p.sinTab[k]
				if !inverse {
					wi = -wi
				}
				a := start + j
				b := a + half
				tr := re[b]*wr - im[b]*wi
				ti := re[b]*wi + im[b]*wr
				re[b] = re[a] - tr
				im[b] = im[a] - ti
				re[a] += tr
				im[a] += ti
				k += step
			}
		}
	}
	if scale {
		invN := 1 / float64(n)
		for i := 0; i < n; i++ {
			re[i] *= invN
			im[i] *= invN
		}
	}
}

// FFT performs an in-place radix-2 forward FFT. It panics when len(re) is not
// a valid power of two; callers handling untrusted sizes should use NewFFTPlan.
func FFT(re, im []float64) {
	plan, err := NewFFTPlan(len(re))
	if err != nil {
		panic(err)
	}
	plan.Forward(re, im)
}

// IFFT performs an in-place radix-2 inverse FFT with 1/N scaling.
func IFFT(re, im []float64) {
	plan, err := NewFFTPlan(len(re))
	if err != nil {
		panic(err)
	}
	plan.Inverse(re, im)
}

// Hann returns a periodic Hann window of length n:
// w[i] = 0.5 - 0.5*cos(2*pi*i/n).
func Hann(n int) []float64 {
	w := make([]float64, n)
	if n <= 1 {
		if n == 1 {
			w[0] = 1
		}
		return w
	}
	scale := 2 * math.Pi / float64(n)
	for i := 0; i < n; i++ {
		w[i] = 0.5 - 0.5*math.Cos(scale*float64(i))
	}
	return w
}

// HannSymmetric returns the symmetric Hann window (division by n-1).
func HannSymmetric(n int) []float64 {
	w := make([]float64, n)
	if n <= 1 {
		if n == 1 {
			w[0] = 1
		}
		return w
	}
	scale := 2 * math.Pi / float64(n-1)
	for i := 0; i < n; i++ {
		w[i] = 0.5 - 0.5*math.Cos(scale*float64(i))
	}
	return w
}
