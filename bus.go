package m68kemu

import (
	"errors"
	"fmt"
)

// Device represents a memory-mapped peripheral on the address bus.
// Implementations must be safe for repeated Reset calls.
//
// A device must also be locatable: implement AddressRangeDevice for a single
// contiguous span, or ContainsDevice for a non-contiguous or state-dependent
// decode (a device may implement both, in which case Contains decides
// membership and AddressRange only bounds it).
//
// Read and Write report a failed bus cycle with a BusError, or an
// AddressError, holding the address; the CPU then takes that exception. The
// error may be wrapped: the CPU finds the fault with errors.As. Any other
// error is returned from Step and the other run methods unchanged.
//
// The bus splits a long access into two word cycles, so a device on a Bus
// is called with Byte and Word only, and the bus returns an AddressError for
// a word at an odd address without calling it. Addresses are masked to the
// bus's address width (see Bus.AddressMask).
type Device interface {
	// Read returns the value of size s at address, in the low bits.
	Read(s Size, address uint32) (uint32, error)
	// Write stores the low s bytes of value at address; it must ignore
	// the bits above them.
	Write(s Size, address uint32, value uint32) error
	// Reset is the effect of Bus.Reset and, unless the device implements
	// ResetInstructionDevice, of the RESET instruction.
	Reset()
}

// AddressRangeDevice exposes a fixed, inclusive address range [start, end].
type AddressRangeDevice interface {
	AddressRange() (start, end uint32)
}

// ContainsDevice decides, per address, whether the device answers for it.
type ContainsDevice interface {
	Contains(address uint32) bool
}

// addressMasker is implemented by devices that compare addresses themselves
// and must know how many address bits the bus decodes.
type addressMasker interface {
	setAddressMask(mask uint32)
}

// WaitStateDevice optionally advertises additional wait states a device
// imposes per transaction. Implementations may vary their contribution based
// on access size and address.
type WaitStateDevice interface {
	WaitStates(s Size, address uint32) uint32
}

// PeekDevice exposes a side-effect-free read path for debugging and
// disassembly: Peek returns what Read would, without changing the device's
// state. Bus.Peek fails for a device without it.
type PeekDevice interface {
	Peek(s Size, address uint32) (uint32, error)
}

// Bus multiplexes memory access between attached devices and performs common
// checks such as alignment and bus error handling.
type Bus struct {
	// mask selects the address bits the bus decodes: 24 (the default) or
	// 32.
	mask       uint32
	devices    []Device
	waitStates uint32
	waitHook   func(states uint32)
	// cpu is the CPU the bus serves; NewCPU sets it.
	cpu                 *CPU
	hasWaitStateDevices bool
	// hasVPADevices is set while a device on the bus implements VPADevice.
	hasVPADevices bool
	// hasFunctionCodeDevices is set while a device on the bus implements
	// FunctionCodeDevice, so ReadFC and WriteFC look for it.
	hasFunctionCodeDevices bool
	hasPageMap             bool
	// low holds the 64 KB pages of the first 16 MB, all a 24-bit bus
	// decodes. high extends the map to 32 bits: the top address byte selects
	// a pageTable, allocated only where devices sit.
	low  pageTable
	high [256]*pageTable
	// scanList holds every device in lookup order, each paired with its
	// containment test resolved once so the per-access scan does no type
	// assertions. The first rangedCount entries are the page-mapped devices;
	// the rest have no usable AddressRange.
	scanList    []scanEntry
	rangedCount int
}

type scanEntry struct {
	device   Device
	contains func(address uint32) bool
}

// mappedDevice wraps another device with an explicit address range, compared
// in the bus's address width (24 bits until a bus says otherwise).
type mappedDevice struct {
	start  uint32
	end    uint32
	mask   uint32
	device Device
}

type mappedWaitStateDevice struct {
	*mappedDevice
	waitStateDevice WaitStateDevice
}

// page is the address decoding of one 64 KB page: its device ranges,
// sorted, and the memory in it the CPU reads and writes directly (see
// bus_fastmem.go).
type page struct {
	ranges []pageRange
	fast   fastPage
}

type pageTable [256]page

// noPage is the page of an unmapped top address byte.
var noPage page

