package m68kemu

func registerBranches(b *tableBuilder) {
	// BRA/Bcc with 8- or 16-bit displacement (no 32-bit on 68000)
	for cond := range uint16(16) {
		match := uint16(0x6000) | (cond << 8)
		// Table 8-9: 8 cycles for a short branch not taken; branch adds the rest.
		b.add(branch, match, 0xff00, 0, constantCycles(8))
	}

	for cond := range uint16(16) {
		match := uint16(0x50c8) | (cond << 8)
		// Table 8-9: 10 cycles when the loop branches; dbcc adds the rest.
		b.add(dbcc, match, 0xfff8, 0, constantCycles(10))
	}

	// Scc
	b.add(scc, 0x50c0, 0xf0c0, eaMaskDataRegister|eaMaskIndirect|
		eaMaskPostIncrement|eaMaskPreDecrement|eaMaskDisplacement|eaMaskIndex|
		eaMaskAbsoluteShort|eaMaskAbsoluteLong, sccCycleCalculator())
}

func branch(cpu *CPU) error {
	cond := (cpu.regs.IR >> 8) & 0xf
	displacement := int32(int8(cpu.regs.IR))
	basePC := cpu.regs.PC

	wordDisplacement := displacement == 0
	if wordDisplacement {
		ext, err := cpu.popPc(Word)
		if err != nil {
			return err
		}
		displacement = int32(int16(ext))
	}

	// BRA and BSR are tested first so they skip the call to conditionTrue.
	taken := cond == 0x0 || cond == 0x1 || conditionTrue(cpu, cond)

	if !taken {
		if wordDisplacement { // Bcc.W not taken: 12
			cpu.addCycles(4)
		}
		return nil
	}
	if cond == 0x1 { // BSR pushes return address
		if err := cpu.push(Long, cpu.regs.PC); err != nil {
			return err
		}
	}
	// The time is charged after the jump: an address error at an odd
	// target has its own (see jumpTimeBefore).
	if err := cpu.jumpTo(uint32(int32(basePC) + displacement)); err != nil {
		return err
	}
	if cond == 0x1 { // BSR: 18
		cpu.addCycles(10)
	} else { // BRA/Bcc taken: 10
		cpu.addCycles(2)
	}
	return nil
}

func dbcc(cpu *CPU) error {
	cond := (cpu.regs.IR >> 8) & 0xf
	basePC := cpu.regs.PC

	var displacement uint32
	if cpu.loop.active {
		// Loop mode: the displacement is -4, from the prefetch queue.
		displacement = 0xfffc
		cpu.regs.PC += uint32(Word)
	} else {
		var err error
		if displacement, err = cpu.popPc(Word); err != nil {
			return err
		}
	}

	if conditionTrue(cpu, cond) {
		if cpu.loop.active {
			cpu.loopCycles(loopCCTrue)
		} else {
			cpu.addCycles(2) // condition true: 12
		}
		return nil
	}

	reg := cpu.regs.IR & 0x7
	counter := uint16(cpu.regs.D[reg]) - 1
	cpu.regs.D[reg] = (cpu.regs.D[reg] &^ 0xffff) | uint32(counter)

	switch {
	case counter == 0xffff && cpu.loop.active:
		cpu.loopCycles(loopExpired)
	case counter == 0xffff:
		cpu.addCycles(4) // counter expired: 14
	default:
		if err := cpu.jumpTo(uint32(int32(basePC) + int32(int16(displacement)))); err != nil {
			return err
		}
		switch {
		case cpu.loop.active:
			cpu.loopCycles(loopContinued)
		case cpu.loopCapable && displacement == 0xfffc:
			cpu.enterLoop(basePC - 4)
		}
	}
	return nil
}

