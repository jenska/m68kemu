package m68kemu

// VPADevice is implemented by a 6800-type peripheral, such as the keyboard
// and MIDI ACIAs of the Atari ST, that ends a bus cycle of the MC68000 or
// MC68010 with VPA instead of DTACK. VPA reports whether it does so for an
// access of size s at address.
//
// The CPU then runs the cycle in step with the E clock, its clock divided
// by ten. That costs 6 cycles more than a normal bus cycle, and the first
// such access of an instruction also waits until the cycle count reaches
// the next multiple of 10, for 0 to 9 cycles. A long access is two word
// cycles and costs the 6 cycles twice. The times are those measured on an
// 8 MHz Atari ST: move.b (a0),d0 from an ACIA takes 8 + 6 + n cycles,
// move.l (a0),d0 takes 12 + 6 + 6 + n, where n is the wait for the E clock.
//
// The cycle count is the CPU's, so the E clock runs from Reset. The CPU
// charges an instruction's table time before it runs it, so the phase of
// the E clock is taken at the end of the accessing instruction, where a
// 68000 write lands. Only the MC68000 and MC68010 have an
// E clock; on the other models VPA is not asked. A device that implements
// VPADevice is also called for its memory, even if it is a MemoryDevice.
type VPADevice interface {
	VPA(s Size, address uint32) bool
}

const (
	// eClockPeriod is the period of the E clock, in CPU cycles.
	eClockPeriod = 10
	// vpaCycles is what a VPA bus cycle costs beyond a normal one, after
	// the wait for the E clock.
	vpaCycles = 6
)

// vpaWait returns the wait states of an access to dev that ends with VPA:
// vpaCycles, plus the wait for the E clock on the first such access of the
// instruction. It returns 0 for any other access.
func (b *Bus) vpaWait(size Size, address uint32, dev Device) uint32 {
	cpu := b.cpu
	if cpu == nil || cpu.model > M68010 {
		return 0
	}
	v, ok := unwrapDevice(dev).(VPADevice)
	if !ok || !v.VPA(size, address) {
		return 0
	}
	states := uint32(vpaCycles)
	// vpaInstruction is instructionStartCycles+1 of the instruction that
	// waited for the E clock last, so 0 means none since Reset. No two
	// instructions start at the same cycle.
	if mark := cpu.instructionStartCycles + 1; cpu.vpaInstruction != mark {
		cpu.vpaInstruction = mark
		states += eClockWait(cpu.cycles)
	}
	return states
}

// eClockWait returns the cycles from cycles to the next E clock period.
func eClockWait(cycles uint64) uint32 {
	return uint32((eClockPeriod - cycles%eClockPeriod) % eClockPeriod)
}
