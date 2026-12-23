package m68kemu

import (
	"errors"
	"testing"
)

type stubMappedDevice struct {
	start uint32
	end   uint32
	data  map[uint32]uint32
}

func newStubMappedDevice(start, end uint32) *stubMappedDevice {
	return &stubMappedDevice{
		start: start,
		end:   end,
		data:  make(map[uint32]uint32),
	}
}

func (d *stubMappedDevice) AddressRange() (uint32, uint32) {
	return d.start, d.end
}

func (d *stubMappedDevice) Contains(address uint32) bool {
	return address >= d.start && address <= d.end
}

func (d *stubMappedDevice) Read(_ Size, address uint32) (uint32, error) {
	if address < d.start || address > d.end {
		return 0, BusError(address)
	}
	return d.data[address], nil
}

func (d *stubMappedDevice) Peek(size Size, address uint32) (uint32, error) {
	return d.Read(size, address)
}

func (d *stubMappedDevice) Write(_ Size, address uint32, value uint32) error {
	if address < d.start || address > d.end {
		return BusError(address)
	}
	d.data[address] = value
	return nil
}

func (d *stubMappedDevice) Reset() {}

func TestBusAlignmentErrors(t *testing.T) {
	ram := NewRAM(0x0000, 0x0010)
	bus := NewBus(ram)

	tests := []struct {
		name    string
		size    Size
		address uint32
	}{
		{"word on odd", Word, 0x0003},
		{"long on odd", Long, 0x0005},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := bus.Read(tt.size, tt.address)
			expectAddressError(t, err)

			err = bus.Write(tt.size, tt.address, 0xFF)
			expectAddressError(t, err)
		})
	}

	t.Run("byte on odd", func(t *testing.T) {
		if err := bus.Write(Byte, 0x0001, 0xAA); err != nil {
			t.Fatalf("byte write on odd failed: %v", err)
		}
	})
}

func TestBusUnmappedAddress(t *testing.T) {
	bus := NewBus()

	_, err := bus.Read(Byte, 0x1000)
	expectBusError(t, err)

	err = bus.Write(Long, 0x1000, 0xFFFFFFFF)
	expectBusError(t, err)
}

func TestBusWaitHook(t *testing.T) {
	ram := NewRAM(0x0000, 0x0004)
	bus := NewBus(ram)
	bus.SetWaitStates(3)
	var waited uint32
	bus.waitHook = func(states uint32) { waited += states }

	if err := bus.Write(Byte, 0x0000, 0xAA); err != nil {
		t.Fatalf("write failed: %v", err)
	}

	if waited != 3 {
		t.Fatalf("wait hook not called with expected states: got %d", waited)
	}
}

func TestBusMappedDeviceRangeLookup(t *testing.T) {
	low := NewRAM(0x0000, 0x0010)
	high := NewRAM(0xFC0000, 0x0010)
	bus := NewBus(MapDevice(0x0000, 0x000F, low), MapDevice(0xFC0000, 0xFC000F, high))

	if err := bus.Write(Byte, 0x0002, 0x11); err != nil {
		t.Fatalf("write low region failed: %v", err)
	}
	if err := bus.Write(Byte, 0xFC0002, 0x22); err != nil {
		t.Fatalf("write high region failed: %v", err)
	}

	if got, err := bus.Read(Byte, 0x0002); err != nil || got != 0x11 {
		t.Fatalf("read low region = (%02x, %v), want (11, <nil>)", got, err)
	}
	if got, err := bus.Read(Byte, 0xFC0002); err != nil || got != 0x22 {
		t.Fatalf("read high region = (%02x, %v), want (22, <nil>)", got, err)
	}
}