type pageRange struct {
	start  uint32
	end    uint32
	device Device
	// contains is the device's own Contains check, or nil when the range
	// alone decides membership.
	contains func(address uint32) bool
	// span is the backing store of a memory device the CPU may access
	// directly, or nil. It lives on the range rather than in a map keyed
	// by device, because a device need not be comparable.
	span *memorySpan
}

// NewBus constructs a bus optionally seeded with devices.
func NewBus(devices ...Device) *Bus {
	b := &Bus{devices: devices, mask: 0xffffff}
	b.refreshTopology()
	return b
}

// setAddressMask sets the address bits the bus decodes: 0xffffff on the
// 24-bit bus of the MC68000 and MC68010, 0xffffffff from the MC68020 on.
// NewCPU sets the mask of its model.
func (b *Bus) setAddressMask(mask uint32) {
	if b.mask != mask {
		b.mask = mask
		b.refreshTopology()
	}
}

// AddressMask returns the address bits the bus decodes: 24 until NewCPU
// attaches an MC68020 or later, 32 after that.
func (b *Bus) AddressMask() uint32 {
	return b.mask
}

// AddDevice attaches an additional device to the bus.
func (b *Bus) AddDevice(device Device) {
	b.devices = append(b.devices, device)
	b.refreshTopology()
}

// SetWaitStates sets the base wait-state count charged to the CPU for every bus
// transaction. A device may add to it by implementing WaitStateDevice.
func (b *Bus) SetWaitStates(states uint32) {
	b.waitStates = states
	b.refreshTopology()
}

// Reset resets every attached device, for a cold start: it calls Reset,
// also on a ResetInstructionDevice.
func (b *Bus) Reset() {
	for _, dev := range b.devices {
		dev.Reset()
	}
}

// Read forwards a read to the mapped device after performing alignment and
// mapping checks. It has no function code: a FunctionCodeDevice gets it
// through Read (see ReadFC).
func (b *Bus) Read(s Size, address uint32) (uint32, error) {
	return b.access(busRead, s, address, 0, 0, false)
}

// Peek reads from the mapped device without charging wait states. Devices may
// use this for debugger-friendly, side-effect-free inspection.
func (b *Bus) Peek(s Size, address uint32) (uint32, error) {
	return b.access(busPeek, s, address, 0, 0, false)
}

// Write forwards a write to the mapped device after performing alignment and
// mapping checks. It has no function code: a FunctionCodeDevice gets it
// through Write (see WriteFC).
func (b *Bus) Write(s Size, address uint32, value uint32) error {
	_, err := b.access(busWrite, s, address, value, 0, false)
	return err
}

type busAccess uint8

const (
	busRead busAccess = iota
	busWrite
	busPeek
)

// access is Read, Write, Peek and their FC forms: withFC passes fc to a
// FunctionCodeDevice. A long access is two word cycles.
func (b *Bus) access(kind busAccess, s Size, address, value uint32, fc FunctionCode, withFC bool) (uint32, error) {
	address &= b.mask
	if s != Byte && address&1 != 0 {
		return 0, AddressError(address)
	}
	if s != Long {
		return b.cycle(kind, s, address, value, fc, withFC)
	}
	high, err := b.cycle(kind, Word, address, value>>16, fc, withFC)
	if err != nil {
		return 0, err
	}
	low, err := b.cycle(kind, Word, (address+uint32(Word))&b.mask, value, fc, withFC)
	if err != nil {
		return 0, err
	}
	return high<<16 | low, nil
}

func (b *Bus) cycle(kind busAccess, s Size, address, value uint32, fc FunctionCode, withFC bool) (uint32, error) {
	dev := b.findDevice(address)
	if dev == nil {
		return 0, BusError(address)
	}
	if kind == busPeek {
		return peekDevice(dev, s, address)
	}
	b.wait(s, address, dev)
	fd, hasFC := dev.(FunctionCodeDevice)
	switch {
	case kind == busRead && withFC && hasFC:
		return fd.ReadFC(fc, s, address)
	case kind == busRead:
		return dev.Read(s, address)
	case withFC && hasFC:
		return 0, fd.WriteFC(fc, s, address, value)
	}
	return 0, dev.Write(s, address, value)
}

