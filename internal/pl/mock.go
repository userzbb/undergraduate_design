package pl

import "sync"

// Mock is an in-memory audio_ctrl device for tests and development.
type Mock struct {
	mu       sync.Mutex
	id       uint32
	version  uint32
	leds     uint8
	ledWrite int
	closed   bool
}

// NewMock returns a ready mock with the contract ID/VERSION and LEDs=0.
func NewMock() *Mock {
	return &Mock{id: ExpectedID, version: ExpectedVersion}
}

// SetID overrides the ID register (tests).
func (m *Mock) SetID(id uint32) {
	m.mu.Lock()
	m.id = id
	m.mu.Unlock()
}

// SetVersion overrides the VERSION register (tests).
func (m *Mock) SetVersion(v uint32) {
	m.mu.Lock()
	m.version = v
	m.mu.Unlock()
}

// Ready reports ID/VERSION match.
func (m *Mock) Ready() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.closed && m.id == ExpectedID && m.version == ExpectedVersion
}

// ID returns the mock ID register.
func (m *Mock) ID() uint32 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.id
}

// Version returns the mock VERSION register.
func (m *Mock) Version() uint32 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.version
}

// WriteLEDs stores the low 4 bits as the LEDS register value.
func (m *Mock) WriteLEDs(bits uint8) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ErrNotReady
	}
	m.leds = bits & 0x0F
	m.ledWrite++
	return nil
}

// LEDs returns the current LEDS register (logical bits, 1=lit).
func (m *Mock) LEDs() uint8 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.leds
}

// LEDWriteCount returns how many WriteLEDs calls succeeded.
func (m *Mock) LEDWriteCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ledWrite
}

// Close marks the mock closed.
func (m *Mock) Close() error {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	return nil
}
