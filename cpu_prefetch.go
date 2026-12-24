package m68kemu

import "errors"

// The MC68000's further prefetch. When an instruction ends, the MC68000's
// prefetch queue holds the next opcode and the word after it: the last
// prefetch of an instruction fetches the word two ahead of the next
// instruction. Where that prefetch falls among the instruction's writes
// decides whether a write to that word changes the next instruction, and
// that depends on the instruction (see prefetchOrderOf).
//
// prefetchedWord fetches the word two ahead only when the next instruction
// starts, after every write. writeOperand, which writes the memory operands
// of the instructions whose order differs, fetches it earlier and keeps it
// in the queue (aheadValid, aheadWord), or fetches the next opcode again
// after the write.

// prefetchOrder is when an instruction's last prefetch falls relative to
// its operand writes.
type prefetchOrder uint8

const (
	// prefetchAfterWrites: the writes come first, as prefetchedWord models
	// it. MOVE to most destinations, MOVEM, MOVEP, LINK, TAS and the
	// instructions that change the program flow.
	prefetchAfterWrites prefetchOrder = iota
	// prefetchBeforeWrites: the word two ahead is fetched before the
	// writes. The instructions that read, modify and write their operand,
	// Scc, MOVE from SR, MOVE to -(An) and PEA but for absolute addresses.
	prefetchBeforeWrites
	// prefetchBetweenWrites: ADDX.L and SUBX.L -(Ay),-(Ax) write the low
	// word of their result, prefetch, and write the high word.
	prefetchBetweenWrites
	// prefetchAfterLateWrites: MOVE from memory to an absolute long address
	// writes before it fetches even the next opcode.
	prefetchAfterLateWrites
)

// prefetchOrderOf returns the prefetch order of opcode ir on the MC68000.
// It was checked against the bus cycles of every instruction in the
// SingleStepTests 68000 test suite that writes to memory. Opcodes that do
// not write memory get prefetchAfterWrites, or an order that is never used.
func prefetchOrderOf(ir uint16) prefetchOrder {
	mode, reg := (ir>>3)&7, ir&7
	size := (ir >> 6) & 3
	memory := mode >= 2
	before := func(b bool) prefetchOrder {
		if b {
			return prefetchBeforeWrites
		}
		return prefetchAfterWrites
	}

	switch ir >> 12 {
	case 0x1, 0x2, 0x3: // MOVE
		dstMode, dstReg := (ir>>6)&7, (ir>>9)&7
		switch {
		case dstMode == 4:
			return prefetchBeforeWrites
		case dstMode == 7 && dstReg == 1 && memory && !(mode == 7 && reg == 4):
			return prefetchAfterLateWrites
		}
		return prefetchAfterWrites
	case 0x0:
		if ir&0x0100 != 0 || ir&0xff00 == 0x0800 { // bit operations, MOVEP
			return before(mode != 1 && size != 0 && memory) // not MOVEP or BTST
		}
		switch (ir >> 9) & 7 {
		case 0, 1, 2, 3, 5: // ORI, ANDI, SUBI, ADDI, EORI
			return before(size != 3 && memory)
		}
	case 0x4:
		switch {
		case ir&0xff00 == 0x4000, ir&0xff00 == 0x4200, ir&0xff00 == 0x4400, ir&0xff00 == 0x4600:
			return before(memory) // NEGX, MOVE from SR, CLR, NEG, NOT
		case ir&0xffc0 == 0x4800: // NBCD
			return before(memory)
		case ir&0xffc0 == 0x4840: // PEA, SWAP
			return before(memory && !(mode == 7 && reg <= 1))
		}
	case 0x5: // ADDQ, SUBQ, Scc
		return before(memory)
	case 0x8, 0xc:
		if ir&0x1f0 == 0x100 { // SBCD, ABCD
			return before(ir&8 != 0)
		}
		return before(ir&0x100 != 0 && size != 3 && memory) // OR, AND Dn,<ea>
	case 0x9, 0xd:
		if ir&0x130 == 0x100 && size != 3 { // SUBX, ADDX
			switch {
			case ir&8 == 0:
				return prefetchAfterWrites
			case size == 2:
				return prefetchBetweenWrites
			}
			return prefetchBeforeWrites
		}
		return before(ir&0x100 != 0 && size != 3 && memory) // SUB, ADD Dn,<ea>
	case 0xb:
		return before(ir&0x100 != 0 && size != 3 && memory) // EOR
	case 0xe:
		return before(size == 3 && memory) // shifts and rotates of memory
	}
	return prefetchAfterWrites
}

// writeOperand writes value to an instruction's memory operand. On the
// MC68000 it keeps the instruction's order of its writes and its last
// prefetch.
func (cpu *CPU) writeOperand(size Size, address, value uint32) error {
	if !cpu.prefetch {
		return cpu.write(size, address, value)
	}
	return cpu.writeOperandPrefetching(size, address, value)
}

func (cpu *CPU) writeOperandPrefetching(size Size, address, value uint32) error {
	switch order := opcodeMetaTable[cpu.regs.IR].prefetchOrder; order {
	case prefetchAfterWrites:
		return cpu.write(size, address, value)
	case prefetchBeforeWrites:
		cpu.prefetchAhead()
		return cpu.write(size, address, value)
	default:
		return cpu.writeOperandReordered(order, size, address, value)
	}
}

