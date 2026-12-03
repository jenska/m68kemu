package m68kemu

import "fmt"

// FunctionCode is the address space of a bus access, the value the CPU drives
// on its FC2-FC0 pins (on the MC68040, the equivalent of its TT and TM pins).
// A device that implements FunctionCodeDevice sees it with every access the
// CPU makes, for example to answer only supervisor accesses, as the Atari
// ST's GLUE does for its I/O area and the first 2 KB of RAM.
type FunctionCode uint8

const (
	FCUserData          FunctionCode = 1
	FCUserProgram       FunctionCode = 2
	FCSupervisorData    FunctionCode = 5
	FCSupervisorProgram FunctionCode = 6
	FCCPUSpace          FunctionCode = 7
)

// Supervisor reports whether fc is a supervisor space (FC2 set).
func (fc FunctionCode) Supervisor() bool { return fc&4 != 0 }

// Program reports whether fc is a program space: instruction fetches, and
// the operands of PC-relative addressing modes on the MC68000.
func (fc FunctionCode) Program() bool { return fc&3 == 2 }

func (fc FunctionCode) String() string {
	switch fc {
	case FCUserData:
		return "user data"
	case FCUserProgram:
		return "user program"
	case FCSupervisorData:
		return "supervisor data"
	case FCSupervisorProgram:
		return "supervisor program"
	case FCCPUSpace:
		return "CPU space"
	}
	return fmt.Sprintf("FunctionCode(%d)", uint8(fc))
}

// FunctionCodeDevice is a Device that sees the function code of every access
// the CPU makes: the CPU's reads and writes reach it through ReadFC and
// WriteFC instead of Read and Write. Read and Write remain for accesses
// without a CPU, such as Bus.Read from the host.
//
// The function code tells user from supervisor and program from data
// accesses. MOVES on the MC68010 and later accesses the space SFC or DFC
// names. The MMUs' table searches use the supervisor data space, as does
// exception stacking; reading vectors and the reset vectors uses the
// supervisor program space.
//
// The CPU reads and writes the memory of a MemoryDevice directly, without
// calling it, so a MemoryDevice that also implements FunctionCodeDevice is
// called like any other device instead. To guard part of a RAM by function
// code, put a FunctionCodeDevice for that range ahead of the RAM on the bus
// and let it forward the accesses it allows.
type FunctionCodeDevice interface {
	Device
	ReadFC(fc FunctionCode, size Size, address uint32) (uint32, error)
	WriteFC(fc FunctionCode, size Size, address uint32, value uint32) error
}

// hasFunctionCodes reports whether dev, or the device a MapDevice wrapper
// holds, implements FunctionCodeDevice.
func hasFunctionCodes(dev Device) bool {
	switch d := dev.(type) {
	case *mappedDevice:
		return hasFunctionCodes(d.device)
	case *mappedWaitStateDevice:
		return hasFunctionCodes(d.device)
	}
	_, ok := dev.(FunctionCodeDevice)
	return ok
}

// ReadFC is Read for an access in the address space fc: a device that
// implements FunctionCodeDevice gets the access through ReadFC.
func (b *Bus) ReadFC(fc FunctionCode, s Size, address uint32) (uint32, error) {
	return b.read(s, address, fc, b.hasFunctionCodeDevices)
}

// WriteFC is Write for an access in the address space fc: a device that
// implements FunctionCodeDevice gets the access through WriteFC.
func (b *Bus) WriteFC(fc FunctionCode, s Size, address uint32, value uint32) error {
	return b.write(s, address, value, fc, b.hasFunctionCodeDevices)
}

func (d *mappedDevice) ReadFC(fc FunctionCode, size Size, address uint32) (uint32, error) {
	if !d.containsAccess(size, address) {
		return 0, BusError(address & d.mask)
	}
	if fd, ok := d.device.(FunctionCodeDevice); ok {
		return fd.ReadFC(fc, size, address)
	}
	return d.device.Read(size, address)
}

func (d *mappedDevice) WriteFC(fc FunctionCode, size Size, address uint32, value uint32) error {
	if !d.containsAccess(size, address) {
		return BusError(address & d.mask)
	}
	if fd, ok := d.device.(FunctionCodeDevice); ok {
		return fd.WriteFC(fc, size, address, value)
	}
	return d.device.Write(size, address, value)
}