func (b *Bus) wait(size Size, address uint32, dev Device) {
	if b.waitHook == nil || (b.waitStates == 0 && !b.hasWaitStateDevices && !b.hasVPADevices) {
		return
	}

	states := b.waitStates
	if b.hasWaitStateDevices {
		if wsDev, ok := dev.(WaitStateDevice); ok {
			states += wsDev.WaitStates(size, address)
		}
	}
	if b.hasVPADevices {
		states += b.vpaWait(size, address, dev)
	}

	if states > 0 {
		b.waitHook(states)
	}
}

func (b *Bus) refreshTopology() {
	b.hasWaitStateDevices = false
	b.hasVPADevices = false
	b.hasFunctionCodeDevices = false
	b.hasPageMap = false
	b.low = pageTable{}
	b.high = [256]*pageTable{}
	b.scanList = b.scanList[:0]
	b.rangedCount = 0
	var unranged []scanEntry
	hasSpans := false

	for _, dev := range b.devices {
		if m, ok := dev.(addressMasker); ok {
			m.setAddressMask(b.mask)
		}
		if _, ok := dev.(WaitStateDevice); ok {
			b.hasWaitStateDevices = true
		}
		if _, ok := unwrapDevice(dev).(VPADevice); ok {
			b.hasVPADevices = true
		}
		if hasFunctionCodes(dev) {
			b.hasFunctionCodeDevices = true
		}

		var contains func(uint32) bool
		var span *memorySpan
		if s, ok := b.memorySpanOf(dev); ok {
			span, hasSpans = &s, true // its range decides; Contains is not asked
		} else if c, ok := dev.(ContainsDevice); ok {
			contains = c.Contains
		}
		ranged, hasRange := dev.(AddressRangeDevice)
		if contains == nil && !hasRange {
			panic(fmt.Sprintf("m68kemu: device %T is not locatable: implement AddressRangeDevice or ContainsDevice", dev))
		}

		var start, end uint32
		if hasRange {
			start, end = ranged.AddressRange()
			start &= b.mask
			end &= b.mask
		}
		if !hasRange || end < start {
			if contains == nil {
				contains = rangeContains(start, end, b.mask)
			}
			unranged = append(unranged, scanEntry{device: dev, contains: contains})
			continue
		}

		// Any device with a usable range goes into the page map, earlier
		// devices taking priority. A Contains method may still decode the
		// range sparsely, so the page entry keeps it as a filter.
		b.scanList = append(b.scanList, scanEntry{device: dev, contains: boundedContains(start, end, b.mask, contains)})
		b.hasPageMap = true
		for page := start >> 16; page <= end>>16; page++ {
			pageStart := page << 16
			b.addPageRange(page, max(start, pageStart), min(end, pageStart|0xffff), dev, contains, span)
		}
	}

	b.rangedCount = len(b.scanList)
	b.scanList = append(b.scanList, unranged...)
	if hasSpans {
		b.buildFastTables()
	}
	if b.cpu != nil {
		// The CPU's caches may hold memory the new map no longer has.
		b.cpu.code, b.cpu.data = fastPage{}, fastPage{}
	}
}

// boundedContains returns a check for a device whose AddressRange bounds its
// optional Contains decode.
func boundedContains(start, end, mask uint32, contains func(uint32) bool) func(uint32) bool {
	if contains == nil {
		return rangeContains(start, end, mask)
	}
	return func(address uint32) bool {
		a := address & mask
		return a >= start && a <= end && contains(address)
	}
}

func rangeContains(start, end, mask uint32) func(uint32) bool {
	return func(address uint32) bool {
		a := address & mask
		return a >= start && a <= end
	}
}

func (b *Bus) findDevice(address uint32) Device {
	scan := b.scanList[b.rangedCount:]
	if b.hasPageMap {
		// Read, Peek and Write have masked the address already.
		if r := findInRanges(b.pageFor(address).ranges, address); r != nil {
			if r.contains == nil || r.contains(address) {
				return r.device
			}
			// The address falls in a hole of a sparsely decoded device, so a
			// later overlapping device may still answer for it.
			scan = b.scanList
		}
	}

	for i := range scan {
		if scan[i].contains(address) {
			return scan[i].device
		}
	}

	return nil
}

// MapDevice places device at the address range [start, end]. The range is
// compared in the address width of the bus the result is attached to.
func MapDevice(start, end uint32, device Device) Device {
	mapped := &mappedDevice{start: start, end: end, mask: 0xffffff, device: device}
	if ws, ok := device.(WaitStateDevice); ok {
		return &mappedWaitStateDevice{mappedDevice: mapped, waitStateDevice: ws}
	}
	return mapped
}