func TestBusPrefersEarlierOverlappingDeviceAfterROMHit(t *testing.T) {
	overlay := newStubMappedDevice(0xFF8000, 0xFF8007)
	rom := newStubMappedDevice(0xFC0000, 0xFFFFFF)
	overlay.data[0xFF8006] = 0x12
	rom.data[0xFF8006] = 0x34
	rom.data[0xFC0000] = 0x56

	bus := NewBus(overlay, rom)

	if got, err := bus.Read(Byte, 0xFC0000); err != nil || got != 0x56 {
		t.Fatalf("prime ROM read = (%02x, %v), want (56, <nil>)", got, err)
	}

	if got, err := bus.Read(Byte, 0xFF8006); err != nil || got != 0x12 {
		t.Fatalf("overlapping device read = (%02x, %v), want (12, <nil>)", got, err)
	}
}

func TestBusSingleMappedDeviceRejectsUnmappedAddresses(t *testing.T) {
	ram := NewRAM(0x2000, 0x0010)
	bus := NewBus(MapDevice(0x2000, 0x200F, ram))

	if _, err := bus.Read(Byte, 0x1fff); err == nil {
		t.Fatalf("read below mapped region unexpectedly succeeded")
	} else {
		expectBusError(t, err)
	}

	if err := bus.Write(Byte, 0x2010, 0x55); err == nil {
		t.Fatalf("write above mapped region unexpectedly succeeded")
	} else {
		expectBusError(t, err)
	}
}

func TestBusLongReadSpansAdjacentDevices(t *testing.T) {
	low := NewRAM(0x0000, 0x0004)
	high := NewRAM(0x0004, 0x0004)
	bus := NewBus(low, high)

	if err := low.Write(Word, 0x0002, 0xaabb); err != nil {
		t.Fatalf("seed low word: %v", err)
	}
	if err := high.Write(Word, 0x0004, 0xccdd); err != nil {
		t.Fatalf("seed high word: %v", err)
	}

	got, err := bus.Read(Long, 0x0002)
	if err != nil {
		t.Fatalf("long read across boundary failed: %v", err)
	}
	if got != 0xaabbccdd {
		t.Fatalf("long read across boundary = %08x, want aabbccdd", got)
	}
}

func TestBusLongWriteReportsSecondCycleBusError(t *testing.T) {
	ram := NewRAM(0x0000, 0x0004)
	bus := NewBus(ram)

	err := bus.Write(Long, 0x0002, 0xaabbccdd)
	expectBusError(t, err)

	be, ok := errors.AsType[BusError](err)
	if !ok {
		t.Fatalf("expected BusError, got %v", err)
	}
	if uint32(be) != 0x0004 {
		t.Fatalf("bus error address = %08x, want 00000004", uint32(be))
	}

	got, err := ram.Read(Word, 0x0002)
	if err != nil {
		t.Fatalf("read partially written word: %v", err)
	}
	if got != 0xaabb {
		t.Fatalf("first word after partial long write = %04x, want aabb", got)
	}
}

// rangeOnlyDevice implements AddressRangeDevice but not ContainsDevice, so the
// bus must locate it through the page map / synthesised range check.
type rangeOnlyDevice struct {
	start, end uint32
	value      uint32
}

func (d *rangeOnlyDevice) AddressRange() (uint32, uint32)    { return d.start, d.end }
func (d *rangeOnlyDevice) Read(Size, uint32) (uint32, error) { return d.value, nil }
func (d *rangeOnlyDevice) Write(_ Size, _ uint32, v uint32) error {
	d.value = v
	return nil
}
func (d *rangeOnlyDevice) Reset() {}

func TestBusLocatesRangeOnlyDevice(t *testing.T) {
	ram := NewRAM(0x0000, 0x0010)
	ram.Write(Long, 0, 0x100)
	ram.Write(Long, 4, 0x200)
	dev := &rangeOnlyDevice{start: 0xFF8200, end: 0xFF821F}
	bus := NewBus(ram, dev)

	if err := bus.Write(Byte, 0xFF8210, 0x7e); err != nil {
		t.Fatalf("write range-only device: %v", err)
	}
	if got, err := bus.Read(Byte, 0xFF8210); err != nil || got != 0x7e {
		t.Fatalf("read range-only device = (%02x, %v), want (7e, <nil>)", got, err)
	}
	if _, err := bus.Read(Byte, 0xFF8220); err == nil {
		t.Fatalf("read just past range-only device unexpectedly succeeded")
	}
}

