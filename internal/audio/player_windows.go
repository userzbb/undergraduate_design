//go:build windows

package audio

import (
	"errors"
	"fmt"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	waveFormatPCM      = 1
	waveMapper         = 0xFFFFFFFF
	whdrDone           = 0x00000001
	whdrPrepared       = 0x00000002
	whdrInUse          = 0x00000010
	wavErrStillPlaying = 33
)

type waveFormatEx struct {
	wFormatTag      uint16
	nChannels       uint16
	nSamplesPerSec  uint32
	nAvgBytesPerSec uint32
	nBlockAlign     uint16
	wBitsPerSample  uint16
	cbSize          uint16
}

type waveHdr struct {
	lpData          uintptr
	dwBufferLength  uint32
	dwBytesRecorded uint32
	dwUser          uintptr
	dwFlags         uint32
	dwLoops         uint32
	lpNext          uintptr
	reserved        uintptr
}

var (
	winmm                    = syscall.NewLazyDLL("winmm.dll")
	procWaveOutOpen          = winmm.NewProc("waveOutOpen")
	procWaveOutWrite         = winmm.NewProc("waveOutWrite")
	procWaveOutPrepareHeader = winmm.NewProc("waveOutPrepareHeader")
	procWaveOutUnprepare     = winmm.NewProc("waveOutUnprepareHeader")
	procWaveOutReset         = winmm.NewProc("waveOutReset")
	procWaveOutPause         = winmm.NewProc("waveOutPause")
	procWaveOutRestart       = winmm.NewProc("waveOutRestart")
	procWaveOutClose         = winmm.NewProc("waveOutClose")
)

// Player plays fixed 48 kHz stereo S16LE blocks through winmm waveOut with a
// ring of 8 prepared buffers (40 ms).
type Player struct {
	mu             sync.Mutex
	hwo            uintptr
	opened         bool
	paused         bool
	bufs           [PlayerRingBlocks][BlockBytes]byte
	hdrs           [PlayerRingBlocks]waveHdr
	prepared       [PlayerRingBlocks]bool
	head           int
	tail           int
	queued         int
	written        uint32
	overruns       uint32
	underruns      uint32
	wroteSinceStop bool
}

// NewPlayer opens the default Windows waveOut device for 48 kHz stereo PCM16.
func NewPlayer() (*Player, error) {
	p := &Player{}
	if err := p.open(); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *Player) open() error {
	fmtEx := waveFormatEx{
		wFormatTag:      waveFormatPCM,
		nChannels:       TargetChannels,
		nSamplesPerSec:  TargetRate,
		nAvgBytesPerSec: TargetRate * TargetChannels * 2,
		nBlockAlign:     TargetChannels * 2,
		wBitsPerSample:  16,
	}
	var hwo uintptr
	r, _, _ := procWaveOutOpen.Call(
		uintptr(unsafe.Pointer(&hwo)),
		uintptr(waveMapper),
		uintptr(unsafe.Pointer(&fmtEx)),
		0, 0, 0,
	)
	if err := mmResult(r); err != nil {
		return fmt.Errorf("audio: waveOutOpen: %w", err)
	}
	if hwo == 0 {
		return errors.New("audio: waveOutOpen returned null handle")
	}
	p.hwo = hwo
	p.opened = true
	return nil
}