func conditionTrue(cpu *CPU, cond uint16) bool {
	switch cond {
	case 0x0: // True (BRA/BSR)
		return true
	case 0x1: // False
		return false
	case 0x2: // HI (C=0 and Z=0)
		return (cpu.regs.SR & (srCarry | srZero)) == 0
	case 0x3: // LS (C=1 or Z=1)
		return (cpu.regs.SR & (srCarry | srZero)) != 0
	case 0x4: // CC
		return (cpu.regs.SR & srCarry) == 0
	case 0x5: // CS
		return (cpu.regs.SR & srCarry) != 0
	case 0x6: // NE
		return (cpu.regs.SR & srZero) == 0
	case 0x7: // EQ
		return (cpu.regs.SR & srZero) != 0
	case 0x8: // VC
		return (cpu.regs.SR & srOverflow) == 0
	case 0x9: // VS
		return (cpu.regs.SR & srOverflow) != 0
	case 0xa: // PL
		return (cpu.regs.SR & srNegative) == 0
	case 0xb: // MI
		return (cpu.regs.SR & srNegative) != 0
	case 0xc: // GE
		return ((cpu.regs.SR & srNegative) >> 3) == ((cpu.regs.SR & srOverflow) >> 1)
	case 0xd: // LT
		return ((cpu.regs.SR & srNegative) >> 3) != ((cpu.regs.SR & srOverflow) >> 1)
	case 0xe: // GT
		return (cpu.regs.SR&srZero) == 0 && ((cpu.regs.SR&srNegative)>>3) == ((cpu.regs.SR&srOverflow)>>1)
	case 0xf: // LE
		return (cpu.regs.SR&srZero) != 0 || ((cpu.regs.SR&srNegative)>>3) != ((cpu.regs.SR&srOverflow)>>1)
	}

	return false
}

func scc(cpu *CPU) error {
	cond := (cpu.regs.IR >> 8) & 0xf

	dst, err := cpu.resolveSrcEA(Byte)
	if err != nil {
		return err
	}
	if err := cpu.readBeforeWrite(dst); err != nil {
		return err
	}

	if cond == 0 || conditionTrue(cpu, cond) { // ST skips the call
		if (cpu.regs.IR>>3)&0x7 == 0 {
			cpu.addCycles(2) // Scc Dn, condition true: 6
		}
		return dst.write(0xff)
	}

	return dst.write(0x00)
}

func sccCycleCalculator() cycleCalculator {
	return func(opcode uint16) uint32 {
		mode, reg := eaFields(opcode)
		if mode == 0 {
			return 4 // condition false; scc adds 2 when it is true
		}
		return 8 + eaAccessCycles(mode, reg, Byte)
	}
}

// Jump and link-related instructions.
func registerJumpLink(b *tableBuilder) {

	b.add(jmp, 0x4ec0, 0xffc0, eaMaskControl, jmpCycleCalculator())
	b.add(linkInstruction, 0x4e50, 0xfff8, 0, constantCycles(16))
	b.add(unlkInstruction, 0x4e58, 0xfff8, 0, constantCycles(12))
	registerMoveUsp(b)
	b.add(chkInstruction, 0x4180, 0xf1c0, eaMaskData, chkCycleCalculator())
}

func jmp(cpu *CPU) error {
	target, err := cpu.resolveSrcEA(Long)
	if err != nil {
		return err
	}

	return cpu.jumpTo(target.computedAddress())
}

// jmpCycleCalculator times JMP (table 8-10).
func jmpCycleCalculator() cycleCalculator {
	return func(opcode uint16) uint32 {
		return jmpCycles(eaFields(opcode))
	}
}

func registerMoveUsp(b *tableBuilder) {
	b.add(moveToUsp, 0x4e60, 0xfff8, 0, constantCycles(4))
	b.add(moveFromUsp, 0x4e68, 0xfff8, 0, constantCycles(4))
}

func moveToUsp(cpu *CPU) error {
	if ok, err := cpu.requireSupervisor(); err != nil || !ok {
		return err
	}
	reg := cpu.regs.IR & 0x7
	cpu.regs.USP = cpu.regs.A[reg]
	return nil
}

