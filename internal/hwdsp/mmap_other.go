//go:build !linux

package hwdsp

// OpenDevice is unsupported outside Linux (/dev/mem + /dev/audio_dma).
func OpenDevice(devmem string, dspBase, dmaBase uint64, dmaDev string) (*Device, error) {
	return nil, ErrUnsupported
}

// OpenCoherent is unsupported outside Linux (/dev/audio_dma).
func OpenCoherent(path string) (CoherentBuffer, error) {
	return nil, ErrUnsupported
}
