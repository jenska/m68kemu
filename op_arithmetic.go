package m68kemu

func registerArithmetic(b *tableBuilder) {
	for _, base := range []uint16{0xd000, 0x9000} { // ADD, SUB
		for opmode := range uint16(3) { // <ea>,Dn; An only for word and long
			mask := eaMaskData
			if opmode != 0 {
				mask |= eaMaskAddressRegister
			}
			b.add(addSub, base|opmode<<6, 0xf1c0, mask, addCycleCalculator(opmode, false))
		}
		// Dn,<ea> needs a memory operand: the register forms are ADDX, SUBX.
		for opmode := uint16(4); opmode <= 6; opmode++ {
			b.add(addSub, base|opmode<<6, 0xf1c0, eaMaskMemoryAlterable, addCycleCalculator(opmode, true))
		}
	}

	for opmode := uint16(3); opmode <= 7; opmode += 4 { // 3=word, 7=long
		match := uint16(0xd000) | (opmode << 6)
		b.add(adda, match, 0xf1c0, eaMaskAll, addaSubaCycleCalculator())

		match = uint16(0x9000) | (opmode << 6)
		b.add(suba, match, 0xf1c0, eaMaskAll, addaSubaCycleCalculator())
	}

	for size := range uint16(3) {
		mask := eaMaskAlterable
		if size == 0 { // no byte operations on An
			mask &^= eaMaskAddressRegister
		}
		b.add(addq, 0x5000|(size<<6), 0xf1c0, mask, addqSubqCycleCalculator())
		b.add(subq, 0x5100|(size<<6), 0xf1c0, mask, addqSubqCycleCalculator())
	}

	// The table holds the source EA time; the handlers add the operand-dependent
	// execution time.
	b.add(divu, 0x80c0, 0xf1c0, eaMaskData, wordSourceCycleCalculator())
	b.add(divs, 0x81c0, 0xf1c0, eaMaskData, wordSourceCycleCalculator())
	b.add(mulu, 0xc0c0, 0xf1c0, eaMaskData, wordSourceCycleCalculator())
	b.add(muls, 0xc1c0, 0xf1c0, eaMaskData, wordSourceCycleCalculator())

	for size := range uint16(3) {
		b.add(addi, uint16(0x0600)|(size<<6), 0xffc0, eaMaskDataAlterable, arithmeticImmediateCycleCalculator())
		b.add(subi, uint16(0x0400)|(size<<6), 0xffc0, eaMaskDataAlterable, arithmeticImmediateCycleCalculator())
	}

	for size := range uint16(3) {
		match := uint16(0x4400) | (size << 6)
		b.add(negInstruction, match, 0xffc0, eaMaskDataAlterable, singleOperandCycleCalculator())
	}
}

// flagOperation computes dst op src at size and returns the result and its
// condition codes.
type flagOperation func(src, dst uint32, size Size) (uint32, uint16)

// addSub is ADD (line $D) or SUB (line 9), <ea>,Dn (opmode 0-2) or
// Dn,<ea> (opmode 4-6).
func addSub(cpu *CPU) error {
	opmode := (cpu.regs.IR >> 6) & 0x7
	size := operandSizeFromOpmode(opmode)

	operand, err := cpu.resolveSrcEA(size)
	if err != nil {
		return err
	}
	value, err := operand.read()
	if err != nil {
		return err
	}

	dn := dx(cpu)
	src, dst := value, *dn&size.mask()
	if opmode >= 4 {
		src, dst = dst, src
	}
	var result uint32
	var flags uint16
	if cpu.regs.IR&0x4000 != 0 {
		result, flags = addWithFlags(src, dst, size)
	} else {
		result, flags = subWithFlags(src, dst, size)
	}

	if opmode >= 4 {
		if err := operand.write(result); err != nil {
			return err
		}
	} else {
		*dn = (*dn & ^size.mask()) | result
	}
	replaceStatusFlags(cpu, statusMaskNZVCX, flags)
	return nil
}

