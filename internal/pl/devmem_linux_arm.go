//go:build linux && arm

package pl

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

// DevMem is a /dev/mem-backed Device for the PL audio_ctrl block.
type DevMem struct {
	*Client
	f   *os.File
	mem []byte
}

// OpenDevMem opens /dev/mem and mmaps 0x2000 bytes from base (page-aligned
// down internally). After mmap it reads ID/VERSION to determine Ready().
func OpenDevMem(path string, base uint64) (Device, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_SYNC, 0)
	if err != nil {
		return nil, fmt.Errorf("pl: open %s: %w", path, err)
	}
	pageSize := uint64(os.Getpagesize())
	offset := base &^ (pageSize - 1)
	delta := int(base - offset)
	size := WindowSize + delta
	mem, err := syscall.Mmap(int(f.Fd()), int64(offset), size, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("pl: mmap 0x%x: %w", base, err)
	}
	bus := &mmapBus{mem: mem[delta : delta+WindowSize]}
	return &DevMem{Client: NewClient(bus), f: f, mem: mem}, nil
}

// Close unmaps the window and closes /dev/mem.
func (d *DevMem) Close() error {
	if d == nil {
		return nil
	}
	var err error
	if d.mem != nil {
		err = syscall.Munmap(d.mem)
		d.mem = nil
	}
	if d.f != nil {
		if cerr := d.f.Close(); err == nil {
			err = cerr
		}
		d.f = nil
	}
	return err
}
