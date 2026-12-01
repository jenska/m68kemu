package m68kemu

import "math/bits"

func registerSystem(b *tableBuilder) {

	b.add(swapInstruction, 0x4840, 0xfff8, 0, constantCycles(4))
	b.add(extInstruction, 0x4880, 0xfff8, 0, constantCycles(4))
	b.add(extInstruction, 0x48c0, 0xfff8, 0, constantCycles(4))
	b.add(tasInstruction, 0x4ac0, 0xffc0, eaMaskDataRegister|eaMaskIndirect|eaMaskPostIncrement|
		eaMaskPreDecrement|eaMaskDisplacement|eaMaskIndex|eaMaskAbsoluteShort|eaMaskAbsoluteLong, tasCycleCalculator())

	registerExgInstruction(b, 0xc140, constantCycles(6))
	registerExgInstruction(b, 0xc148, constantCycles(6))
	registerExgInstruction(b, 0xc188, constantCycles(8))

	b.add(illegalInstruction, 0x4afc, 0xffff, 0, constantCycles(4))
	b.add(nop, 0x4e71, 0xffff, 0, constantCycles(4))

	b.add(trapv, 0x4e76, 0xffff, 0, constantCycles(4))
	// RESET takes 132 cycles; resetInstruction adds the 128 of the reset pulse
	// once the privilege check passed, so a privilege violation costs 34.
	b.add(resetInstruction, 0x4e70, 0xffff, 0, constantCycles(4))
	b.add(stop, 0x4e72, 0xffff, 0, constantCycles(4))
	if b.model == M68000 {
		b.add(movec68000, 0x4e7a, 0xffff, 0, constantCycles(4))
		b.add(movec68000, 0x4e7b, 0xffff, 0, constantCycles(4))
	}

	b.add(oriToCcr, 0x003c, 0xffff, 0, constantCycles(20))
	b.add(oriToSr, 0x007c, 0xffff, 0, constantCycles(20))
	b.add(andiToCcr, 0x023c, 0xffff, 0, constantCycles(20))
	b.add(andiToSr, 0x027c, 0xffff, 0, constantCycles(20))
	b.add(eoriToCcr, 0x0a3c, 0xffff, 0, constantCycles(20))
	b.add(eoriToSr, 0x0a7c, 0xffff, 0, constantCycles(20))

	const controlSourceMask = eaMaskDataRegister | eaMaskIndirect | eaMaskPostIncrement |
		eaMaskPreDecrement | eaMaskDisplacement | eaMaskIndex |
		eaMaskAbsoluteShort | eaMaskAbsoluteLong | eaMaskImmediate |
		eaMaskPCDisplacement | eaMaskPCIndex
	const controlDestinationMask = eaMaskDataRegister | eaMaskIndirect | eaMaskPostIncrement |
		eaMaskPreDecrement | eaMaskDisplacement | eaMaskIndex |
		eaMaskAbsoluteShort | eaMaskAbsoluteLong

	moveFromSrHandler := moveFromSr
	if b.model >= M68010 {
		moveFromSrHandler = moveFromSrPrivileged
	}
	b.add(moveFromSrHandler, 0x40c0, 0xffc0, controlDestinationMask, moveFromSrCycleCalculator())
	b.add(moveToCcr, 0x44c0, 0xffc0, controlSourceMask, moveControlCycleCalculator(Word))
	b.add(moveToSr, 0x46c0, 0xffc0, controlSourceMask, moveControlCycleCalculator(Word))

	rteHandler := rte
	if b.model >= M68010 {
		rteHandler = rteFormatted
	}
	b.add(rteHandler, 0x4e73, 0xffff, 0, constantCycles(20))
	b.add(rtr, 0x4e77, 0xffff, 0, constantCycles(20))
}

// MOVEC is not implemented on a plain 68000. The opcode traps immediately as
// ILLEGAL before consuming the extension word that names the control register.
func movec68000(cpu *CPU) error {
	return cpu.exceptionWithCycles(XIllegal, exceptionCyclesIllegal)
}

func trapv(cpu *CPU) error {
	if cpu.regs.SR&srOverflow == 0 {
		return nil
	}

	return cpu.exceptionWithCycles(7, exceptionCyclesTrapV)
}