// addq and subq stay separate: they run in nearly every loop, and a merged
// handler measurably slows them down. An address register destination takes
// the whole register and leaves the condition codes alone.
func addq(cpu *CPU) error {
	size := operandSizeFromOpcode(cpu.regs.IR)
	quick := quickData(cpu.regs.IR)

	if (cpu.regs.IR>>3)&0x7 == 1 { // address register direct
		cpu.regs.A[cpu.regs.IR&0x7] += quick
		return nil
	}

	dst, err := cpu.resolveSrcEA(size)
	if err != nil {
		return err
	}
	dstVal, err := dst.read()
	if err != nil {
		return err
	}

	result, flags := addWithFlags(quick, dstVal, size)
	if err := dst.write(result); err != nil {
		return err
	}
	replaceStatusFlags(cpu, statusMaskNZVCX, flags)
	return nil
}

func subq(cpu *CPU) error {
	size := operandSizeFromOpcode(cpu.regs.IR)
	quick := quickData(cpu.regs.IR)

	if (cpu.regs.IR>>3)&0x7 == 1 { // address register direct
		cpu.regs.A[cpu.regs.IR&0x7] -= quick
		return nil
	}

	dst, err := cpu.resolveSrcEA(size)
	if err != nil {
		return err
	}
	dstVal, err := dst.read()
	if err != nil {
		return err
	}

	result, flags := subWithFlags(quick, dstVal, size)
	if err := dst.write(result); err != nil {
		return err
	}
	replaceStatusFlags(cpu, statusMaskNZVCX, flags)
	return nil
}

// quickData returns the 1-8 of ADDQ and SUBQ, from bits 11-9 (0 means 8).
func quickData(ir uint16) uint32 {
	if q := uint32((ir >> 9) & 0x7); q != 0 {
		return q
	}
	return 8
}

func addi(cpu *CPU) error {
	return arithmeticImmediate(cpu, addWithFlags)
}

func subi(cpu *CPU) error {
	return arithmeticImmediate(cpu, subWithFlags)
}

func arithmeticImmediate(cpu *CPU, op flagOperation) error {
	size := operandSizeFromOpcode(cpu.regs.IR)

	srcVal, err := cpu.popImmediate(size)
	if err != nil {
		return err
	}

	dst, err := cpu.resolveSrcEA(size)
	if err != nil {
		return err
	}
	dstVal, err := dst.read()
	if err != nil {
		return err
	}

	result, flags := op(srcVal, dstVal, size)
	if err := dst.write(result); err != nil {
		return err
	}
	replaceStatusFlags(cpu, statusMaskNZVCX, flags)
	return nil
}

func addWithFlags(src, dst uint32, size Size) (uint32, uint16) {
	mask := size.mask()
	sign := size.signBit()
	src &= mask
	dst &= mask
	res := (src + dst) & mask

	var sr uint16
	if res == 0 {
		sr |= srZero
	}
	if res&sign != 0 {
		sr |= srNegative
	}
	if ((^(dst ^ src)) & (res ^ dst) & sign) != 0 {
		sr |= srOverflow
	}
	if (((src & dst) | ((src | dst) & ^res)) & sign) != 0 {
		sr |= srCarry | srExtend
	}
	return res, sr
}

func subWithFlags(src, dst uint32, size Size) (uint32, uint16) {
	mask := size.mask()
	sign := size.signBit()
	src &= mask
	dst &= mask
	res := (dst - src) & mask

	var sr uint16
	if res == 0 {
		sr |= srZero
	}
	if res&sign != 0 {
		sr |= srNegative
	}
	if ((dst ^ src) & (dst ^ res) & sign) != 0 {
		sr |= srOverflow
	}
	if src > dst {
		sr |= srCarry | srExtend
	}
	return res, sr
}

func divExceptionCycles(opcode uint16) uint32 {
	mode, reg := eaFields(opcode)
	return exceptionCyclesDivByZero + eaAccessCycles(mode, reg, Word)
}

// addCycleCalculator times ADD/SUB <ea>,Dn and Dn,<ea> (table 8-4).
func addCycleCalculator(opmode uint16, toEA bool) cycleCalculator {
	return func(opcode uint16) uint32 {
		mode, reg := eaFields(opcode)
		size := operandSizeFromOpmode(opmode)
		if toEA {
			return readModifyWriteCycles(mode, reg, size, 4, 8)
		}
		return dataToRegisterCycles(mode, reg, size)
	}
}

