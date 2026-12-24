package m68kemu

import "testing"

// group0Frame is the MC68000's bus and address error frame as stacked.
type group0Frame struct {
	status  uint16
	address uint32
	ir      uint16
	sr      uint16
	pc      uint32
}

// addressErrorFrame runs source at $2000 with registers set by setup,
// expects one step to take an address error and returns its frame and the
// CPU.
func addressErrorFrame(t *testing.T, source string, setup func(*CPU)) (group0Frame, *CPU) {
	t.Helper()
	cpu, ram := newEnvironmentFor(t, M68000)
	ram.Write(Long, uint32(XAddressError<<2), 0x6000)
	load020(t, cpu, ram, "\tORG $2000\n"+source)
	if setup != nil {
		setup(cpu)
	}
	step(t, cpu)
	if cpu.regs.PC != 0x6000 {
		t.Fatalf("PC = %08x, want the address error handler at $6000", cpu.regs.PC)
	}
	sp := cpu.regs.A[7]
	read := func(s Size, off uint32) uint32 {
		v, err := ram.Read(s, sp+off)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	return group0Frame{
		status:  uint16(read(Word, 0)),
		address: read(Long, 2),
		ir:      uint16(read(Word, 6)),
		sr:      uint16(read(Word, 8)),
		pc:      read(Long, 10),
	}, cpu
}

func TestAddressErrorFrameContents(t *testing.T) {
	// MOVE.W 2(A0),D0 at $2000 with A0 odd and its top byte set: the CPU
	// stacks all 32 bits of the address, bits 15-5 of the IR in the
	// status word, and the address of the word it prefetched last ($2004,
	// after the displacement) less 2.
	f, _ := addressErrorFrame(t, "\tMOVE.W 2(A0),D0\n", func(c *CPU) { c.regs.A[0] = 0x12003001 })
	want := group0Frame{status: 0x3028&^0x1f | 0x15, address: 0x12003003, ir: 0x3028, sr: 0x2700, pc: 0x2002}
	if f != want {
		t.Errorf("frame = %+x, want %+x", f, want)
	}
}

func TestAddressErrorOfJumpToOddAddress(t *testing.T) {
	// The MC68000 prefetches the target in the jumping instruction: it
	// stacks a program read with I/N set at the target, and the target
	// less 4 as the PC. JSR does not push its return address first.
	for _, c := range []struct {
		name, source string
		ir           uint16
	}{
		{"JMP", "\tJMP (A0)\n", 0x4ed0},
		{"JSR", "\tJSR (A0)\n", 0x4e90},
		{"RTS", "\tRTS\n", 0x4e75},
	} {
		var sp uint32
		f, cpu := addressErrorFrame(t, c.source, func(cpu *CPU) {
			cpu.regs.A[0] = 0x3001
			cpu.regs.A[7] -= 4
			cpu.bus.Write(Long, cpu.regs.A[7], 0x3001) // for RTS
			sp = cpu.regs.A[7]
		})
		want := group0Frame{status: c.ir&^0x1f | 0x1e, address: 0x3001, ir: c.ir, sr: 0x2700, pc: 0x2ffd}
		if f != want {
			t.Errorf("%s: frame = %+x, want %+x", c.name, f, want)
		}
		if c.name == "JSR" && cpu.regs.A[7] != sp-group0ExceptionFrameSize {
			t.Errorf("JSR: SSP = %08x, want %08x: no return address pushed", cpu.regs.A[7], sp-group0ExceptionFrameSize)
		}
	}
}

func TestAddressErrorRegisterUpdates(t *testing.T) {
	for _, c := range []struct {
		name    string
		source  string
		a0, a1  uint32 // before
		w0, w1  uint32 // after
		address uint32 // the faulting access
	}{
		// MOVE increments (An)+ after the write; for -(An) it decrements
		// by 2 and writes the low word of a long first.
		{"MOVE.W D0,(A1)+", "\tMOVE.W D0,(A1)+\n", 0, 0x3001, 0, 0x3001, 0x3001},
		{"MOVE.L D0,-(A1)", "\tMOVE.L D0,-(A1)\n", 0, 0x3005, 0, 0x3003, 0x3003},
		// ADDX.L reads the low word of each operand first, and decrements
		// the destination only after the source.
		{"ADDX.L -(A0),-(A1)", "\tADDX.L -(A0),-(A1)\n", 0x3005, 0x3100, 0x3003, 0x3100, 0x3003},
		{"ADDX.W -(A0),-(A1)", "\tADDX.W -(A0),-(A1)\n", 0x3004, 0x3101, 0x3002, 0x30ff, 0x30ff},
		// CMPM increments each register also when its read faults.
		{"CMPM.W (A0)+,(A1)+", "\tCMPM.W (A0)+,(A1)+\n", 0x3001, 0x3100, 0x3003, 0x3100, 0x3001},
		{"CMPM.L (A0)+,(A1)+", "\tCMPM.L (A0)+,(A1)+\n", 0x3000, 0x3101, 0x3004, 0x3105, 0x3101},
		// MOVEM (An)+ to registers leaves An 2 further.
		{"MOVEM.W (A0)+,D0-D1", "\tMOVEM.W (A0)+,D0-D1\n", 0x3001, 0, 0x3003, 0, 0x3001},
		// MOVEM to -(An) writes the low word of a long first.
		{"MOVEM.L D0-D1,-(A0)", "\tMOVEM.L D0-D1,-(A0)\n", 0x3005, 0, 0x3005, 0, 0x3003},
	} {
		f, cpu := addressErrorFrame(t, c.source, func(cpu *CPU) {
			cpu.regs.A[0], cpu.regs.A[1] = c.a0, c.a1
		})
		if a0, a1 := cpu.regs.A[0], cpu.regs.A[1]; a0 != c.w0 || a1 != c.w1 {
			t.Errorf("%s: A0, A1 = %08x, %08x, want %08x, %08x", c.name, a0, a1, c.w0, c.w1)
		}
		if f.address != c.address {
			t.Errorf("%s: fault address %08x, want %08x", c.name, f.address, c.address)
		}
	}
}

func TestAddressErrorAfterMoveSetsFlags(t *testing.T) {
	// MOVE sets the flags before its write, also when the write faults.
	_, cpu := addressErrorFrame(t, "\tMOVE.W D0,(A1)\n", func(c *CPU) {
		c.regs.D[0], c.regs.A[1] = 0x8000, 0x3001
		c.regs.SR |= srOverflow | srCarry
	})
	// The handler runs with the SR the frame holds; its flags are MOVE's.
	if got := cpu.regs.SR & 0x1f; got != srNegative {
		t.Errorf("flags %02x, want N only", got)
	}
}

func TestAddressErrorOfReadBeforeWrite(t *testing.T) {
	// CLR and MOVE from SR, like Scc, read their operand first on the
	// MC68000:
	// the fault is a read, before the prefetch of the next instruction.
	for _, c := range []struct {
		source string
		ir     uint16
	}{
		{"\tCLR.W (A0)\n", 0x4250},
		{"\tMOVE SR,(A0)\n", 0x40d0},
	} {
		f, _ := addressErrorFrame(t, c.source, func(cpu *CPU) { cpu.regs.A[0] = 0x3001 })
		want := group0Frame{status: c.ir&^0x1f | 0x15, address: 0x3001, ir: c.ir, sr: 0x2700, pc: 0x2000}
		if f != want {
			t.Errorf("%04x: frame = %+x, want %+x", c.ir, f, want)
		}
	}
}

func TestAddressErrorOfLateMove(t *testing.T) {
	// MOVE from memory to an absolute long address writes before it
	// fetches the last address word.
	f, _ := addressErrorFrame(t, "\tDC.W $33d1\n\tDC.L $3001\n", func(c *CPU) { c.regs.A[1] = 0x3100 })
	if f.pc != 0x2002 || f.address != 0x3001 || f.status&0x10 != 0 {
		t.Errorf("frame = %+x, want a write at $3001 with PC $2002", f)
	}
}

func TestADDXSameRegisterReadsTwoOperands(t *testing.T) {
	// ADDX.W -(A0),-(A0) decrements A0 for each operand.
	cpu, ram := newEnvironmentFor(t, M68000)
	load020(t, cpu, ram, "\tORG $2000\n\tADDX.W -(A0),-(A0)\n")
	cpu.regs.A[0] = 0x3004
	ram.Write(Word, 0x3002, 1) // source
	ram.Write(Word, 0x3000, 2) // destination
	step(t, cpu)
	if a0 := cpu.regs.A[0]; a0 != 0x3000 {
		t.Errorf("A0 = %08x, want 00003000", a0)
	}
	if v, _ := ram.Read(Word, 0x3000); v != 3 {
		t.Errorf("result %d, want 3", v)
	}
}

func TestAddressErrorTiming(t *testing.T) {
	// An address error costs 50 cycles and what the instruction spent
	// before it: 4 for each word it prefetched, 4 for each word it
	// accessed, and internal time.
	for _, c := range []struct {
		name, source string
		want         uint64
	}{
		{"read at (An)", "\tTST.W (A0)\n", 50},
		{"read at -(An)", "\tTST.W -(A0)\n", 52},
		{"read at d(An)", "\tTST.W 2(A0)\n", 54},
		{"read at d(An,Xn)", "\tTST.W 2(A0,D0.W)\n", 56},
		{"MOVE.L write after its read", "\tMOVE.L (A1),(A0)\n", 58},
		{"MOVEM to -(An)", "\tMOVEM.W D0-D1,-(A0)\n", 54},
		{"JMP to odd d(An)", "\tJMP 2(A0)\n", 52},
		{"BSR to odd", "\tBSR.S *+3\n", 60},
		{"RTS to odd", "\tRTS\n", 58},
	} {
		_, cpu := addressErrorFrame(t, c.source, func(cpu *CPU) {
			cpu.regs.A[0], cpu.regs.A[1] = 0x3001, 0x3100
			cpu.regs.A[7] -= 4
			cpu.bus.Write(Long, cpu.regs.A[7], 0x3001) // for RTS
			cpu.cycles = 0
		})
		if got := cpu.Cycles(); got != c.want {
			t.Errorf("%s: %d cycles, want %d", c.name, got, c.want)
		}
	}
}