func (d *mappedDevice) setAddressMask(mask uint32) {
	d.mask = mask
}

func (d *mappedDevice) AddressRange() (uint32, uint32) {
	return d.start & d.mask, d.end & d.mask
}

func (d *mappedDevice) Contains(address uint32) bool {
	address &= d.mask
	return address >= d.start&d.mask && address <= d.end&d.mask
}

func (d *mappedDevice) Read(size Size, address uint32) (uint32, error) {
	if !d.containsAccess(size, address) {
		return 0, BusError(address & d.mask)
	}
	return d.device.Read(size, address)
}

func (d *mappedDevice) Peek(size Size, address uint32) (uint32, error) {
	if !d.containsAccess(size, address) {
		return 0, BusError(address & d.mask)
	}
	return peekDevice(d.device, size, address)
}

func (d *mappedDevice) Write(size Size, address uint32, value uint32) error {
	if !d.containsAccess(size, address) {
		return BusError(address & d.mask)
	}
	return d.device.Write(size, address, value)
}

func (d *mappedDevice) Reset() {
	d.device.Reset()
}

func (d *mappedWaitStateDevice) WaitStates(size Size, address uint32) uint32 {
	return d.waitStateDevice.WaitStates(size, address)
}

func (d *mappedDevice) containsAccess(size Size, address uint32) bool {
	address &= d.mask
	if !d.Contains(address) {
		return false
	}

	end := address + uint32(size) - 1
	if end < address {
		return false
	}

	return end <= d.end&d.mask
}

func peekDevice(dev Device, size Size, address uint32) (uint32, error) {
	peekable, ok := dev.(PeekDevice)
	if !ok {
		return 0, fmt.Errorf("m68kemu: peek at %08x: %w", address, errors.ErrUnsupported)
	}
	return peekable.Peek(size, address)
}

func (b *Bus) addPageRange(page, start, end uint32, dev Device, contains func(uint32) bool, span *memorySpan) {
	if start > end {
		return
	}

	table := &b.low
	if top := page >> 8; top != 0 {
		if b.high[top] == nil {
			b.high[top] = new(pageTable)
		}
		table = b.high[top]
	}
	existing := table[page&0xff].ranges
	uncovered := make([]pageRange, 0, 1)
	cursor := start
	for _, current := range existing {
		if current.end < cursor {
			continue
		}
		if current.start > end {
			break
		}
		if cursor < current.start {
			uncovered = append(uncovered, pageRange{
				start:    cursor,
				end:      min(end, current.start-1),
				device:   dev,
				contains: contains,
				span:     span,
			})
		}
		if current.end >= end {
			cursor = end + 1
			break
		}
		cursor = current.end + 1
	}
	if cursor <= end {
		uncovered = append(uncovered, pageRange{start: cursor, end: end, device: dev, contains: contains, span: span})
	}
	if len(uncovered) == 0 {
		return
	}

	merged := make([]pageRange, 0, len(existing)+len(uncovered))
	i, j := 0, 0
	for i < len(existing) && j < len(uncovered) {
		if existing[i].start <= uncovered[j].start {
			merged = append(merged, existing[i])
			i++
			continue
		}
		merged = append(merged, uncovered[j])
		j++
	}
	merged = append(merged, existing[i:]...)
	merged = append(merged, uncovered[j:]...)
	table[page&0xff].ranges = merged
}

// pageFor returns the page that holds the masked address. The uint8 indexes
// keep the lookups free of bounds checks.
func (b *Bus) pageFor(address uint32) *page {
	if top := uint8(address >> 24); top != 0 {
		if table := b.high[top]; table != nil {
			return &table[uint8(address>>16)]
		}
		return &noPage
	}
	return &b.low[uint8(address>>16)]
}

// findInRanges returns the range of a page that holds address.
func findInRanges(ranges []pageRange, address uint32) *pageRange {
	lo, hi := 0, len(ranges)
	for lo < hi {
		mid := lo + (hi-lo)/2
		current := &ranges[mid]
		if address < current.start {
			hi = mid
			continue
		}
		if address > current.end {
			lo = mid + 1
			continue
		}
		return current
	}
	return nil
}
