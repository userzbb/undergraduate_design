//go:build linux

package hwdsp

import (
	"fmt"
	"os"
	"sync/atomic"
	"syscall"
	"unsafe"
)

type mmapBus struct {
	mem []byte
}

func (b *mmapBus) Read32(offset uint32) uint32 {
	if int(offset)+4 > len(b.mem) {
		return 0
	}
	return atomic.LoadUint32((*uint32)(unsafe.Pointer(&b.mem[offset])))
}

func (b *mmapBus) Write32(offset uint32, value uint32) {
	if int(offset)+4 > len(b.mem) {
		return
	}
	atomic.StoreUint32((*uint32)(unsafe.Pointer(&b.mem[offset])), value)
}

// devMemWindow is one /dev/mem MMIO window. It is unmapped by Close.
type devMemWindow struct {
	mem []byte
}

func (w *devMemWindow) Close() error {
	if w == nil || w.mem == nil {
		return nil
	}
	err := syscall.Munmap(w.mem)
	w.mem = nil
	return err
}

// mapDevMem opens path and mmaps size bytes starting at base (page-aligned
// down internally) as an uncached device window.
func mapDevMem(path string, base, size uint64) (*mmapBus, *devMemWindow, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_SYNC, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("hwdsp: open %s: %w", path, err)
	}
	defer f.Close()
	pageSize := uint64(os.Getpagesize())
	offset := base &^ (pageSize - 1)
	delta := int(base - offset)
	mem, err := syscall.Mmap(int(f.Fd()), int64(offset), int(size)+delta,
		syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		return nil, nil, fmt.Errorf("hwdsp: mmap 0x%x: %w", base, err)
	}
	win := &devMemWindow{mem: mem}
	return &mmapBus{mem: mem[delta : delta+int(size)]}, win, nil
}

// OpenDevice maps /dev/mem for audio_dsp and the AXI DMA, opens the coherent
// DMA buffer via dmaDev (/dev/audio_dma) and returns a probed Device.
func OpenDevice(devmem string, dspBase, dmaBase uint64, dmaDev string) (*Device, error) {
	dspBus, dspWin, err := mapDevMem(devmem, dspBase, DSPWindowSize)
	if err != nil {
		return nil, err
	}
	dmaBus, dmaWin, err := mapDevMem(devmem, dmaBase, DMAWindowSize)
	if err != nil {
		_ = dspWin.Close()
		return nil, err
	}
	buf, err := OpenCoherent(dmaDev)
	if err != nil {
		_ = dspWin.Close()
		_ = dmaWin.Close()
		return nil, err
	}
	d := NewDevice(dspBus, dmaBus, buf)
	d.closers = []func() error{dspWin.Close, dmaWin.Close}
	return d, nil
}
