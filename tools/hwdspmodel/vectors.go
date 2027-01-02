package hwdspmodel

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Vector is one deterministic test vector for audio_dsp_top: register setup,
// input stream (literal or generated), expected output window and optional
// spectrum snapshot. See hardware/sim/hwdsp/vectors/README.md for the format.
type Vector struct {
	Name         string
	Ctrl         uint32
	Strength     uint32
	Coefs        Stages
	InputKind    string // "file", "zeros" or "lcg"
	InputFrames  int
	LCGSeed      uint32
	LCGAmp       int
	Input        []Frame // populated for InputKind == "file"
	OutputStart  int
	OutputFrames int
	Output       []Frame
	SpectrumSeq  uint32
	Spectrum     [SpecBins]uint16
	Chunks       []int // optional feeding pattern; input is fed chunk by chunk
	Notes        string
}

// LCGInput generates n stereo frames deterministically:
//
//	state = state*1664525 + 1013904223 (mod 2^32)
//	s16   = int16(state >> 16)
//	sample = int16((int32(s16) * amp) >> 15)   // arithmetic shift
//
// Each frame consumes two steps: L then R. Amplitude range is [-amp, amp].
func LCGInput(seed uint32, amp, n int) []Frame {
	out := make([]Frame, n)
	state := seed
	next := func() int16 {
		state = state*1664525 + 1013904223
		s16 := int16(state >> 16)
		return int16((int32(s16) * int32(amp)) >> 15)
	}
	for i := range out {
		out[i] = Frame{L: next(), R: next()}
	}
	return out
}

// InputFrames materializes the vector input stream.
func (v *Vector) MaterializeInput() ([]Frame, error) {
	switch v.InputKind {
	case "file":
		return v.Input, nil
	case "zeros":
		return make([]Frame, v.InputFrames), nil
	case "lcg":
		return LCGInput(v.LCGSeed, v.LCGAmp, v.InputFrames), nil
	}
	return nil, fmt.Errorf("hwdsp: unknown input kind %q", v.InputKind)
}

// VectorResult holds what a model run produces for vector comparison.
type VectorResult struct {
	Output        []Frame // output window [OutputStart : OutputStart+OutputFrames]
	Spectrum      [SpecBins]uint16
	SpectrumSeq   uint32
	Status        uint32
	LearnProgress uint32
}

// Run executes the vector on a fresh Model (soft-reset state, register values
// from the vector) and returns the expected output window and spectrum.
func (v *Vector) Run() (*Model, VectorResult, error) {
	m := NewModel()
	m.SetBiquadStages(v.Coefs)
	m.SetDenoiseStrength(v.Strength)
	m.WriteCtrl(v.Ctrl)
	in, err := v.MaterializeInput()
	if err != nil {
		return nil, VectorResult{}, err
	}
	chunks := v.Chunks
	if len(chunks) == 0 {
		chunks = []int{len(in)}
	}
	var out []Frame
	pos := 0
	for _, n := range chunks {
		if n < 0 || pos+n > len(in) {
			return nil, VectorResult{}, fmt.Errorf("hwdsp: vector %s: bad chunk %d at input %d/%d", v.Name, n, pos, len(in))
		}
		out = append(out, m.ProcessFrames(in[pos:pos+n])...)
		pos += n
	}
	if pos != len(in) {
		return nil, VectorResult{}, fmt.Errorf("hwdsp: vector %s: chunks cover %d of %d input frames", v.Name, pos, len(in))
	}
	if v.OutputStart+v.OutputFrames > len(out) {
		return nil, VectorResult{}, fmt.Errorf("hwdsp: vector %s: output window [%d,%d) exceeds %d produced frames", v.Name, v.OutputStart, v.OutputStart+v.OutputFrames, len(out))
	}
	res := VectorResult{
		Output:        out[v.OutputStart : v.OutputStart+v.OutputFrames],
		Spectrum:      m.SpectrumBins(),
		SpectrumSeq:   m.SpectrumSeq(),
		Status:        m.ReadStatus(),
		LearnProgress: m.NoiseLearnProgress(),
	}
	return m, res, nil
}

