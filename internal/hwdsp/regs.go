// Package hwdsp implements the board-side hardware DSP accelerator backend:
// it programs the `audio_dsp_top` AXI4-Lite register block (control/config/
// status/spectrum), drives the Xilinx AXI DMA (simple mode, MM2S/S2MM) over a
// kernel coherent DMA buffer (/dev/audio_dma) and streams 240-frame stereo
// chunks. It is the runtime fallback-compatible counterpart of the CPU DSP
// chain in internal/dsp; on any timeout/error the board server switches back
// to the CPU path.
package hwdsp

// Register map of `audio_dsp_top` (AXI4-Lite, base 0x40010000).
const (
	RegID                 uint32 = 0x0000
	RegVersion            uint32 = 0x0004
	RegCtrl               uint32 = 0x0008
	RegStatus             uint32 = 0x000C
	RegDenoiseStrength    uint32 = 0x0010
	RegBlockFrames        uint32 = 0x0014
	RegNoiseLearnProgress uint32 = 0x0018
	RegSpectrumSeq        uint32 = 0x001C
	RegBiquadCoef         uint32 = 0x0020
	RegCapabilities       uint32 = 0x0098
	RegDMAStatus          uint32 = 0x009C
	RegSpectrum           uint32 = 0x3000

	ExpectedID      uint32 = 0x48574453 // ASCII "HWDS"
	ExpectedVersion uint32 = 0x00010000

	SpectrumBins  = 512
	MaxStages     = 6
	CoefsPerStage = 5

	DefaultDSPBase uint64 = 0x40010000
	DefaultDMABase uint64 = 0x40020000
	DefaultDMADev         = "/dev/audio_dma"

	// Window sizes mmapped from /dev/mem (contract: 64 KB windows).
	DSPWindowSize = 0x10000
	DMAWindowSize = 0x10000
)

// CTRL register bits.
const (
	CtrlEnable     uint32 = 1 << 0
	CtrlVocal      uint32 = 1 << 1
	CtrlDenoise    uint32 = 1 << 2
	CtrlSpectrum   uint32 = 1 << 3
	CtrlBiquad     uint32 = 1 << 4
	CtrlNoiseLearn uint32 = 1 << 5
	CtrlASRTap     uint32 = 1 << 6
	CtrlSoftReset  uint32 = 1 << 7
)

// STATUS register bits.
const (
	StatusStreamActive  uint32 = 1 << 0
	StatusNoiseReady    uint32 = 1 << 1
	StatusNoiseLearning uint32 = 1 << 2
	StatusError         uint32 = 1 << 3 // overflow/error sticky
	StatusInputReady    uint32 = 1 << 4
	StatusASRTapReady   uint32 = 1 << 5
)

// CAPABILITIES register bits.
const (
	CapASRTap uint32 = 1 << 0
)

// Streaming geometry.
const (
	ChunkFrames   = 240 // frames per UDP block
	ChunkSamples  = ChunkFrames * 2
	ChunkBytes    = ChunkFrames * 4
	FrameSize     = 512 // STFT frame size (fixed algorithmic latency)
	Hop           = 128 // STFT hop
	LatencyFrames = FrameSize
	SampleRate    = 48000
	NoiseFrames   = 375 // 48000/128 frames = 1 s noise learn
	SlotSize      = 4096
	// MaxOutputFrames is the most output frames one 240-frame input chunk
	// can release (two STFT hops).
	MaxOutputFrames = 2 * Hop
	// MaxOutputSamples is the interleaved stereo sample count for one chunk.
	MaxOutputSamples = MaxOutputFrames * 2
	// CoefFracBits is the fixed-point fractional width of BIQUAD_COEF as
	// defined by the hw-dsp fixed-point model: signed 28-bit Q5.23 payload
	// sign-extended into the 32-bit register (1.0 = 1<<23, range +-16).
	CoefFracBits = 23
	// CoefSatMin/CoefSatMax bound the signed 28-bit coefficient payload.
	CoefSatMax = (1 << 27) - 1
	CoefSatMin = -(1 << 27)
)

// Xilinx AXI DMA (simple register-direct mode, no scatter-gather) offsets.
const (
	dmaMM2SBase uint32 = 0x00
	dmaS2MMBase uint32 = 0x30

	dmaRegCR     uint32 = 0x00
	dmaRegSR     uint32 = 0x04
	dmaRegAddr   uint32 = 0x18 // MM2S_SA / S2MM_DA (low 32 bits)
	dmaRegAddrHi uint32 = 0x1C
	dmaRegLength uint32 = 0x28

	dmaCRRunStop uint32 = 1 << 0
	dmaCRReset   uint32 = 1 << 2

	dmaSRHalted uint32 = 1 << 0
	dmaSRIdle   uint32 = 1 << 1
	dmaSRIOC    uint32 = 1 << 12 // IOC_Irq status
	dmaSRErrIOC uint32 = 1 << 14 // Err_Irq status
	// DMAIntErr(4) DMASlvErr(5) DMADecErr(6) SGIntErr(8) SGSlvErr(9) SGDecErr(10).
	dmaSRError uint32 = 0x00000770
)

// StatusBit reports whether status has bit set.
func StatusBit(status, bit uint32) bool { return status&bit != 0 }

// OutputFramesAvailable returns how many output frames the streaming core has
// produced after n input frames since soft reset, matching the hw-dsp
// fixed-point model (audio_dsp_top): 128 * max(0, floor(n/128) - 3). The
// core emits 128-frame STFT hops starting at n = 512, so the output stream lags
// the input by 384..511 frames; the daemon's 512-frame output FIFO restores
// the contract's fixed 512-frame latency (out[f] = proc(in[f-512])).
func OutputFramesAvailable(n int) int {
	if n < FrameSize {
		return 0
	}
	hops := n / Hop
	if hops < 4 {
		return 0
	}
	return (hops - 3) * Hop
}
