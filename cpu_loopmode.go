package m68kemu

// The MC68010's loop mode (M68000 User's Manual, appendix A): a DBcc whose
// displacement is -4 and that branches back to a one-word loop mode
// instruction right before it runs the pair from the CPU's prefetch queue,
// with no instruction fetches, in the times of tables 9-3 to 9-17. The
// emulator enters loop mode at the first DBcc that branches back so, which
// is when the real CPU has the pair in its queue, and leaves it when the
// loop ends, an exception or interrupt takes the CPU elsewhere, or the
// program counter is set from outside.
//
// In loop mode the looped instruction is charged no time of its own: the
// DBcc charges the pair's time from the tables, so cycles and scheduler
// time advance at the DBcc. Interrupts are taken after the DBcc only, as on
// the real CPU. A write to the looped instruction does not change it while
// the loop runs. The trace bits keep the CPU out of loop mode.

// Loop mode outcomes of a DBcc: the index into loopState.times.
const (
	loopContinued = iota // valid count, cc false: the loop goes on
	loopCCTrue           // valid count, cc true: the loop ends
	loopExpired          // the count expired: the loop ends
)

// loopState is the MC68010's loop mode state.
type loopState struct {
	active bool
	pc     uint32    // address of the looped instruction; the DBcc follows
	opcode uint16    // the looped instruction
	dbcc   uint16    // the DBcc's opcode
	times  [3]uint32 // the pair's cycles for each outcome
}

// loopTimes returns the loop mode times of opcode, the looped instruction
// together with its DBcc, for the loop continued, ended by the condition
// and ended by the count; ok is false for an instruction that cannot loop.
func loopTimes(opcode uint16) (times [3]uint32, ok bool) {
	mode := (opcode >> 3) & 7
	memory := mode >= 2 && mode <= 4 // (An), (An)+, -(An)
	predec := uint32(0)
	if mode == 4 {
		predec = 2
	}
	size := (opcode >> 6) & 3 // 0 byte, 1 word, 2 long for most groups
	opmode := (opcode >> 6) & 7

	switch opcode >> 12 {
	case 0x1, 0x2, 0x3: // MOVE (tables 9-3 and 9-5)
		long := opcode>>12 == 0x2
		dstMode := (opcode >> 6) & 7
		if dstMode < 2 || dstMode > 4 || mode > 4 {
			return times, false
		}
		if mode <= 1 { // Dn or An to (Ax) or (Ax)+
			if dstMode == 4 || mode == 1 && opcode>>12 == 0x1 {
				return times, false
			}
			if long {
				return [3]uint32{14, 20, 18}, true
			}
			return [3]uint32{10, 18, 16}, true
		}
		extra := predec
		if dstMode == 4 {
			extra += 2
		}
		if long {
			return plus([3]uint32{22, 28, 24}, extra)
		}
		return plus([3]uint32{14, 20, 18}, extra)

	case 0x4: // single operand (table 9-11)
		if !memory || size == 3 {
			return times, false
		}
		var bw, l [3]uint32
		switch opcode & 0xff00 {
		case 0x4200: // CLR
			bw, l = [3]uint32{10, 18, 16}, [3]uint32{14, 22, 20}
		case 0x4000, 0x4400, 0x4600: // NEGX, NEG, NOT
			bw, l = [3]uint32{16, 22, 20}, [3]uint32{24, 30, 28}
		case 0x4a00: // TST
			bw, l = [3]uint32{12, 18, 16}, [3]uint32{18, 24, 20}
		case 0x4800: // NBCD
			if size != 0 {
				return times, false
			}
			return plus([3]uint32{18, 24, 22}, predec)
		default:
			return times, false
		}
		if size == 2 {
			return plus(l, predec)
		}
		return plus(bw, predec)

	case 0xe: // memory shifts and rotates by one (table 9-13)
		if opcode&0x08c0 != 0x00c0 || !memory {
			return times, false
		}
		return plus([3]uint32{18, 24, 22}, predec)

	case 0x8, 0x9, 0xb, 0xc, 0xd:
		return standardLoopTimes(opcode, opmode, mode, memory, predec)
	}
	return times, false
}

// plus returns t with extra cycles added to each outcome, and true.
func plus(t [3]uint32, extra uint32) ([3]uint32, bool) {
	return [3]uint32{t[0] + extra, t[1] + extra, t[2] + extra}, true
}