func resetInstruction(cpu *CPU) error {
	if ok, err := cpu.requireSupervisor(); err != nil || !ok {
		return err
	}

	cpu.addCycles(128)
	cpu.bus.Reset()
	cpu.interrupts.reset()
	return nil
}

func stop(cpu *CPU) error {
	if ok, err := cpu.requireSupervisor(); err != nil || !ok {
		return err
	}

	newSR, err := cpu.popPc(Word)
	if err != nil {
		return err
	}
	cpu.setSR(uint16(newSR))
	cpu.flowChanged = true
	cpu.stopped = true
	return nil
}

// singleOperandCycleCalculator times CLR/NEG/NEGX/NOT (table 8-6).
func singleOperandCycleCalculator() cycleCalculator {
	return func(opcode uint16) uint32 {
		mode, reg := eaFields(opcode)
		return readModifyWriteCycles(mode, reg, operandSizeFromOpcode(opcode), 4, 6)
	}
}

// tstCycleCalculator times TST (table 8-6).
func tstCycleCalculator() cycleCalculator {
	return func(opcode uint16) uint32 {
		mode, reg := eaFields(opcode)
		return 4 + eaAccessCycles(mode, reg, operandSizeFromOpcode(opcode))
	}
}

// tasCycleCalculator times TAS (table 8-12): the memory form runs an
// indivisible read-modify-write bus cycle.
func tasCycleCalculator() cycleCalculator {
	return func(opcode uint16) uint32 {
		mode, reg := eaFields(opcode)
		if mode == 0 {
			return 4
		}
		return 14 + eaAccessCycles(mode, reg, Byte)
	}
}

func logicalCcrOp(cpu *CPU, op func(uint16, uint16) uint16) error {
	imm, err := cpu.popPc(Word)
	if err != nil {
		return err
	}
	current := cpu.regs.SR
	newCcr := op(current&0xff, uint16(imm)) & 0xff
	cpu.setSR((current & 0xff00) | newCcr)
	return nil
}

func logicalSrOp(cpu *CPU, op func(uint16, uint16) uint16) error {
	if ok, err := cpu.requireSupervisor(); err != nil || !ok {
		return err
	}
	imm, err := cpu.popPc(Word)
	if err != nil {
		return err
	}
	cpu.setSR(op(cpu.regs.SR, uint16(imm)))
	cpu.flowChanged = true
	return nil
}

func oriToCcr(cpu *CPU) error  { return logicalCcrOp(cpu, func(a, b uint16) uint16 { return a | b }) }
func oriToSr(cpu *CPU) error   { return logicalSrOp(cpu, func(a, b uint16) uint16 { return a | b }) }
func andiToCcr(cpu *CPU) error { return logicalCcrOp(cpu, func(a, b uint16) uint16 { return a & b }) }
func andiToSr(cpu *CPU) error  { return logicalSrOp(cpu, func(a, b uint16) uint16 { return a & b }) }
func eoriToCcr(cpu *CPU) error { return logicalCcrOp(cpu, func(a, b uint16) uint16 { return a ^ b }) }
func eoriToSr(cpu *CPU) error  { return logicalSrOp(cpu, func(a, b uint16) uint16 { return a ^ b }) }

// moveFromSrCycleCalculator times MOVE SR,<ea> (table 8-12).
func moveFromSrCycleCalculator() cycleCalculator {
	return func(opcode uint16) uint32 {
		mode, reg := eaFields(opcode)
		return readModifyWriteCycles(mode, reg, Word, 6, 6)
	}
}

// moveControlCycleCalculator times MOVE <ea>,SR and MOVE <ea>,CCR (table 8-12).
func moveControlCycleCalculator(size Size) cycleCalculator {
	return func(opcode uint16) uint32 {
		mode, reg := eaFields(opcode)
		return 12 + eaAccessCycles(mode, reg, size)
	}
}

func moveFromSr(cpu *CPU) error {
	dst, err := cpu.resolveSrcEA2(Word)
	if err != nil {
		return err
	}
	return dst.write(uint32(cpu.regs.SR))
}

// moveToCcr is a word operation: it reads a full word and keeps the low byte,
// so a memory source such as (A7)+ supplies the CCR from the word's low half.
func moveToCcr(cpu *CPU) error {
	src, err := cpu.resolveSrcEA(Word)
	if err != nil {
		return err
	}
	value, err := src.read()
	if err != nil {
		return err
	}
	current := cpu.regs.SR & 0xff00
	cpu.setSR(current | uint16(value&0xff))
	return nil
}