// evenOnlyDevice spans a range but decodes only even addresses, like a
// byte-wide peripheral on one half of the data bus.
type evenOnlyDevice struct {
	*stubMappedDevice
}

func (d *evenOnlyDevice) Contains(address uint32) bool {
	return address&1 == 0 && d.stubMappedDevice.Contains(address)
}

func TestBusFallsThroughHolesInSparseDevice(t *testing.T) {
	sparse := &evenOnlyDevice{newStubMappedDevice(0xFF8800, 0xFF88FF)}
	backing := newStubMappedDevice(0xFF8000, 0xFFFFFF)
	sparse.data[0xFF8810] = 0x11
	backing.data[0xFF8811] = 0x22

	bus := NewBus(sparse, backing)

	if got, err := bus.Read(Byte, 0xFF8810); err != nil || got != 0x11 {
		t.Fatalf("read decoded address = (%02x, %v), want (11, <nil>)", got, err)
	}
	if got, err := bus.Read(Byte, 0xFF8811); err != nil || got != 0x22 {
		t.Fatalf("read hole in sparse device = (%02x, %v), want (22, <nil>)", got, err)
	}
}

func TestBusSparseDeviceHoleWithoutFallbackIsUnmapped(t *testing.T) {
	sparse := &evenOnlyDevice{newStubMappedDevice(0xFF8800, 0xFF88FF)}
	ram := NewRAM(0x0000, 0x0010)

	bus := NewBus(ram, sparse)

	if _, err := bus.Read(Byte, 0xFF8811); err == nil {
		t.Fatalf("read hole in sparse device unexpectedly succeeded")
	}
}

type unlocatableDevice struct{}

func (unlocatableDevice) Read(Size, uint32) (uint32, error) { return 0, nil }
func (unlocatableDevice) Write(Size, uint32, uint32) error  { return nil }
func (unlocatableDevice) Reset()                            {}

func TestBusPanicsOnUnlocatableDevice(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatalf("expected NewBus to panic on a device with no Contains or AddressRange")
		}
	}()
	NewBus(unlocatableDevice{})
}

func TestBusFastTable(t *testing.T) {
	ram := NewRAM(0, 0x20000)
	io := newStubMappedDevice(0x10000, 0x1000f)
	fastBase := func(b *Bus, address uint32) (uint32, int) {
		p := b.fastPageFor(address)
		return p.base, len(p.mem)
	}

	bus := NewBus(io, ram)
	if base, n := fastBase(bus, 0x8000); base != 0 || n != 0x10000 {
		t.Fatalf("page 0 = (%x, %x), want the whole RAM page", base, n)
	}
	// The I/O device takes the start of page 1; the RAM keeps the rest.
	if base, n := fastBase(bus, 0x18000); base != 0x10010 || n != 0xfff0 {
		t.Fatalf("page 1 = (%x, %x), want (10010, fff0)", base, n)
	}

	overlay := newStubMappedDevice(0x0000, 0x0007)
	bus = NewBus(overlay, ram)
	if base, n := fastBase(bus, 0); base != 8 || n != 0xfff8 {
		t.Fatalf("RAM under an overlay = (%x, %x), want (8, fff8)", base, n)
	}

	bus = NewBus(ram)
	bus.SetWaitStates(2)
	if p := bus.fastPageFor(0); len(p.mem) == 0 || p.wait != 2 {
		t.Fatalf("with wait states: page 0 = %d bytes, wait %d; want direct with wait 2", len(p.mem), p.wait)
	}

	rom := NewROM(0x40000, make([]byte, 0x100))
	bus = NewBus(rom)
	if p := bus.fastPageFor(0x40000); len(p.mem) != 0x100 || !p.readOnly {
		t.Fatalf("ROM page = %d bytes, read-only %v; want 256, true", len(p.mem), p.readOnly)
	}

	bus = NewBus(waitStateRAM{NewRAM(0, 0x100)})
	if p := bus.fastPageFor(0); len(p.mem) != 0 {
		t.Fatalf("a memory device with its own wait states is accessed directly")
	}

	bus = NewBus(NewRAM(0xff000000, 0x20000))
	bus.setAddressMask(0xffffffff)
	if base, n := fastBase(bus, 0xff010000); base != 0xff010000 || n != 0x10000 {
		t.Fatalf("32-bit page = (%x, %x), want (ff010000, 10000)", base, n)
	}
}