// standardLoopTimes is loopTimes for OR, SUB, CMP, EOR, AND and ADD with
// their address, extended and BCD forms (tables 9-7 and 9-17).
func standardLoopTimes(opcode, opmode, mode uint16, memory bool, predec uint32) (times [3]uint32, ok bool) {
	line := opcode >> 12
	long := opmode&3 == 2
	switch {
	case opmode == 3 || opmode == 7: // ADDA, SUBA, CMPA; MULU, MULS, DIVU, DIVS
		if !memory {
			return times, false
		}
		switch line {
		case 0x9, 0xd:
			if opmode == 7 {
				return plus([3]uint32{22, 28, 26}, predec)
			}
			return plus([3]uint32{18, 24, 22}, predec)
		case 0xb:
			if opmode == 7 {
				return plus([3]uint32{18, 24, 20}, predec)
			}
			return plus([3]uint32{12, 18, 16}, predec)
		}
		return times, false

	case opmode < 3: // <ea>,Dn
		if !memory {
			return times, false
		}
		switch line {
		case 0xb: // CMP
			if long {
				return plus([3]uint32{18, 24, 20}, predec)
			}
			return plus([3]uint32{12, 18, 16}, predec)
		case 0x9: // SUB
			if long {
				return plus([3]uint32{20, 26, 24}, predec)
			}
		case 0xd, 0xc, 0x8: // ADD, AND, OR
			if long {
				return plus([3]uint32{22, 28, 26}, predec)
			}
		}
		return plus([3]uint32{16, 22, 20}, predec)

	default: // opmode 4-6: Dn,<ea>, or the register-pair forms
		if memory {
			if long {
				return plus([3]uint32{24, 30, 28}, predec)
			}
			return plus([3]uint32{16, 22, 20}, predec)
		}
		if mode != 1 { // Dn,Dn forms and EOR Dn,Dn
			return times, false
		}
		// -(Ay),-(Ax) for ADDX, SUBX, ABCD, SBCD and (Ay)+,(Ax)+ for CMPM.
		switch {
		case line == 0xb: // CMPM
			if long {
				return [3]uint32{24, 30, 26}, true
			}
			return [3]uint32{14, 20, 18}, true
		case line == 0x9 || line == 0xd: // SUBX, ADDX
			if long {
				return [3]uint32{32, 38, 36}, true
			}
			return [3]uint32{22, 28, 26}, true
		case opmode == 4: // SBCD, ABCD
			return [3]uint32{24, 30, 28}, true
		}
		return times, false // EXG
	}
}

// enterLoop is called on the MC68010 by a DBcc that branches back by -4 to
// target. The registers saved at the start of the DBcc hold in IR the
// instruction that ran before it; a loop mode instruction there is one word
// long and does not branch, so it ran at target, and the pair runs in loop
// mode from now on, through executeNextDebug.
func (cpu *CPU) enterLoop(target uint32) {
	if cpu.regs.SR&srTrace != 0 {
		return
	}
	opcode := cpu.restartRegs.IR
	times, ok := loopTimes(opcode)
	if !ok {
		return
	}
	cpu.loop = loopState{active: true, pc: target, opcode: opcode, dbcc: cpu.regs.IR, times: times}
	cpu.debugActive = true
}

// endLoop leaves loop mode.
func (cpu *CPU) endLoop() {
	if cpu.loop.active {
		cpu.loop.active = false
		cpu.refreshRunModes()
	}
}

// loopCycles charges the rest of the loop pair's time for outcome at the
// end of the DBcc, which has been charged its own table time.
func (cpu *CPU) loopCycles(outcome int) {
	if t, own := cpu.loop.times[outcome], cpu.ops.cycles[cpu.regs.IR]; t > own {
		cpu.addCycles(t - own)
	}
	if outcome != loopContinued {
		cpu.endLoop()
	}
}

// loopOpcode returns the opcode at pc while loop mode runs the instruction
// there from the prefetch queue, and advances the program counter.
func (cpu *CPU) loopOpcode(pc uint32) (opcode uint16, looped, ok bool) {
	l := &cpu.loop
	switch pc {
	case l.pc:
		opcode, looped = l.opcode, true
	case l.pc + 2:
		opcode = l.dbcc
	default:
		cpu.endLoop()
		return 0, false, false
	}
	cpu.rememberOpcodePC(pc)
	cpu.regs.PC += uint32(Word)
	return opcode, looped, true
}

// dispatchLooped runs the looped instruction in loop mode: as
// dispatchInstruction, but without charging its time, which the DBcc
// charges for the pair.
func (cpu *CPU) dispatchLooped(opcode uint16) error {
	cpu.regs.IR = opcode
	if err := cpu.ops.handlers[opcode](cpu); err != nil {
		cpu.endLoop()
		return cpu.handleFaultError(err, true)
	}
	return nil
}
