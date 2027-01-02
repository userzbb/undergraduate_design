// Package pl implements the board-side access to the PL `audio_ctrl`
// AXI4-Lite block: ID, VERSION and the 4-LED LEDS register, plus the
// board-state to LED bit mapping.
package pl

import (
	"errors"
	"fmt"
)

// Register map and fixed identifiers of `audio_ctrl`.
const (
	RegID      uint32 = 0x0000
	RegStatus  uint32 = 0x0004
	RegVersion uint32 = 0x0008
	RegLEDs    uint32 = 0x000C

	ExpectedID      uint32 = 0x41554449 // ASCII "AUDI"
	ExpectedVersion uint32 = 0x00010000 // v1.0

	DefaultBase uint64 = 0x40000000
	WindowSize         = 0x2000
)

var (
	ErrUnsupported = errors.New("pl: /dev/mem access not supported on this platform")
	ErrNotReady    = errors.New("pl: audio_ctrl not ready")
)

// Device is the PL control block interface used by the board daemon.
type Device interface {
	Ready() bool
	ID() uint32
	Version() uint32
	WriteLEDs(bits uint8) error
	Close() error
}

// Bus is a 32-bit little-endian register access backend.
type Bus interface {
	Read32(offset uint32) uint32
	Write32(offset uint32, value uint32)
}

// Client implements Device on top of a Bus.
type Client struct {
	bus     Bus
	id      uint32
	version uint32
	ready   bool
	writes  int
}

// NewClient reads ID and VERSION to determine pl_ready.
func NewClient(bus Bus) *Client {
	c := &Client{bus: bus}
	if bus != nil {
		c.id = bus.Read32(RegID)
		c.version = bus.Read32(RegVersion)
	}
	c.ready = bus != nil && c.id == ExpectedID && c.version == ExpectedVersion
	return c
}

// Ready reports whether both ID and VERSION match the audio_ctrl contract.
func (c *Client) Ready() bool { return c != nil && c.ready }

// ID returns the ID register read at construction.
func (c *Client) ID() uint32 {
	if c == nil {
		return 0
	}
	return c.id
}

// Version returns the VERSION register read at construction.
func (c *Client) Version() uint32 {
	if c == nil {
		return 0
	}
	return c.version
}

// WriteLEDs writes the low 4 bits to the LEDS register (1=LED lit logically;
// the PL inverts for the active-low pins).
func (c *Client) WriteLEDs(bits uint8) error {
	if c == nil || c.bus == nil {
		return ErrNotReady
	}
	c.bus.Write32(RegLEDs, uint32(bits&0x0F))
	c.writes++
	return nil
}

// Close releases resources; Client has none.
func (c *Client) Close() error { return nil }

// WriteCount returns how many LEDS writes were issued (diagnostics/tests).
func (c *Client) WriteCount() int { return c.writes }

// FormatStatus describes readiness for logs.
func (c *Client) FormatStatus() string {
	return fmt.Sprintf("pl_ready=%v id=0x%08x version=0x%08x", c.ready, c.id, c.version)
}
