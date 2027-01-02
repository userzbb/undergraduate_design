package hwdsp

import (
	"github.com/userzbb/undergraduate_design/internal/dsp"
	"github.com/userzbb/undergraduate_design/internal/protocol"
)

// biquadCoeffs returns the Go-normalized (a0 = 1) coefficients
// (b0, b1, b2, a1, a2) for one protocol stage using the same RBJ design and
// 48 kHz sample rate as the CPU DSP chain.
func biquadCoeffs(st protocol.Stage) [CoefsPerStage]float64 {
	c := dsp.DesignBiquad(dsp.StageSpec{
		Type:   dsp.FilterType(st.Type),
		FcHz:   float64(st.FcHz),
		Q:      float64(st.Q),
		GainDB: float64(st.GainDB),
	}, SampleRate)
	return [CoefsPerStage]float64{c.B0, c.B1, c.B2, c.A1, c.A2}
}