// cmpCycleCalculator times CMP <ea>,Dn (table 8-4): no write-back, so a long
// compare costs only 2 more than a word one.
func cmpCycleCalculator(opmode uint16) cycleCalculator {
	return func(opcode uint16) uint32 {
		mode, reg := eaFields(opcode)
		size := operandSizeFromOpmode(opmode)
		if size == Long {
			return 6 + eaAccessCycles(mode, reg, size)
		}
		return 4 + eaAccessCycles(mode, reg, size)
	}
}

// wordSourceCycleCalculator charges only the time of a word source operand,
// for instructions whose execution time the handler adds.
func wordSourceCycleCalculator() cycleCalculator {
	return func(opcode uint16) uint32 {
		mode, reg := eaFields(opcode)
		return eaAccessCycles(mode, reg, Word)
	}
}

// addqSubqCycleCalculator times ADDQ/SUBQ (table 8-5).
func addqSubqCycleCalculator() cycleCalculator {
	return func(opcode uint16) uint32 {
		mode, reg := eaFields(opcode)
		if mode == 1 {
			return 8 // An, word or long
		}
		return readModifyWriteCycles(mode, reg, operandSizeFromOpcode(opcode), 4, 8)
	}
}

// arithmeticImmediateCycleCalculator times ADDI/SUBI (table 8-5).
func arithmeticImmediateCycleCalculator() cycleCalculator {
	return func(opcode uint16) uint32 {
		mode, reg := eaFields(opcode)
		return immediateCycles(mode, reg, operandSizeFromOpcode(opcode))
	}
}

func divu(cpu *CPU) error {
	src, err := cpu.resolveSrcEA(Word)
	if err != nil {
		return err
	}
	divisor, err := src.read()
	if err != nil {
		return err
	}
	if divisor == 0 {
		return divideByZero(cpu)
	}

	dividend := *dx(cpu)
	cpu.addCycles(divuCycles(dividend, uint16(divisor)))
	quotient := dividend / divisor
	if quotient > 0xffff {
		divideOverflow(cpu)
		return nil
	}
	remainder := dividend % divisor
	*dx(cpu) = remainder<<16 | quotient
	updateNZClearVC(cpu, quotient, Word)
	return nil
}

func divs(cpu *CPU) error {
	src, err := cpu.resolveSrcEA(Word)
	if err != nil {
		return err
	}
	divisorRaw, err := src.read()
	if err != nil {
		return err
	}
	divisor := int32(int16(divisorRaw))
	if divisor == 0 {
		return divideByZero(cpu)
	}

	dividend := int32(*dx(cpu))
	cpu.addCycles(divsCycles(dividend, int16(divisor)))
	quotient := dividend / divisor
	if quotient > 0x7fff || quotient < -0x8000 {
		divideOverflow(cpu)
		return nil
	}
	remainder := dividend % divisor
	*dx(cpu) = uint32(uint16(remainder))<<16 | uint32(uint16(quotient))
	updateNZClearVC(cpu, uint32(quotient), Word)
	return nil
}

// divideOverflow sets the flags of a DIVU or DIVS whose quotient does not
// fit in a word: V set, C clear, and N and Z unchanged on the MC68000.
func divideOverflow(cpu *CPU) {
	cpu.regs.SR = cpu.regs.SR&^srCarry | srOverflow
}

// divideByZero takes the divide-by-zero exception of DIVU or DIVS. The
// manual leaves N, Z and V undefined; the MC68000 clears them, and C.
func divideByZero(cpu *CPU) error {
	replaceStatusFlags(cpu, statusMaskNZVC, 0)
	return cpu.exceptionWithCycles(XDivByZero, divExceptionCycles(cpu.regs.IR))
}