// writeOperandReordered is writeOperand for ADDX.L and SUBX.L with -(An),
// and for MOVE from memory to an absolute long address.
func (cpu *CPU) writeOperandReordered(order prefetchOrder, size Size, address, value uint32) error {
	if order == prefetchBetweenWrites {
		cpu.prefetchAhead()
	}
	if err := cpu.write(size, address, value); err != nil {
		if order == prefetchAfterLateWrites {
			cpu.fault.pc -= uint32(Word) // the last address word is not yet fetched
		}
		return err
	}
	switch order {
	case prefetchBetweenWrites:
		// The prefetch saw the low word of the result.
		if cpu.aheadValid && (address+2)&cpu.addrMask == (cpu.prefetchAddress+2)&cpu.addrMask {
			cpu.aheadValid = false
			cpu.prefetchAhead()
		}
	case prefetchAfterLateWrites:
		// The CPU fetched the next opcode after the write.
		if !cpu.prefetchValid || cpu.flowChanged {
			break
		}
		if offset := (cpu.prefetchAddress - address) & cpu.addrMask; offset < uint32(size) || offset == cpu.addrMask {
			if w, ok := cpu.prefetchQueueWord(cpu.prefetchAddress); ok {
				cpu.prefetchWord = w
			} else {
				cpu.prefetchValid = false
			}
		}
	}
	return nil
}

// prefetchAhead fetches the word two ahead of the next instruction, the word
// after the one in the prefetch queue, into the queue.
func (cpu *CPU) prefetchAhead() {
	if cpu.aheadValid || !cpu.prefetchValid || cpu.flowChanged || cpu.prefetchAddress != cpu.regs.PC {
		return
	}
	address := cpu.prefetchAddress + uint32(Word)
	// The common case of prefetchedWord: the cached code page.
	if idx := address&cpu.addrMask - cpu.code.base; !cpu.traceInstructions && cpu.code.wait == 0 &&
		address&1 == 0 && uint64(idx)+2 <= uint64(len(cpu.code.mem)) {
		cpu.aheadWord = uint16(cpu.code.mem[idx])<<8 | uint16(cpu.code.mem[idx+1])
		cpu.aheadValid = true
		return
	}
	cpu.aheadWord, cpu.aheadValid = cpu.prefetchQueueWord(address)
}

// prefetchQueueWord reads the instruction word at address for the prefetch
// queue. A fault is not reported (ok is false): the word is read again, and
// the fault taken, when the CPU uses it.
func (cpu *CPU) prefetchQueueWord(address uint32) (w uint16, ok bool) {
	if w, ok := cpu.readProgramFastWord(address); ok {
		return w, true
	}
	fault := cpu.fault
	value, err := cpu.readProgram(Word, address)
	if err != nil {
		cpu.fault = fault
		return 0, false
	}
	return uint16(value), true
}

// readBeforeWrite reads dst, a memory operand that an instruction only
// writes, before the write, as the MC68000 does for CLR, Scc and MOVE from
// SR. The value is not used; the read can fault, and a device sees it.
func (cpu *CPU) readBeforeWrite(dst modifier) error {
	if !cpu.prefetch || (cpu.regs.IR>>3)&7 < 2 {
		return nil
	}
	_, err := dst.read()
	return err
}

// jumpTo sets the PC to target, for an instruction that changes the program
// flow. The MC68000 prefetches the target in the instruction, so for an odd
// target it takes the address error there (see jumpFault); the later models
// take it when they fetch the next instruction.
func (cpu *CPU) jumpTo(target uint32) error {
	if cpu.prefetch && target&1 != 0 {
		return cpu.jumpFault(target)
	}
	cpu.regs.PC = target
	cpu.flowChanged = true
	return nil
}

// jumpFault records the address error of the MC68000's prefetch at an odd
// target. The CPU stacks a read of the program space, with I/N set, at
// target, and target less 4 as the PC.
func (cpu *CPU) jumpFault(target uint32) error {
	cpu.fault = faultInfo{
		address:        target & cpu.addrMask,
		accessAddress:  target,
		pc:             target - 4,
		ir:             cpu.regs.IR,
		functionCode:   cpu.programFunctionCode(),
		notInstruction: true,
		valid:          true,
		size:           Word,
	}
	return AddressError(target & cpu.addrMask)
}

// isAddressError reports whether err is, or wraps, an AddressError.
func isAddressError(err error) bool {
	_, ok := errors.AsType[AddressError](err)
	return ok
}

// unwindLowWordFirst corrects, on the MC68000, the predecrement of register
// reg from orig for an access of size that took an address error. The CPU
// decrements by 2 and accesses the low word of a long first, so it faults
// at orig less 2, with the register there.
func (cpu *CPU) unwindLowWordFirst(err error, size Size, reg uint16, orig uint32) {
	if !cpu.prefetch || size != Long || !isAddressError(err) {
		return
	}
	cpu.regs.A[reg] = orig - uint32(Word)
	cpu.fault.accessAddress = orig - uint32(Word)
	cpu.fault.address = cpu.fault.accessAddress & cpu.addrMask
}
