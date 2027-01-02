//go:build linux

package hwdsp

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

// audioDMAInfo mirrors struct audio_dma_info in the audio_dma kernel module.
type audioDMAInfo struct {
	Phys     uint64
	Size     uint32
	SlotSize uint32
	Slots    uint32
	Reserved uint32
}

// ioctl request numbers shared with the audio_dma kernel module:
//
//	_AUDIO_DMA_IOC_MAGIC 'a'
//	_AUDIO_DMA_IOC_GET_INFO _IOR('a', 1, struct audio_dma_info)
//
// asm-generic _IOC layout (ARM/x86_64): dir=2(READ)<<30 | size<<16 | 'a'<<8 | 1.
const (
	audioDMAIOCGetInfo = uintptr(2<<30 | unsafe.Sizeof(audioDMAInfo{})<<16 | 'a'<<8 | 1)
)

// Coherent implements CoherentBuffer over /dev/audio_dma.
type Coherent struct {
	f    *os.File
	mem  []byte
	info audioDMAInfo
}

// OpenCoherent opens /dev/audio_dma, queries the physical address/size via
// ioctl and mmaps the coherent (non-cached) buffer.
func OpenCoherent(path string) (CoherentBuffer, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_SYNC, 0)
	if err != nil {
		return nil, fmt.Errorf("hwdsp: open %s: %w", path, err)
	}
	info := audioDMAInfo{}
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), audioDMAIOCGetInfo, uintptr(unsafe.Pointer(&info)))
	if errno != 0 {
		f.Close()
		return nil, fmt.Errorf("hwdsp: ioctl %s GET_INFO: %w", path, errno)
	}
	if info.Size < 4*SlotSize || int(info.Size) > 1<<32-1 {
		f.Close()
		return nil, fmt.Errorf("hwdsp: %s buffer too small (%d bytes)", path, info.Size)
	}
	mem, err := syscall.Mmap(int(f.Fd()), 0, int(info.Size),
		syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("hwdsp: mmap %s: %w", path, err)
	}
	return &Coherent{f: f, mem: mem, info: info}, nil
}

func (c *Coherent) Bytes() []byte { return c.mem }
func (c *Coherent) Phys() uint64  { return c.info.Phys }
func (c *Coherent) Size() int     { return len(c.mem) }

// Close unmaps and closes /dev/audio_dma.
func (c *Coherent) Close() error {
	if c == nil {
		return nil
	}
	var err error
	if c.mem != nil {
		err = syscall.Munmap(c.mem)
		c.mem = nil
	}
	if c.f != nil {
		if cerr := c.f.Close(); err == nil {
			err = cerr
		}
		c.f = nil
	}
	return err
}