func mulu(cpu *CPU) error {
	src, err := cpu.resolveSrcEA(Word)
	if err != nil {
		return err
	}
	op, err := src.read()
	if err != nil {
		return err
	}

	cpu.addCycles(muluCycles(uint16(op)))
	result := uint32(uint16(op)) * uint32(uint16(*dx(cpu)))
	*dx(cpu) = result
	updateNZClearVC(cpu, result, Long)
	return nil
}

func muls(cpu *CPU) error {
	src, err := cpu.resolveSrcEA(Word)
	if err != nil {
		return err
	}
	opRaw, err := src.read()
	if err != nil {
		return err
	}

	cpu.addCycles(mulsCycles(uint16(opRaw)))
	result := int32(int16(opRaw)) * int32(int16(*dx(cpu)))
	*dx(cpu) = uint32(result)
	updateNZClearVC(cpu, uint32(result), Long)
	return nil
}

func adda(cpu *CPU) error { return addaSuba(cpu, false) }
func suba(cpu *CPU) error { return addaSuba(cpu, true) }

// addaSuba adds the sign-extended source to An, or subtracts it.
func addaSuba(cpu *CPU, subtract bool) error {
	size := cmpaOperandSize(cpu.regs.IR)

	src, err := cpu.resolveSrcEA(size)
	if err != nil {
		return err
	}
	value, err := src.read()
	if err != nil {
		return err
	}

	if size == Word {
		value = uint32(int32(int16(value)))
	}
	if subtract {
		*ax(cpu) -= value
	} else {
		*ax(cpu) += value
	}
	return nil
}

// addaSubaCycleCalculator times ADDA/SUBA (table 8-4).
func addaSubaCycleCalculator() cycleCalculator {
	return func(opcode uint16) uint32 {
		mode, reg := eaFields(opcode)
		size := cmpaOperandSize(opcode) // ADDA/SUBA encode the size like CMPA
		if size == Long && !isRegisterOrImmediate(mode, reg) {
			return 6 + eaAccessCycles(mode, reg, size)
		}
		return 8 + eaAccessCycles(mode, reg, size)
	}
}

func negInstruction(cpu *CPU) error {
	size := operandSizeFromOpcode(cpu.regs.IR)

	dst, err := cpu.resolveSrcEA(size)
	if err != nil {
		return err
	}
	value, err := dst.read()
	if err != nil {
		return err
	}

	result, flags := subWithFlags(value, 0, size)
	if err := dst.write(result); err != nil {
		return err
	}

	replaceStatusFlags(cpu, statusMaskNZVCX, flags)
	return nil
}

func registerCompare(b *tableBuilder) {

	for opmode := uint16(0); opmode <= 2; opmode++ {
		match := uint16(0xb000) | (opmode << 6)
		mask := eaMaskAll
		if opmode == 0 { // no byte operations on An
			mask &^= eaMaskAddressRegister
		}
		b.add(cmpInstruction, match, 0xf1c0, mask, cmpCycleCalculator(opmode))
	}
	for _, opmode := range []uint16{3, 7} {
		match := uint16(0xb000) | (opmode << 6)
		b.add(cmpa, match, 0xf1c0, eaMaskAll, cmpaCycleCalculator())
	}

	for size := range uint16(3) {
		match := uint16(0x0c00) | (size << 6)
		b.add(cmpi, match, 0xffc0, eaMaskDataAlterable, cmpiCycleCalculator())
	}

	for size := range uint16(3) {
		match := uint16(0xb108) | (size << 6)
		b.add(cmpm, match, 0xf1f8, 0, cmpmCycleCalculator())
	}
}

func cmpInstruction(cpu *CPU) error {
	size := operandSizeFromOpcode(cpu.regs.IR)

	src, err := cpu.resolveSrcEA(size)
	if err != nil {
		return err
	}
	srcVal, err := src.read()
	if err != nil {
		return err
	}

	dst := dx(cpu)
	_, flags := subWithFlags(srcVal, *dst&size.mask(), size)
	replaceStatusFlags(cpu, statusMaskNZVC, flags)
	return nil
}

