package m68kemu

// Hold takes the bus from the CPU for cycles CPU cycles, as another bus
// master does with the MC68000's bus request and grant (BR, BG and BGACK):
// on the Atari ST the blitter and the DMA chip. The CPU starts no further
// instruction or interrupt until the cycles have passed; scheduler events
// still run at their times. Holds queue: one that is asked for while the
// bus is held starts when the earlier one ends. While the CPU is stopped by
// STOP, a hold passes with the idle time.
//
// A hold asked for during an instruction, for example by a device whose
// register the instruction writes, starts at the end of that instruction,
// where the CPU counts the access. Call Hold on the CPU's goroutine: from a
// device access or a scheduler event, or between Steps. It does nothing on
// a bus without a CPU.
func (b *Bus) Hold(cycles uint64) {
	cpu := b.cpu
	if cpu == nil || cycles == 0 {
		return
	}
	cpu.busFreeAt = max(cpu.busFreeAt, cpu.cycles) + cycles
	cpu.holdPending, cpu.debugActive = true, true
}

// waitForBus lets the cycles pass until the bus is free again. It moves on
// from one scheduler event to the next, so an event sees the cycle count of
// its own time and a hold it asks for starts there.
func (cpu *CPU) waitForBus() {
	for cpu.cycles < cpu.busFreeAt {
		end := min(cpu.busFreeAt, max(cpu.nextEvent, cpu.cycles+1))
		cpu.addCycles(uint32(min(end-cpu.cycles, 1<<30)))
	}
}