func moveFromUsp(cpu *CPU) error {
	if ok, err := cpu.requireSupervisor(); err != nil || !ok {
		return err
	}
	reg := cpu.regs.IR & 0x7
	cpu.regs.A[reg] = cpu.regs.USP
	return nil
}

func linkInstruction(cpu *CPU) error {
	reg := cpu.regs.IR & 0x7
	displacement, err := cpu.popPc(Word)
	if err != nil {
		return err
	}

	// LINK A7 pushes A7 as decremented for the push.
	value := cpu.regs.A[reg]
	if reg == 7 {
		value -= 4
	}
	if err := cpu.push(Long, value); err != nil {
		return err
	}

	cpu.regs.A[reg] = cpu.regs.A[7]
	cpu.regs.A[7] = uint32(int32(cpu.regs.A[7]) + int32(int16(displacement)))
	return nil
}

func unlkInstruction(cpu *CPU) error {
	reg := cpu.regs.IR & 0x7
	cpu.regs.A[7] = cpu.regs.A[reg]
	value, err := cpu.pop(Long)
	if err != nil {
		return err
	}
	cpu.regs.A[reg] = value
	return nil
}

func chkInstruction(cpu *CPU) error {
	src, err := cpu.resolveSrcEA(Word)
	if err != nil {
		return err
	}
	bound, err := src.read()
	if err != nil {
		return err
	}

	reg := dx(cpu)
	value := int32(int16(*reg))
	upper := int32(int16(bound))

	// The manual leaves Z, V and C undefined. The MC68000 sets Z from Dn,
	// clears V and C, and changes N only when it traps: set below zero,
	// clear above the bound.
	flags := uint16(0)
	if value == 0 {
		flags |= srZero
	}
	switch {
	case value < 0:
		flags |= srNegative
	case value > upper:
	default:
		flags |= cpu.regs.SR & srNegative
	}
	replaceStatusFlags(cpu, statusMaskNZVC, flags)
	if value > upper {
		// The MC68000 tests the bound first, and traps 2 cycles sooner
		// for it than for a negative Dn.
		return cpu.exceptionWithCycles(6, chkExceptionCycles(cpu.regs.IR)-2)
	}
	if value < 0 {
		return cpu.exceptionWithCycles(6, chkExceptionCycles(cpu.regs.IR))
	}
	return nil
}

func chkCycleCalculator() cycleCalculator {
	return func(opcode uint16) uint32 {
		mode, reg := eaFields(opcode)
		return 10 + eaAccessCycles(mode, reg, Word)
	}
}

func chkExceptionCycles(opcode uint16) uint32 {
	mode, reg := eaFields(opcode)
	return exceptionCyclesCHK + eaAccessCycles(mode, reg, Word)
}

// Subroutine control flow: JSR/RTS
func registerSubroutine(b *tableBuilder) {

	b.add(jsr, 0x4e80, 0xffc0, eaMaskControl, jsrCycleCalculator())
	b.add(rts, 0x4e75, 0xffff, 0, constantCycles(16))
}

func jsr(cpu *CPU) error {
	target, err := cpu.resolveSrcEA(Long)
	if err != nil {
		return err
	}

	if cpu.prefetch && target.computedAddress()&1 != 0 {
		return cpu.jumpFault(target.computedAddress()) // before the push
	}
	if err := cpu.push(Long, cpu.regs.PC); err != nil {
		return err
	}
	return cpu.jumpTo(target.computedAddress())
}

func rts(cpu *CPU) error {
	addr, err := cpu.pop(Long)
	if err != nil {
		return err
	}
	return cpu.jumpTo(addr)
}

// jsrCycleCalculator times JSR (table 8-10): JMP plus the return address push.
func jsrCycleCalculator() cycleCalculator {
	return func(opcode uint16) uint32 {
		return jmpCycles(eaFields(opcode)) + 8
	}
}