type waitStateRAM struct{ *RAM }

func (waitStateRAM) WaitStates(Size, uint32) uint32 { return 1 }

// TestCPUFastRAMFallsThroughToBus checks that accesses the fast RAM does not
// wholly hold reach the other devices, or fail, as through the bus.
func TestCPUFastRAMFallsThroughToBus(t *testing.T) {
	ram := NewRAM(0, 0x10000)
	io := newStubMappedDevice(0x10000, 0x1000f)
	io.data[0x10000] = 0x1234
	c, err := NewCPU(NewBus(ram, io))
	if err != nil {
		t.Fatal(err)
	}
	cpu := c
	if err := ram.Write(Word, 0xfffe, 0xabcd); err != nil {
		t.Fatal(err)
	}

	if got, err := cpu.read(Word, 0x10000); err != nil || got != 0x1234 {
		t.Fatalf("read of the I/O device = (%04x, %v), want (1234, <nil>)", got, err)
	}
	if got, err := cpu.read(Long, 0xfffe); err != nil || got != 0xabcd1234 {
		t.Fatalf("long read across RAM and I/O = (%08x, %v), want (abcd1234, <nil>)", got, err)
	}
	if err := cpu.write(Word, 0x10002, 0x5678); err != nil || io.data[0x10002] != 0x5678 {
		t.Fatalf("write to the I/O device: err %v, data %04x", err, io.data[0x10002])
	}
	var be BusError
	if _, err := cpu.read(Byte, 0x20000); !errors.As(err, &be) {
		t.Fatalf("read of an unmapped address: %v, want a bus error", err)
	}
}

// funcDevice is a device whose type is not comparable: a value of it holds
// a func, so it cannot be a map key or be compared with ==.
type funcDevice struct {
	start, end uint32
	read       func(address uint32) uint32
}

func (d funcDevice) AddressRange() (uint32, uint32)              { return d.start, d.end }
func (d funcDevice) Read(_ Size, address uint32) (uint32, error) { return d.read(address), nil }
func (d funcDevice) Write(_ Size, _ uint32, _ uint32) error      { return nil }
func (funcDevice) Reset()                                        {}

func TestBusAcceptsUncomparableDevice(t *testing.T) {
	ram := NewRAM(0, 0x10000)
	if err := ram.Write(Word, 0x100, 0x1234); err != nil {
		t.Fatal(err)
	}
	dev := funcDevice{start: 0x20000, end: 0x2ffff, read: func(address uint32) uint32 { return address & 0xff }}

	for name, build := range map[string]func() *Bus{
		"NewBus":    func() *Bus { return NewBus(dev, ram) },
		"AddDevice": func() *Bus { b := NewBus(ram); b.AddDevice(dev); return b },
	} {
		t.Run(name, func(t *testing.T) {
			bus := build()
			if got, err := bus.Read(Word, 0x100); err != nil || got != 0x1234 {
				t.Errorf("Read(Word, 0x100) = %#x, %v, want 0x1234, nil", got, err)
			}
			if got, err := bus.Read(Byte, 0x20042); err != nil || got != 0x42 {
				t.Errorf("Read(Byte, 0x20042) = %#x, %v, want 0x42, nil", got, err)
			}
			// The CPU still reads the RAM directly next to the device.
			cpu, err := NewCPU(bus, WithDeferredReset())
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := cpu.dataIndex(Word, 0x100); !ok {
				t.Error("RAM is not on the direct memory path")
			}
		})
	}
}