func cmpa(cpu *CPU) error {
	size := cmpaOperandSize(cpu.regs.IR)

	src, err := cpu.resolveSrcEA(size)
	if err != nil {
		return err
	}
	srcVal, err := src.read()
	if err != nil {
		return err
	}
	if size == Word {
		srcVal = uint32(int32(int16(srcVal)))
	}

	dst := *ax(cpu)
	_, flags := subWithFlags(srcVal, dst, Long)
	replaceStatusFlags(cpu, statusMaskNZVC, flags)
	return nil
}

func cmpi(cpu *CPU) error {
	size := operandSizeFromOpcode(cpu.regs.IR)

	srcVal, err := cpu.popImmediate(size)
	if err != nil {
		return err
	}

	dst, err := cpu.resolveSrcEA(size)
	if err != nil {
		return err
	}
	dstVal, err := dst.read()
	if err != nil {
		return err
	}

	_, flags := subWithFlags(srcVal, dstVal, size)
	replaceStatusFlags(cpu, statusMaskNZVC, flags)
	return nil
}

func cmpm(cpu *CPU) error {
	size := operandSizeFromOpcode(cpu.regs.IR)
	srcReg := cpu.regs.IR & 0x7
	dstReg := (cpu.regs.IR >> 9) & 0x7

	// The MC68000 increments each register also when its read takes an
	// address error.
	srcAddr := cpu.regs.A[srcReg]
	srcVal, err := cpu.read(size, srcAddr)
	if err != nil {
		if cpu.prefetch && isAddressError(err) {
			cpu.regs.A[srcReg] += addressRegisterStep(srcReg, size)
		}
		return err
	}
	cpu.regs.A[srcReg] += addressRegisterStep(srcReg, size)
	dstAddr := cpu.regs.A[dstReg]
	dstVal, err := cpu.read(size, dstAddr)
	if err != nil {
		if cpu.prefetch && isAddressError(err) {
			cpu.regs.A[dstReg] += addressRegisterStep(dstReg, size)
		}
		cpu.faultBefore += 4 * operandWords(0x0010, size) // the source read
		return err
	}
	cpu.regs.A[dstReg] += addressRegisterStep(dstReg, size)

	_, flags := subWithFlags(srcVal, dstVal, size)
	replaceStatusFlags(cpu, statusMaskNZVC, flags)
	return nil
}

// cmpiCycleCalculator times CMPI (table 8-5).
func cmpiCycleCalculator() cycleCalculator {
	return func(opcode uint16) uint32 {
		mode, reg := eaFields(opcode)
		size := operandSizeFromOpcode(opcode)
		switch {
		case mode == 0 && size == Long:
			return 14
		case mode == 0:
			return 8
		case size == Long:
			return 12 + eaAccessCycles(mode, reg, size)
		default:
			return 8 + eaAccessCycles(mode, reg, size)
		}
	}
}

func cmpmCycleCalculator() cycleCalculator {
	return func(opcode uint16) uint32 {
		switch operandSizeFromOpcode(opcode) {
		case Byte, Word:
			return 12
		case Long:
			return 20
		default:
			return 0
		}
	}
}

func cmpaOperandSize(opcode uint16) Size {
	if (opcode>>6)&0x7 == 7 {
		return Long
	}
	return Word
}

// cmpaCycleCalculator times CMPA (table 8-4).
func cmpaCycleCalculator() cycleCalculator {
	return func(opcode uint16) uint32 {
		mode, reg := eaFields(opcode)
		return 6 + eaAccessCycles(mode, reg, cmpaOperandSize(opcode))
	}
}

func registerAddxSubxNegx(b *tableBuilder) {
	// ADDX and SUBX operate on either data registers or pre-decrement
	// memory operands depending on bit 3 of the opcode.
	registerExtendInstruction(b, addx, 0xd100, addxSubxCycleCalculator)
	registerExtendInstruction(b, subx, 0x9100, addxSubxCycleCalculator)

	for size := range uint16(3) {
		match := uint16(0x4000) | (size << 6)
		b.add(negx, match, 0xffc0, eaMaskDataRegister|eaMaskIndirect|
			eaMaskPostIncrement|eaMaskPreDecrement|eaMaskDisplacement|
			eaMaskIndex|eaMaskAbsoluteShort|eaMaskAbsoluteLong, singleOperandCycleCalculator())
	}
}

