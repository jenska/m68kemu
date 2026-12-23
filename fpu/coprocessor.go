package fpu

// Coprocessor returns f as an m68kemu.Coprocessor, for an MC68020 or later:
//
//	cpu, err := m68kemu.NewCPU(bus, m68kemu.WithModel(m68kemu.M68020),
//		m68kemu.WithCoprocessor(1, f.Coprocessor()))
//
// The CPU then executes the F-line instructions with coprocessor ID 1 (FADD,
// FMOVE, FBcc, FSAVE and the rest) on f. It also implements
// m68kemu.CoprocessorTiming.
func (f *FPU) Coprocessor() *Coprocessor {
	return &Coprocessor{FPU: f}
}

// Coprocessor is an FPU attached through the MC68020 coprocessor interface;
// it implements m68kemu.Coprocessor and m68kemu.CoprocessorTiming.
type Coprocessor struct {
	*FPU
	// The CPU asks Decode, Operands, Execute and Cycles about the same
	// command word in turn; decode keeps the last result for them.
	decoded bool
	op      operation
	err     error
}

// decode returns the decoded cmd, which depends on cmd alone.
func (c *Coprocessor) decode(cmd uint16) (operation, error) {
	if !c.decoded || c.op.Command != cmd {
		c.op, c.err = decodeFor(c.model, cmd)
		c.decoded = true
	}
	return c.op, c.err
}

// Decode implements m68kemu.Coprocessor.
func (c *Coprocessor) Decode(cmd uint16) (int, error) {
	op, err := c.decode(cmd)
	return op.Register, err
}

// Operands implements m68kemu.Coprocessor.
func (c *Coprocessor) Operands(cmd uint16, dynamic uint32) (int, int) {
	op, _ := c.decode(cmd)
	op.setDynamic(dynamic)
	return op.In, op.Out
}

// Cycles implements m68kemu.CoprocessorTiming, with the FPU clocked like
// the CPU.
func (c *Coprocessor) Cycles(cmd uint16, dynamic uint32) uint32 {
	op, _ := c.decode(cmd)
	return uint32(c.FPU.cycles(op, dynamic))
}

// Execute implements m68kemu.Coprocessor. The registers of a predecrement
// FMOVEM come out in memory order, FP0 lowest.
func (c *Coprocessor) Execute(cmd uint16, dynamic uint32, in []byte) ([]byte, error) {
	op, err := c.decode(cmd)
	if err != nil {
		return nil, err
	}
	op.setDynamic(dynamic)
	out, err := c.FPU.execute(op, dynamic, in)
	if err == nil && cmd>>13 == classStoreRegisters && cmd&0x1000 == 0 {
		// Predecrement FMOVEM sends FP7 first, as the CIR protocol does;
		// the CPU writes the operand upwards from the decremented address,
		// so put the registers in memory order, FP0 lowest.
		for i, j := 0, len(out)-12; i < j; i, j = i+12, j-12 {
			var tmp [12]byte
			copy(tmp[:], out[i:i+12])
			copy(out[i:i+12], out[j:j+12])
			copy(out[j:j+12], tmp[:])
		}
	}
	return out, err
}