func moveToSr(cpu *CPU) error {
	if ok, err := cpu.requireSupervisor(); err != nil || !ok {
		return err
	}
	src, err := cpu.resolveSrcEA(Word)
	if err != nil {
		return err
	}
	value, err := src.read()
	if err != nil {
		return err
	}
	cpu.setSR(uint16(value))
	cpu.flowChanged = true
	return nil
}

func rte(cpu *CPU) error {
	if ok, err := cpu.requireSupervisor(); err != nil || !ok {
		return err
	}
	// On a 68000, RTE restores the standard SR+PC exception frame.
	// Bus/address error handlers must first discard or rewrite the extra
	// group-0 fault information before executing RTE.
	newSR, err := cpu.pop(Word)
	if err != nil {
		return err
	}
	pc, err := cpu.pop(Long)
	if err != nil {
		return err
	}
	cpu.setSR(uint16(newSR))
	cpu.regs.PC = pc
	cpu.flowChanged = true
	return nil
}

func rtr(cpu *CPU) error {
	ccr, err := cpu.pop(Word)
	if err != nil {
		return err
	}
	pc, err := cpu.pop(Long)
	if err != nil {
		return err
	}
	preserved := cpu.regs.SR & 0xff00
	cpu.setSR(preserved | uint16(ccr&0xff))
	cpu.regs.PC = pc
	cpu.flowChanged = true
	return nil
}

// nop implements the 68000 NOP instruction (opcode 0x4E71).
// It performs no operation and leaves all condition codes unchanged.
func nop(cpu *CPU) error {
	return nil
}

func swapInstruction(cpu *CPU) error {
	reg := dy(cpu)
	result := bits.RotateLeft32(*reg, 16)
	*reg = result

	updateNZClearVC(cpu, result, Long)
	return nil
}

func extInstruction(cpu *CPU) error {
	// EXT.W extends a byte to a word, EXT.L (bit 6 set) a word to a long.
	dst := dy(cpu)
	size, result := Word, uint32(int16(int8(*dst)))
	if cpu.regs.IR&0x0040 != 0 {
		size, result = Long, uint32(int32(int16(*dst)))
	}

	mask := size.mask()
	*dst = (*dst & ^mask) | (result & mask)

	updateNZClearVC(cpu, result, size)
	return nil
}

func exgInstruction(cpu *CPU) error {
	// Rx is in bits 11-9, Ry in bits 2-0; opmode $08 and $09 exchange two
	// data or two address registers, $11 Dx with Ay.
	rx, ry := x(cpu.regs.IR), y(cpu.regs.IR)
	switch cpu.regs.IR & 0x01f8 {
	case 0x0140:
		cpu.regs.D[rx], cpu.regs.D[ry] = cpu.regs.D[ry], cpu.regs.D[rx]
	case 0x0148:
		cpu.regs.A[rx], cpu.regs.A[ry] = cpu.regs.A[ry], cpu.regs.A[rx]
	case 0x0188:
		cpu.regs.D[rx], cpu.regs.A[ry] = cpu.regs.A[ry], cpu.regs.D[rx]
	}
	return nil
}

func tasInstruction(cpu *CPU) error {
	dst, err := cpu.resolveSrcEA(Byte)
	if err != nil {
		return err
	}

	value, err := dst.read()
	if err != nil {
		return err
	}

	updateNZClearVC(cpu, value, Byte)

	return dst.write(value | 0x80)
}

func registerExgInstruction(b *tableBuilder, match uint16, calc cycleCalculator) {
	for rx := range uint16(8) {
		for ry := range uint16(8) {
			opcode := match | (ry << 9) | rx
			b.set.handlers[opcode] = exgInstruction
			if calc != nil {
				b.set.cycles[opcode] = calc(opcode)
			}
		}
	}
}

func illegalInstruction(cpu *CPU) error {
	return cpu.exceptionWithCycles(XIllegal, exceptionCyclesIllegal)
}

func registerTrap(b *tableBuilder) {
	b.add(trap, 0x4e40, 0xfff0, 0, constantCycles(34))
}

// trap handles TRAP #n instructions by stacking the exception frame and
// loading the handler address from the vector table.
func trap(cpu *CPU) error {
	return cpu.trapException(XTrap + uint32(cpu.regs.IR&0x000f))
}