func addx(cpu *CPU) error { return addxSubx(cpu, addWithExtend) }
func subx(cpu *CPU) error { return addxSubx(cpu, subWithExtend) }

// addxSubx is ADDX or SUBX, Dy,Dx or -(Ay),-(Ax). Z is only ever cleared,
// so it stays set across a multi-precision chain whose parts are all zero.
func addxSubx(cpu *CPU, op func(src, dst uint32, size Size, extend bool) (uint32, uint16)) error {
	size := operandSizeFromOpcode(cpu.regs.IR)

	src, dst, err := extendOperands(cpu, size)
	if err != nil {
		return err
	}

	prevZero := cpu.regs.SR&srZero != 0
	result, flags := op(src.value, dst.value, size, cpu.regs.SR&srExtend != 0)

	if err := dst.write(result); err != nil {
		return err
	}

	flags = updateExtendZeroFlag(flags, size, result, prevZero)
	replaceStatusFlags(cpu, statusMaskNZVCX, flags)
	return nil
}

func negx(cpu *CPU) error {
	size := operandSizeFromOpcode(cpu.regs.IR)

	operand, err := cpu.resolveSrcEA(size)
	if err != nil {
		return err
	}
	value, err := operand.read()
	if err != nil {
		return err
	}

	prevZero := cpu.regs.SR&srZero != 0
	result, flags := subWithExtend(value, 0, size, cpu.regs.SR&srExtend != 0)

	if err := operand.write(result); err != nil {
		return err
	}

	flags = updateExtendZeroFlag(flags, size, result, prevZero)
	replaceStatusFlags(cpu, statusMaskNZVCX, flags)
	return nil
}

type extendOperand struct {
	value uint32
	write func(uint32) error
}

func extendOperands(cpu *CPU, size Size) (extendOperand, extendOperand, error) {
	if (cpu.regs.IR>>3)&0x1 == 0 {
		src := dy(cpu)
		dst := dx(cpu)
		return extendOperand{value: *src}, extendOperand{
			value: *dst,
			write: func(v uint32) error {
				mask := size.mask()
				*dst = (*dst & ^mask) | (v & mask)
				return nil
			},
		}, nil
	}

	// The source is decremented and read first, so -(An),-(An) reads two
	// operands one below the other.
	srcReg := y(cpu.regs.IR)
	dstReg := x(cpu.regs.IR)
	srcOrig := cpu.regs.A[srcReg]
	srcAddr := srcOrig - addressRegisterStep(srcReg, size)
	cpu.regs.A[srcReg] = srcAddr
	srcVal, err := cpu.read(size, srcAddr)
	if err != nil {
		cpu.unwindLowWordFirst(err, size, srcReg, srcOrig)
		cpu.faultBefore += 2 // the predecrement's internal time
		return extendOperand{}, extendOperand{}, err
	}
	dstOrig := cpu.regs.A[dstReg]
	dstAddr := dstOrig - addressRegisterStep(dstReg, size)
	cpu.regs.A[dstReg] = dstAddr
	dstVal, err := cpu.read(size, dstAddr)
	if err != nil {
		cpu.unwindLowWordFirst(err, size, dstReg, dstOrig)
		cpu.faultBefore += 2 + 4*operandWords(0x0010, size) // and the source read
		return extendOperand{}, extendOperand{}, err
	}

	return extendOperand{value: srcVal}, extendOperand{
		value: dstVal,
		write: func(v uint32) error { return cpu.writeOperand(size, dstAddr, v) },
	}, nil
}

func registerExtendInstruction(b *tableBuilder, op instruction, base uint16, calc cycleCalculator) {
	for size := range uint16(3) {
		b.add(op, base|size<<6, 0xf1f0, 0, calc)
	}
}

