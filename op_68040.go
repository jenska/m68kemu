package m68kemu

// Instructions the MC68040 adds to the MC68030 set, in F-line slots that
// belong to coprocessors 2 and 3 on the MC68020 and MC68030: CINV and CPUSH
// (coprocessor 2's general and conditional slots), the MMU instructions
// PFLUSH and PTEST (its cpSAVE and cpRESTORE slots) and MOVE16 (coprocessor
// 3's general slots).

func register68040(b *tableBuilder) {
	if b.model < M68040 {
		return
	}
	b.replace(cacheInstruction, 0xf400, 0xff00, 0, constantCycles(16))
	b.replace(mmu040Instruction, 0xf500, 0xffe0, 0, constantCycles(16))
	b.replace(mmu040Instruction, 0xf548, 0xfff8, 0, constantCycles(24))
	b.replace(mmu040Instruction, 0xf568, 0xfff8, 0, constantCycles(24))
	b.replace(move16, 0xf600, 0xffe0, 0, constantCycles(18))
	b.replace(move16, 0xf620, 0xfff8, 0, constantCycles(18))
}

// cacheInstruction is CINV and CPUSH: they invalidate, and CPUSH first
// pushes, the lines of one line (scope 01), one page (10) or all lines (11)
// of the data cache, the instruction cache, both or none. The emulator has
// no caches, so they only check privilege. Scope 00 is not defined and
// takes the line-F exception.
func cacheInstruction(cpu *CPU) error {
	if (cpu.regs.IR>>3)&3 == 0 {
		return cpu.opcodeException(XLineF, cpu.currentOpcodeAddress(cpu.regs.PC-2))
	}
	_, err := cpu.requireSupervisor()
	return err
}

// move16 copies a 16-byte line: from (Ax)+ to (Ay)+, or between (Ay),
// (Ay)+ and an absolute long address. The addresses are rounded down to a
// multiple of 16, and postincrement adds 16; with Ax = Ay the register is
// incremented once. The line is read before it is written.
func move16(cpu *CPU) error {
	var src, dst uint32
	var incSrc, incDst *uint32
	if cpu.regs.IR&0x0020 != 0 { // MOVE16 (Ax)+,(Ay)+
		ext, err := cpu.popPc(Word)
		if err != nil {
			return err
		}
		if ext&0x8fff != 0x8000 {
			return cpu.opcodeException(XLineF, cpu.currentOpcodeAddress(cpu.regs.PC-4))
		}
		incSrc, incDst = &cpu.regs.A[cpu.regs.IR&7], &cpu.regs.A[(ext>>12)&7]
		src, dst = *incSrc, *incDst
		if incSrc == incDst {
			incDst = nil
		}
	} else {
		abs, err := cpu.popPc(Long)
		if err != nil {
			return err
		}
		ay := &cpu.regs.A[cpu.regs.IR&7]
		opmode := (cpu.regs.IR >> 3) & 3
		if opmode&1 == 0 { // (Ay)+ or (Ay) to (xxx).L
			src, dst = *ay, abs
			if opmode == 0 {
				incSrc = ay
			}
		} else { // (xxx).L to (Ay)+ or (Ay)
			src, dst = abs, *ay
			if opmode == 1 {
				incDst = ay
			}
		}
	}
	var line [4]uint32
	for i := range line {
		v, err := cpu.read(Long, src&^15+uint32(i)*4)
		if err != nil {
			return cpu.move16Fault(err)
		}
		line[i] = v
	}
	for i, v := range line {
		if err := cpu.write(Long, dst&^15+uint32(i)*4, v); err != nil {
			return cpu.move16Fault(err)
		}
	}
	if incSrc != nil {
		*incSrc += 16
	}
	if incDst != nil {
		*incDst += 16
	}
	return nil
}

// move16Fault marks the access fault err of a MOVE16 as a line transfer, so
// the access error frame shows the MOVE16 transfer type and the line size.
func (cpu *CPU) move16Fault(err error) error {
	cpu.fault.move16 = true
	return err
}
