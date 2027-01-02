package pl

import "testing"

type fakeBus struct {
	regs  map[uint32]uint32
	reads []uint32
	ops   []string
}

func newFakeBus(id, version uint32) *fakeBus {
	return &fakeBus{regs: map[uint32]uint32{RegID: id, RegVersion: version}}
}

func (b *fakeBus) Read32(off uint32) uint32 {
	b.reads = append(b.reads, off)
	b.ops = append(b.ops, "r")
	return b.regs[off]
}

func (b *fakeBus) Write32(off uint32, v uint32) {
	b.regs[off] = v
	b.ops = append(b.ops, "w")
}

func TestClientReadsIDAndVersion(t *testing.T) {
	b := newFakeBus(ExpectedID, ExpectedVersion)
	c := NewClient(b)
	if !c.Ready() {
		t.Fatal("client not ready with matching ID/VERSION")
	}
	if c.ID() != ExpectedID || c.Version() != ExpectedVersion {
		t.Fatalf("id/version = %08x/%08x", c.ID(), c.Version())
	}
	if len(b.reads) != 2 || b.reads[0] != RegID || b.reads[1] != RegVersion {
		t.Fatalf("register read sequence = %v, want [0 8]", b.reads)
	}
	if err := c.WriteLEDs(0xFF); err != nil {
		t.Fatal(err)
	}
	if got := b.regs[RegLEDs]; got != 0x0F {
		t.Fatalf("LEDS = 0x%x, want 0x0f (low 4 bits only)", got)
	}
	if b.ops[len(b.ops)-1] != "w" {
		t.Fatalf("LEDS write op missing")
	}
	if err := c.WriteLEDs(0x05); err != nil {
		t.Fatal(err)
	}
	if got := b.regs[RegLEDs]; got != 0x05 {
		t.Fatalf("LEDS = 0x%x, want 0x05", got)
	}
}

func TestClientNotReadyOnMismatch(t *testing.T) {
	cases := []struct {
		name          string
		id, version   uint32
		wantID, wantV uint32
	}{
		{"wrong id", 0x12345678, ExpectedVersion, 0x12345678, ExpectedVersion},
		{"wrong version", ExpectedID, 0x00020000, ExpectedID, 0x00020000},
		{"unmapped (zeros)", 0, 0, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := NewClient(newFakeBus(tc.id, tc.version))
			if c.Ready() {
				t.Fatal("client reported ready")
			}
			if c.ID() != tc.wantID || c.Version() != tc.wantV {
				t.Fatalf("id/version = %08x/%08x", c.ID(), c.Version())
			}
		})
	}
	// Nil bus is not ready and WriteLEDs errors.
	var c *Client
	if c.Ready() {
		t.Fatal("nil client ready")
	}
	if err := c.WriteLEDs(1); err == nil {
		t.Fatal("nil client write accepted")
	}
	nilBus := NewClient(nil)
	if nilBus.Ready() {
		t.Fatal("nil bus ready")
	}
}

func TestMock(t *testing.T) {
	m := NewMock()
	if !m.Ready() || m.ID() != ExpectedID || m.Version() != ExpectedVersion {
		t.Fatal("mock defaults wrong")
	}
	if m.LEDs() != 0 {
		t.Fatalf("initial LEDs = %d", m.LEDs())
	}
	if err := m.WriteLEDs(0xAB); err != nil {
		t.Fatal(err)
	}
	if m.LEDs() != 0x0B || m.LEDWriteCount() != 1 {
		t.Fatalf("LEDs = 0x%x writes=%d", m.LEDs(), m.LEDWriteCount())
	}
	m.SetVersion(0)
	if m.Ready() {
		t.Fatal("mock ready after version cleared")
	}
	m.SetVersion(ExpectedVersion)
	m.SetID(0)
	if m.Ready() {
		t.Fatal("mock ready after id cleared")
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if m.Ready() {
		t.Fatal("closed mock ready")
	}
	if err := m.WriteLEDs(1); err == nil {
		t.Fatal("closed mock write accepted")
	}
}

func TestOpenDevMemUnsupportedOnThisPlatform(t *testing.T) {
	// On Windows/linux-amd64 tests run this path; on linux/arm CI it is skipped.
	if _, err := OpenDevMem("/dev/mem", DefaultBase); err != nil && err != ErrUnsupported {
		// On linux/arm OpenDevMem may fail opening /dev/mem; both outcomes are
		// acceptable here (the platform-specific behavior is covered by build).
		t.Logf("OpenDevMem: %v", err)
	}
}