// addWithExtend is dst + src + X at size, the arithmetic of ADDX. It works
// in 64 bits, so the carry out of a long and a source of all ones plus X
// are not lost.
func addWithExtend(src, dst uint32, size Size, extend bool) (uint32, uint16) {
	mask, sign := size.mask(), size.signBit()
	src, dst = src&mask, dst&mask
	sum := uint64(dst) + uint64(src) + uint64(b2i(extend))
	res := uint32(sum) & mask

	var sr uint16
	if res == 0 {
		sr |= srZero
	}
	if res&sign != 0 {
		sr |= srNegative
	}
	if ^(src^dst)&(res^dst)&sign != 0 {
		sr |= srOverflow
	}
	if sum > uint64(mask) {
		sr |= srCarry | srExtend
	}
	return res, sr
}

// subWithExtend is dst - src - X at size, the arithmetic of SUBX and NEGX.
func subWithExtend(src, dst uint32, size Size, extend bool) (uint32, uint16) {
	mask, sign := size.mask(), size.signBit()
	src, dst = src&mask, dst&mask
	subtrahend := uint64(src) + uint64(b2i(extend))
	res := uint32(uint64(dst)-subtrahend) & mask

	var sr uint16
	if res == 0 {
		sr |= srZero
	}
	if res&sign != 0 {
		sr |= srNegative
	}
	if (src^dst)&(res^dst)&sign != 0 {
		sr |= srOverflow
	}
	if uint64(dst) < subtrahend {
		sr |= srCarry | srExtend
	}
	return res, sr
}

func updateExtendZeroFlag(flags uint16, size Size, result uint32, prevZero bool) uint16 {
	flags &^= srZero
	if size.isZero(result) && prevZero {
		flags |= srZero
	}
	return flags
}

// addxSubxCycleCalculator times ADDX/SUBX (table 8-11).
func addxSubxCycleCalculator(opcode uint16) uint32 {
	long := operandSizeFromOpcode(opcode) == Long
	switch {
	case (opcode>>3)&0x1 == 0 && long:
		return 8
	case (opcode>>3)&0x1 == 0:
		return 4
	case long:
		return 30
	default:
		return 18
	}
}

func registerBCD(b *tableBuilder) {
	b.add(abcd, 0xc100, 0xf1f8, 0, bcdCycleCalculator)
	b.add(abcd, 0xc108, 0xf1f8, 0, bcdCycleCalculator)
	b.add(sbcd, 0x8100, 0xf1f8, 0, bcdCycleCalculator)
	b.add(sbcd, 0x8108, 0xf1f8, 0, bcdCycleCalculator)
	b.add(nbcd, 0x4800, 0xffc0, eaMaskDataRegister|eaMaskIndirect|eaMaskPostIncrement|
		eaMaskPreDecrement|eaMaskDisplacement|eaMaskIndex|eaMaskAbsoluteShort|eaMaskAbsoluteLong,
		nbcdCycleCalculator)
}

func abcd(cpu *CPU) error { return abcdSbcd(cpu, bcdAdd) }
func sbcd(cpu *CPU) error { return abcdSbcd(cpu, bcdSub) }

// abcdSbcd is ABCD or SBCD, Dy,Dx or -(Ay),-(Ax). Its memory form steps the
// registers as ADDX does, so -(An),-(An) reads two bytes one below the other.
func abcdSbcd(cpu *CPU, op func(src, dst byte, extend bool) (byte, uint16)) error {
	src, dst, err := extendOperands(cpu, Byte)
	if err != nil {
		return err
	}

	result, flags := op(byte(src.value), byte(dst.value), cpu.regs.SR&srExtend != 0)
	if err := dst.write(uint32(result)); err != nil {
		return err
	}
	setBCDFlags(cpu, result, flags)
	return nil
}

func nbcd(cpu *CPU) error {
	dst, err := cpu.resolveSrcEA(Byte)
	if err != nil {
		return err
	}
	value, err := dst.read()
	if err != nil {
		return err
	}

	result, flags := bcdSub(byte(value), 0, cpu.regs.SR&srExtend != 0)
	if err := dst.write(uint32(result)); err != nil {
		return err
	}
	setBCDFlags(cpu, result, flags)
	return nil
}

