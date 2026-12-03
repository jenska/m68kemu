package m68kemu

import "testing"

func TestBitOperations(t *testing.T) {
	const bits = "BTST #1,D1\nBCLR D0,D1\nBCHG #1,D1"
	runInstrCases(t, []instrCase{
		{name: "BTST keeps X", src: "BTST #1,D1", sr: srX, d: regs{1: 0b11}, ccr: "X-z--"},
		{name: "BCLR", src: "BTST #1,D1\nBCLR D0,D1", d: regs{1: 0b11}, wantD: regs{1: 0b10}, ccr: "--z--"},
		{name: "BCHG", src: bits, d: regs{1: 0b11}, wantD: regs{1: 0}, ccr: "--z--"},
		// A bit number for memory wraps modulo 8: 9 is bit 1.
		{name: "BSET memory", src: "BSET D0,$3000", d: regs{0: 9}, mem: []mem{{0x3000, Byte, 0}},
			wantMem: []mem{{0x3000, Byte, 2}}, ccr: "--Z--"},
		{name: "BTST memory", src: "BSET D0,$3000\nBTST #1,$3000", d: regs{0: 9}, ccr: "--z--"},
		// The bit number word comes before the displacement.
		{name: "BTST #,d16(An)", src: "BTST #0,(8,A0)", a: regs{0: 0x3000}, mem: []mem{{0x3008, Byte, 0}}, ccr: "--Z--"},
	})
}

func TestBTSTAllowsPCRelativeOperands(t *testing.T) {
	cpu, ram := newEnvironment(t)
	cpu.regs.D[0] = 0
	start := cpu.regs.PC

	code := []byte{
		0x01, 0x3a, // BTST D0,d16(PC)
		0x00, 0x04, // target at start+6, relative to PC after opcode fetch
		0x00, 0x00,
		0x01,
	}
	for i, b := range code {
		if err := ram.Write(Byte, start+uint32(i), uint32(b)); err != nil {
			t.Fatalf("failed to write opcode byte: %v", err)
		}
	}

	opcode, err := cpu.fetchOpcode()
	if err != nil {
		t.Fatalf("fetch opcode: %v", err)
	}
	if err := cpu.executeInstruction(opcode); err != nil {
		t.Fatalf("BTST failed: %v", err)
	}
	if cpu.regs.SR&srZero != 0 {
		t.Fatalf("expected zero clear when testing set PC-relative bit, SR=%04x", cpu.regs.SR)
	}
	if cpu.regs.PC != start+4 {
		t.Fatalf("PC after BTST = %08x, want %08x", cpu.regs.PC, start+4)
	}
}

func TestLogicalInstructionAcceptsImmediateSourceEA(t *testing.T) {
	tests := []struct {
		name   string
		opcode uint16
		ext    uint16
		setup  func(*CPU)
		check  func(*testing.T, *CPU)
	}{
		{
			name:   "ANDImmediateToDataRegister",
			opcode: 0xce7c,
			ext:    0x0003,
			setup: func(c *CPU) {
				c.regs.D[7] = 0x0007
				c.regs.SR = srExtend | srCarry
			},
			check: func(t *testing.T, c *CPU) {
				if got := c.regs.D[7] & 0xffff; got != 0x0003 {
					t.Fatalf("unexpected D7 after immediate-source AND: %04x", got)
				}
				if c.regs.SR&(srCarry|srOverflow) != 0 {
					t.Fatalf("carry/overflow not cleared after immediate-source AND: SR=%04x", c.regs.SR)
				}
				if c.regs.SR&srExtend == 0 {
					t.Fatalf("extend flag should be preserved after immediate-source AND: SR=%04x", c.regs.SR)
				}
			},
		},
		{
			name:   "ORImmediateToDataRegister",
			opcode: 0x8e7c,
			ext:    0x0003,
			setup: func(c *CPU) {
				c.regs.D[7] = 0x0004
			},
			check: func(t *testing.T, c *CPU) {
				if got := c.regs.D[7] & 0xffff; got != 0x0007 {
					t.Fatalf("unexpected D7 after immediate-source OR: %04x", got)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cpu, ram := newEnvironment(t)
			tt.setup(cpu)

			code := []uint16{tt.opcode, tt.ext}
			for i, word := range code {
				if err := ram.Write(Word, cpu.regs.PC+uint32(i*2), uint32(word)); err != nil {
					t.Fatalf("failed to write word %d: %v", i, err)
				}
			}

			opcode, err := cpu.fetchOpcode()
			if err != nil {
				t.Fatalf("failed to fetch opcode: %v", err)
			}
			if err := cpu.executeInstruction(opcode); err != nil {
				t.Fatalf("failed to execute opcode %04x: %v", opcode, err)
			}

			tt.check(t, cpu)
		})
	}
}

func TestShiftRotate(t *testing.T) {
	runInstrCases(t, []instrCase{
		{name: "ASR sets C and X", src: "ASR.B #1,D0", d: regs{0: 0x81}, wantD: regs{0: 0xc0}, ccr: "XNzvC"},
		{name: "LSL.W", src: "LSL.W #1,D0", sr: srX, d: regs{0: 0xc000}, wantD: regs{0: 0x8000}, ccr: "XNzvC"},
		{name: "ROXR uses X", src: "ROXR.B #1,D1", sr: srX, d: regs{1: 0x01}, wantD: regs{1: 0x80}, ccr: "XNzvC"},
		{name: "ROXL uses X", src: "ROXL.B #1,D5", sr: srX, d: regs{5: 0x80}, wantD: regs{5: 0x01}, ccr: "XnzvC"},
		{name: "ROL by 2", src: "ROL.B #2,D2", d: regs{2: 0x81}, wantD: regs{2: 0x06}, ccr: "xnzvc"},
		{name: "ASL.W overflow", src: "ASL.W #1,D3", d: regs{3: 0x4000}, wantD: regs{3: 0x8000}, ccr: "xNzVc"},
		{name: "ROL keeps X", src: "ROL.B #1,D4", sr: srX, d: regs{4: 0x81}, wantD: regs{4: 0x03}, ccr: "XnzvC"},
		{name: "ROR keeps X", src: "ROR.B #1,D6", sr: srX, d: regs{6: 0x01}, wantD: regs{6: 0x80}, ccr: "XNzvC"},
		{name: "count 0 keeps X", src: "LSR.B D1,D0", sr: srX, d: regs{0: 0x12}, ccr: "X----"},
		{name: "ROL.W by 16", src: "ROL.W D1,D0", d: regs{0: 0x8000, 1: 16}, wantD: regs{0: 0x8000}, ccr: "----c"},
		{name: "ROR.W by 16", src: "ROR.W D1,D0", d: regs{0: 0x7fff, 1: 16}, wantD: regs{0: 0x7fff}, ccr: "----c"},
		{name: "LSR memory", src: "LSR.W (A0)", a: regs{0: 0x200}, mem: []mem{{0x200, Word, 0x8001}},
			wantMem: []mem{{0x200, Word, 0x4000}}, ccr: "XnzvC"},
		{name: "ROL memory", src: "ROL.W (A0)", a: regs{0: 0x200}, mem: []mem{{0x200, Word, 0x1111}},
			wantMem: []mem{{0x200, Word, 0x2222}}, ccr: "xnzvc"},
		{name: "ROL memory wraps", src: "ROL.W (A0)", a: regs{0: 0x200}, mem: []mem{{0x200, Word, 0x8888}},
			wantMem: []mem{{0x200, Word, 0x1111}}, ccr: "xnzvC"},
	})
}