// WriteVectorFile serializes a vector in the hwdsp-vector v1 text format.
func WriteVectorFile(path string, v *Vector) error {
	var b strings.Builder
	b.WriteString("# hwdsp-vector v1\n")
	fmt.Fprintf(&b, "name: %s\n", v.Name)
	fmt.Fprintf(&b, "ctrl: 0x%08x\n", v.Ctrl)
	fmt.Fprintf(&b, "strength: %d\n", v.Strength)
	b.WriteString("coefs:")
	for i := range v.Coefs {
		c := v.Coefs[i]
		for _, x := range [5]int32{c.B0, c.B1, c.B2, c.A1, c.A2} {
			fmt.Fprintf(&b, " 0x%08x", uint32(x))
		}
	}
	b.WriteString("\n")
	switch v.InputKind {
	case "file":
		fmt.Fprintf(&b, "input: file\n")
	case "zeros":
		fmt.Fprintf(&b, "input: zeros %d\n", v.InputFrames)
	case "lcg":
		fmt.Fprintf(&b, "input: lcg %d %d %d\n", v.LCGSeed, v.LCGAmp, v.InputFrames)
	}
	fmt.Fprintf(&b, "output_start: %d\n", v.OutputStart)
	fmt.Fprintf(&b, "output_frames: %d\n", v.OutputFrames)
	fmt.Fprintf(&b, "spectrum_seq: %d\n", v.SpectrumSeq)
	if len(v.Chunks) > 0 {
		b.WriteString("chunks:")
		for _, c := range v.Chunks {
			fmt.Fprintf(&b, " %d", c)
		}
		b.WriteString("\n")
	}
	if v.Notes != "" {
		fmt.Fprintf(&b, "notes: %s\n", v.Notes)
	}
	if v.InputKind == "file" {
		b.WriteString("\n[INPUT]\n")
		writePackedFrames(&b, v.Input)
	}
	b.WriteString("\n[OUTPUT]\n")
	writePackedFrames(&b, v.Output)
	if v.SpectrumSeq > 0 {
		b.WriteString("\n[SPECTRUM]\n")
		writeSpectrum(&b, v.Spectrum)
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

func writePackedFrames(b *strings.Builder, frames []Frame) {
	for i, f := range frames {
		fmt.Fprintf(b, "%08x", Pack(f))
		if i%8 == 7 || i == len(frames)-1 {
			b.WriteString("\n")
		} else {
			b.WriteString(" ")
		}
	}
}

func writeSpectrum(b *strings.Builder, bins [SpecBins]uint16) {
	for i, x := range bins {
		fmt.Fprintf(b, "%04x", x)
		if i%16 == 15 || i == len(bins)-1 {
			b.WriteString("\n")
		} else {
			b.WriteString(" ")
		}
	}
}

// ReadVectorFile parses an hwdsp-vector v1 file.
func ReadVectorFile(path string) (*Vector, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	v := &Vector{OutputFrames: -1, OutputStart: -1}
	specCount := 0
	section := ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.TrimSuffix(strings.TrimPrefix(line, "["), "]")
			continue
		}
		if section == "" {
			key, val, ok := strings.Cut(line, ":")
			if !ok {
				return nil, fmt.Errorf("%s:%d: malformed header line", path, lineNo)
			}
			key = strings.TrimSpace(key)
			val = strings.TrimSpace(val)
			switch key {
			case "name":
				v.Name = val
			case "ctrl":
				x, err := parseHex32(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				v.Ctrl = x
			case "strength":
				x, err := strconv.ParseUint(val, 10, 32)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				v.Strength = uint32(x)
			case "coefs":
				fields := strings.Fields(val)
				if len(fields) != BiquadStages*5 {
					return nil, fmt.Errorf("%s:%d: coefs needs %d values", path, lineNo, BiquadStages*5)
				}
				for i, fld := range fields {
					x, err := parseHex32(fld)
					if err != nil {
						return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
					}
					c := &v.Coefs[i/5]
					switch i % 5 {
					case 0:
						c.B0 = int32(x)
					case 1:
						c.B1 = int32(x)
					case 2:
						c.B2 = int32(x)
					case 3:
						c.A1 = int32(x)
					case 4:
						c.A2 = int32(x)
					}
				}
			case "input":
				fields := strings.Fields(val)
				switch fields[0] {
				case "file":
					v.InputKind = "file"
				case "zeros":
					if len(fields) != 2 {
						return nil, fmt.Errorf("%s:%d: zeros input needs frames", path, lineNo)
					}
					n, err := strconv.Atoi(fields[1])
					if err != nil {
						return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
					}
					v.InputKind, v.InputFrames = "zeros", n
				case "lcg":
					if len(fields) != 4 {
						return nil, fmt.Errorf("%s:%d: lcg input needs seed amp frames", path, lineNo)
					}
					seed, err1 := strconv.ParseUint(fields[1], 10, 32)
					amp, err2 := strconv.Atoi(fields[2])
					n, err3 := strconv.Atoi(fields[3])
					if err1 != nil || err2 != nil || err3 != nil {
						return nil, fmt.Errorf("%s:%d: bad lcg input spec", path, lineNo)
					}
					v.InputKind, v.LCGSeed, v.LCGAmp, v.InputFrames = "lcg", uint32(seed), amp, n
				default:
					return nil, fmt.Errorf("%s:%d: unknown input kind %q", path, lineNo, fields[0])
				}
			case "output_start":
				x, err := strconv.Atoi(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				v.OutputStart = x
			case "output_frames":
				x, err := strconv.Atoi(val)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				v.OutputFrames = x
			case "spectrum_seq":
				x, err := strconv.ParseUint(val, 10, 32)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				v.SpectrumSeq = uint32(x)
			case "chunks":
				for _, fld := range strings.Fields(val) {
					x, err := strconv.Atoi(fld)
					if err != nil {
						return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
					}
					v.Chunks = append(v.Chunks, x)
				}
			case "notes":
				v.Notes = val
			default:
				return nil, fmt.Errorf("%s:%d: unknown key %q", path, lineNo, key)
			}
			continue
		}
		switch section {
		case "INPUT":
			frames, err := parsePackedFrames(line)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			v.Input = append(v.Input, frames...)
		case "OUTPUT":
			frames, err := parsePackedFrames(line)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
			}
			v.Output = append(v.Output, frames...)
		case "SPECTRUM":
			for _, fld := range strings.Fields(line) {
				x, err := strconv.ParseUint(fld, 16, 16)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
				}
				if specCount >= SpecBins {
					return nil, fmt.Errorf("%s:%d: too many spectrum bins", path, lineNo)
				}
				v.Spectrum[specCount] = uint16(x)
				specCount++
			}
		default:
			return nil, fmt.Errorf("%s:%d: unknown section %q", path, lineNo, section)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if v.InputKind == "file" {
		if len(v.Input) == 0 {
			return nil, fmt.Errorf("%s: file input without [INPUT] section", path)
		}
		v.InputFrames = len(v.Input)
	}
	if v.OutputStart < 0 || v.OutputFrames < 0 {
		return nil, fmt.Errorf("%s: missing output_start/output_frames", path)
	}
	if len(v.Output) != v.OutputFrames {
		return nil, fmt.Errorf("%s: [OUTPUT] has %d frames, want %d", path, len(v.Output), v.OutputFrames)
	}
	if v.SpectrumSeq > 0 && specCount != SpecBins {
		return nil, fmt.Errorf("%s: [SPECTRUM] has %d bins, want %d", path, specCount, SpecBins)
	}
	return v, nil
}

func parseHex32(s string) (uint32, error) {
	s = strings.TrimPrefix(s, "0x")
	x, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0, fmt.Errorf("bad hex value %q", s)
	}
	return uint32(x), nil
}

func parsePackedFrames(line string) ([]Frame, error) {
	fields := strings.Fields(line)
	out := make([]Frame, 0, len(fields))
	for _, fld := range fields {
		x, err := strconv.ParseUint(strings.TrimPrefix(fld, "0x"), 16, 32)
		if err != nil {
			return nil, fmt.Errorf("bad frame hex %q", fld)
		}
		out = append(out, Unpack(uint32(x)))
	}
	return out, nil
}