// setBCDFlags sets the flags of ABCD, SBCD and NBCD: X, C, N and V from flags,
// and Z cleared by a nonzero result but otherwise unchanged, so that a chain
// of operations on a multi-byte number tests the whole number for zero.
func setBCDFlags(cpu *CPU, result byte, flags uint16) {
	sr := cpu.regs.SR&^(srExtend|srNegative|srOverflow|srCarry) | flags
	if result != 0 {
		sr &^= srZero
	}
	cpu.regs.SR = sr
}

// bcdAdd is dst + src + X in BCD, with the flags it sets other than Z. The
// manual leaves N and V undefined; they are what the MC68000 gives, N from
// the result's top bit and V set when the decimal correction turned bit 7
// on. Digits above 9 are corrected as the real CPU does: the low digit when
// it passes 9, the high when the sum passes 0x9f.
func bcdAdd(src, dst byte, extend bool) (byte, uint16) {
	x := uint16(b2i(extend))
	binary := uint16(dst) + uint16(src) + x
	sum := uint16(dst&0x0f) + uint16(src&0x0f) + x
	if sum > 0x09 {
		sum += 0x06
	}
	sum += uint16(dst&0xf0) + uint16(src&0xf0)
	if sum > 0x9f {
		sum += 0x60
	}
	return byte(sum), bcdFlags(sum, sum > 0xff, ^binary&sum&0x80 != 0)
}

// bcdSub is dst - src - X in BCD, with the flags it sets other than Z. V is
// set when the decimal correction turned bit 7 off.
func bcdSub(src, dst byte, extend bool) (byte, uint16) {
	x := int(b2i(extend))
	binary := int(dst) - int(src) - x
	high := int(dst&0xf0) - int(src&0xf0)
	if binary < 0 {
		high -= 0x60
	}
	low := int(dst&0x0f) - int(src&0x0f) - x
	lowCorrection := 0
	if low < 0 {
		lowCorrection = 0x06
	}
	diff := low + high - lowCorrection
	borrow := (binary-lowCorrection)&0x300 != 0
	return byte(diff), bcdFlags(uint16(diff), borrow, binary&^diff&0x80 != 0)
}

func bcdFlags(result uint16, carry, overflow bool) uint16 {
	var flags uint16
	if result&0x80 != 0 {
		flags |= srNegative
	}
	if overflow {
		flags |= srOverflow
	}
	if carry {
		flags |= srExtend | srCarry
	}
	return flags
}

// bcdCycleCalculator times ABCD/SBCD (table 8-11).
func bcdCycleCalculator(opcode uint16) uint32 {
	if (opcode>>3)&0x1 == 0 {
		return 6
	}
	return 18
}

// nbcdCycleCalculator times NBCD (table 8-6).
func nbcdCycleCalculator(opcode uint16) uint32 {
	mode, reg := eaFields(opcode)
	if mode == 0 {
		return 6
	}
	return 8 + eaAccessCycles(mode, reg, Byte)
}

func registerClrTst(b *tableBuilder) {

	tstMask := eaMaskDataAlterable
	if b.model >= M68020 {
		tstMask = eaMaskData
	}
	for size := range uint16(3) {
		match := uint16(0x4200) | (size << 6)
		b.add(clr, match, 0xffc0, eaMaskDataAlterable, singleOperandCycleCalculator())

		match = uint16(0x4a00) | (size << 6)
		b.add(tst, match, 0xffc0, tstMask, tstCycleCalculator())
	}
}

func clr(cpu *CPU) error {
	size := operandSizeFromOpcode(cpu.regs.IR)

	dst, err := cpu.resolveSrcEA(size)
	if err != nil {
		return err
	}
	if err := cpu.readBeforeWrite(dst); err != nil {
		return err
	}

	if err := dst.write(0); err != nil {
		return err
	}

	updateNZClearVC(cpu, 0, size)
	return nil
}

func tst(cpu *CPU) error {
	size := operandSizeFromOpcode(cpu.regs.IR)

	src, err := cpu.resolveSrcEA(size)
	if err != nil {
		return err
	}
	value, err := src.read()
	if err != nil {
		return err
	}

	updateNZClearVC(cpu, value, size)
	return nil
}
