package hwdspmodel

import (
	"math"
	"testing"
)

// TestTablesMatchFormulas verifies that the checked-in lookup tables equal the
// documented fixed-point rounding formulas (the RTL ROM contents must match
// these tables exactly):
//
//	hannN[i]   = clamp16(round((0.5 - 0.5*cos(2*pi*i/N)) * 32768))   (max 32767)
//	twRe1024[k] = round(cos(2*pi*k/1024) * 65536)
//	twIm1024[k] = round(sin(2*pi*k/1024) * 65536)
//	vocalWeightQ16[k] = round(smoothstep((f-70)/110) * 65536), f = k*93.75
//	vocalFloorQ16[k]  = round(0.70 * band(f) * 65536), band smooth 100-200 / 4000-4800 Hz
func TestTablesMatchFormulas(t *testing.T) {
	checkHann := func(name string, tbl []int16, n int) {
		t.Helper()
		if len(tbl) != n {
			t.Fatalf("%s len = %d, want %d", name, len(tbl), n)
		}
		for i, got := range tbl {
			v := 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(n))
			want := int64(math.Round(v * 32768))
			if want > 32767 {
				want = 32767
			}
			if int64(got) != want {
				t.Fatalf("%s[%d] = %d, want %d", name, i, got, want)
			}
			if got < 0 {
				t.Fatalf("%s[%d] negative", name, i)
			}
		}
	}
	checkHann("hann512", hann512[:], 512)
	checkHann("hann1024", hann1024[:], 1024)

	for k := range 512 {
		ang := 2 * math.Pi * float64(k) / 1024
		wr := int64(math.Round(math.Cos(ang) * 65536))
		wi := int64(math.Round(math.Sin(ang) * 65536))
		if int64(twRe1024[k]) != wr || int64(twIm1024[k]) != wi {
			t.Fatalf("tw[%d] = (%d,%d), want (%d,%d)", k, twRe1024[k], twIm1024[k], wr, wi)
		}
		if twRe1024[k] < -(1<<17) || twRe1024[k] > (1<<17)-1 || twIm1024[k] < -(1<<17) || twIm1024[k] > (1<<17)-1 {
			t.Fatalf("tw[%d] does not fit signed 18-bit", k)
		}
	}
	// N=512 twiddles are the even entries of the 1024 table.
	if twRe1024[0] != 65536 || twIm1024[0] != 0 {
		t.Fatalf("tw[0] = (%d,%d), want (65536,0)", twRe1024[0], twIm1024[0])
	}

	smooth := func(t float64) float64 {
		if t <= 0 {
			return 0
		}
		if t >= 1 {
			return 1
		}
		return t * t * (3 - 2*t)
	}
	for k := range Bins {
		freq := float64(k) * 93.75
		w := smooth((freq - 70.0) / (180.0 - 70.0))
		band := 1.0
		if freq < 200.0 {
			band = smooth((freq - 100.0) / (200.0 - 100.0))
		}
		if freq > 4000.0 {
			band = 1 - smooth((freq-4000.0)/(4800.0-4000.0))
		}
		if want := int64(math.Round(w * 65536)); int64(vocalWeightQ16[k]) != want {
			t.Fatalf("vocalWeightQ16[%d] = %d, want %d", k, vocalWeightQ16[k], want)
		}
		if want := int64(math.Round(0.70 * band * 65536)); int64(vocalFloorQ16[k]) != want {
			t.Fatalf("vocalFloorQ16[%d] = %d, want %d", k, vocalFloorQ16[k], want)
		}
		if vocalFloorQ16[k] > maskFloor {
			t.Fatalf("vocalFloorQ16[%d] = %d exceeds maskFloor", k, vocalFloorQ16[k])
		}
	}
	// Band 200..4000 Hz carries the full 0.70 floor; outside the fade bands it is 0.
	if vocalFloorQ16[3] != maskFloor || vocalFloorQ16[42] != maskFloor {
		t.Fatalf("full floor missing in 200..4000 Hz: k=3:%d k=42:%d", vocalFloorQ16[3], vocalFloorQ16[42])
	}
	if vocalFloorQ16[0] != 0 || vocalFloorQ16[1] != 0 || vocalFloorQ16[52] != 0 {
		t.Fatalf("floor must be 0 below 100 Hz and above 4800 Hz: %d %d %d", vocalFloorQ16[0], vocalFloorQ16[1], vocalFloorQ16[52])
	}
	if vocalWeightQ16[0] != 0 || vocalWeightQ16[2] != 65536 {
		t.Fatalf("low-cut weight wrong: k=0:%d k=2:%d", vocalWeightQ16[0], vocalWeightQ16[2])
	}

	// Arithmetic constants of the contract.
	if smoothPrev+smoothCur != 65536 {
		t.Fatalf("smoothing weights sum to %d, want 65536", smoothPrev+smoothCur)
	}
	if int64(math.Round(0.6*65536)) != int64(smoothPrev) || int64(math.Round(0.4*65536)) != int64(smoothCur) {
		t.Fatalf("smoothing weights wrong: %d/%d", smoothPrev, smoothCur)
	}
	if int64(math.Round(0.70*65536)) != int64(maskFloor) {
		t.Fatalf("maskFloor = %d, want round(0.70*65536)", maskFloor)
	}
	if int64(math.Round(0.1*65536)) != int64(gainFloor) {
		t.Fatalf("gainFloor = %d, want round(0.1*65536)", gainFloor)
	}
	if olaGainQ16 != 699051 {
		t.Fatalf("olaGainQ16 = %d, want 699051", olaGainQ16)
	}
}