// WriteBlock copies one 960-byte block into the ring and queues it for
// playback. It returns an error if the block size is wrong or the device is
// closed. A full ring drops the incoming block and increments overruns.
func (p *Player) WriteBlock(block []byte) error {
	if len(block) != BlockBytes {
		return fmt.Errorf("audio: player block %d bytes, want %d", len(block), BlockBytes)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.opened {
		return errors.New("audio: player is closed")
	}
	p.reapLocked()
	if p.queued == 0 && !p.paused && p.wroteSinceStop {
		p.underruns++
	}
	if p.queued >= PlayerRingBlocks {
		p.overruns++
		return nil
	}
	idx := p.head
	if !p.prepared[idx] {
		p.hdrs[idx] = waveHdr{
			lpData:         uintptr(unsafe.Pointer(&p.bufs[idx][0])),
			dwBufferLength: BlockBytes,
		}
		r, _, _ := procWaveOutPrepareHeader.Call(
			p.hwo,
			uintptr(unsafe.Pointer(&p.hdrs[idx])),
			unsafe.Sizeof(p.hdrs[idx]),
		)
		if err := mmResult(r); err != nil {
			return fmt.Errorf("audio: waveOutPrepareHeader: %w", err)
		}
		p.prepared[idx] = true
	}
	copy(p.bufs[idx][:], block)
	r, _, _ := procWaveOutWrite.Call(
		p.hwo,
		uintptr(unsafe.Pointer(&p.hdrs[idx])),
		unsafe.Sizeof(p.hdrs[idx]),
	)
	if err := mmResult(r); err != nil {
		return fmt.Errorf("audio: waveOutWrite: %w", err)
	}
	p.head = (p.head + 1) % PlayerRingBlocks
	p.queued++
	p.written++
	p.wroteSinceStop = true
	return nil
}

func (p *Player) reapLocked() {
	for p.queued > 0 && p.hdrs[p.tail].dwFlags&whdrDone != 0 {
		p.hdrs[p.tail].dwFlags &^= whdrDone
		p.tail = (p.tail + 1) % PlayerRingBlocks
		p.queued--
	}
}

// Pause pauses device playback; queued blocks are retained.
func (p *Player) Pause() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.opened {
		return errors.New("audio: player is closed")
	}
	if p.paused {
		return nil
	}
	r, _, _ := procWaveOutPause.Call(p.hwo)
	if err := mmResult(r); err != nil {
		return fmt.Errorf("audio: waveOutPause: %w", err)
	}
	p.paused = true
	return nil
}

// Resume restarts paused playback.
func (p *Player) Resume() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.opened {
		return errors.New("audio: player is closed")
	}
	if !p.paused {
		return nil
	}
	r, _, _ := procWaveOutRestart.Call(p.hwo)
	if err := mmResult(r); err != nil {
		return fmt.Errorf("audio: waveOutRestart: %w", err)
	}
	p.paused = false
	return nil
}

// Stop resets the device and releases all queued blocks.
func (p *Player) Stop() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.opened {
		return nil
	}
	return p.stopLocked()
}

func (p *Player) stopLocked() error {
	r, _, _ := procWaveOutReset.Call(p.hwo)
	if err := mmResult(r); err != nil {
		return fmt.Errorf("audio: waveOutReset: %w", err)
	}
	for range 100 {
		busy := false
		for i := range PlayerRingBlocks {
			if !p.prepared[i] {
				continue
			}
			ur, _, _ := procWaveOutUnprepare.Call(
				p.hwo,
				uintptr(unsafe.Pointer(&p.hdrs[i])),
				unsafe.Sizeof(p.hdrs[i]),
			)
			if ur == wavErrStillPlaying {
				busy = true
				continue
			}
			p.prepared[i] = false
			p.hdrs[i] = waveHdr{}
		}
		if !busy {
			break
		}
		time.Sleep(time.Millisecond)
	}
	p.queued = 0
	p.head = 0
	p.tail = 0
	p.paused = false
	p.wroteSinceStop = false
	return nil
}

// Queued reports how many blocks are still in the device ring.
func (p *Player) Queued() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reapLocked()
	return p.queued
}

// Stats returns ring counters.
func (p *Player) Stats() PlayerStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reapLocked()
	return PlayerStats{
		Written:   p.written,
		Queued:    p.queued,
		Overruns:  p.overruns,
		Underruns: p.underruns,
		Paused:    p.paused,
	}
}

// Close stops playback and closes the waveOut device.
func (p *Player) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.opened {
		return nil
	}
	stopErr := p.stopLocked()
	r, _, _ := procWaveOutClose.Call(p.hwo)
	p.opened = false
	p.hwo = 0
	if stopErr != nil {
		return stopErr
	}
	if err := mmResult(r); err != nil {
		return fmt.Errorf("audio: waveOutClose: %w", err)
	}
	return nil
}

func mmResult(r uintptr) error {
	if r == 0 {
		return nil
	}
	switch r {
	case 4:
		return fmt.Errorf("winmm: device already allocated (%d)", r)
	case 5:
		return fmt.Errorf("winmm: invalid handle (%d)", r)
	case 6:
		return fmt.Errorf("winmm: no audio driver (%d)", r)
	case 8:
		return fmt.Errorf("winmm: not supported (%d)", r)
	case 32:
		return fmt.Errorf("winmm: bad wave format (%d)", r)
	case 33:
		return fmt.Errorf("winmm: buffer still playing (%d)", r)
	default:
		return fmt.Errorf("winmm: error %d", r)
	}
}

// Keep the header flag constants referenced for documentation and future use.
var _ = [3]uintptr{whdrPrepared, whdrInUse, whdrDone}
