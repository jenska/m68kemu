package m68kemu

import "github.com/jenska/m68kemu/fpu"

// An MC68040 without its FPU (WithoutFPU, an MC68LC040) takes the
// unimplemented floating-point instruction exception for the floating-point
// instructions: vector 11 with a format $4 frame, which holds the PC of the
// next instruction, the effective address and the PC of the faulted
// instruction (M68040 User's Manual, 9.1 and 8.4). Software emulates the
// FPU from it. The CPU decodes the instruction to find its end and its
// effective address, but does not access the operand, and leaves the
// registers of (An)+ and -(An) unchanged.

// unimplementedFPUInstruction takes the unimplemented floating-point
// instruction exception for the F-line instruction with coprocessor ID 1
// in IR. A command word the FPU does not define, and the instruction types
// 6 and 7, take the line-F exception with a format $0 frame.
func (cpu *CPU) unimplementedFPUInstruction(instructionPC uint32) error {
	if cpu.fpuDecoder == nil {
		cpu.fpuDecoder = fpu.New(fpu.MC68040).Coprocessor()
	}
	var address uint32
	var err error
	switch kind := (cpu.regs.IR >> 6) & 7; kind {
	case 0: // general
		address, err = cpu.fpuGeneralAddress()
	case 1: // FScc, FDBcc, FTRAPcc
		address, err = cpu.fpuConditionalAddress()
	case 2, 3: // FBcc
		size := Word
		if kind == 3 {
			size = Long
		}
		_, err = cpu.popPc(size)
	case 4, 5: // FSAVE, FRESTORE
		if ok, err := cpu.requireSupervisor(); err != nil || !ok {
			return err
		}
		address, err = cpu.fpuEffectiveAddress(0)
	default:
		return cpu.opcodeException(XLineF, instructionPC)
	}
	if err == errCoprocessorRejected {
		return cpu.opcodeException(XLineF, instructionPC)
	}
	if err != nil {
		return err
	}
	cpu.overrideInstructionCycles(exceptionCyclesIllegal)
	return cpu.raiseExceptionFrame(XLineF, cpu.regs.SR|srSupervisor, cpu.regs.PC, instructionPC, 4, address)
}

// fpuGeneralAddress reads the command word of a general floating-point
// instruction and returns its effective address.
func (cpu *CPU) fpuGeneralAddress() (uint32, error) {
	cmd, err := cpu.popPc(Word)
	if err != nil {
		return 0, err
	}
	register, err := cpu.fpuDecoder.Decode(uint16(cmd))
	if err != nil {
		return 0, errCoprocessorRejected
	}
	var dynamic uint32
	if register >= 0 {
		dynamic = cpu.regs.D[register&7]
	}
	in, out := cpu.fpuDecoder.Operands(uint16(cmd), dynamic)
	if in == 0 && out == 0 {
		return 0, nil // FPm to FPn and FMOVECR have no effective address
	}
	return cpu.fpuEffectiveAddress(max(in, out))
}

// fpuConditionalAddress reads the condition word and the rest of FScc,
// FDBcc or FTRAPcc and returns the effective address of FScc.
func (cpu *CPU) fpuConditionalAddress() (uint32, error) {
	if _, err := cpu.popPc(Word); err != nil {
		return 0, err
	}
	mode, reg := (cpu.regs.IR>>3)&7, cpu.regs.IR&7
	switch {
	case mode == 1: // FDBcc
		_, err := cpu.popPc(Word)
		return 0, err
	case mode == 7 && reg >= 2 && reg <= 4: // FTRAPcc
		cpu.regs.PC += [...]uint32{2, 4, 0}[reg-2]
		return 0, nil
	}
	return cpu.fpuEffectiveAddress(1)
}

// fpuEffectiveAddress steps over the extension words of the instruction's
// effective address for an operand of size bytes and returns the address:
// 0 for a register or immediate data, An itself for (An)+, An minus the
// operand size for -(An), without changing An.
func (cpu *CPU) fpuEffectiveAddress(size int) (uint32, error) {
	mode, reg := (cpu.regs.IR>>3)&7, cpu.regs.IR&7
	switch {
	case mode <= 1:
		return 0, nil
	case mode == 2, mode == 3:
		return cpu.regs.A[reg], nil
	case mode == 4:
		step := uint32(size)
		if size == 1 && reg == 7 {
			step = 2
		}
		return cpu.regs.A[reg] - step, nil
	case mode == 7 && reg == 4:
		if size == 0 {
			return 0, errCoprocessorRejected // FSAVE and FRESTORE
		}
		cpu.regs.PC += uint32(size+1) &^ 1
		return 0, nil
	}
	operand, err := cpu.resolveSrcEA(Long)
	if err != nil {
		return 0, err
	}
	return operand.computedAddress(), nil
}
