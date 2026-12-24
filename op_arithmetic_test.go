package m68kemu

import "testing"

func TestBCD(t *testing.T) {
	runInstrCases(t, []instrCase{
		{name: "ABCD register", src: "ABCD D0,D1", d: regs{0: 0x09, 1: 0x01}, wantD: regs{1: 0x10}, ccr: "x-z-c"},
		{name: "ABCD carry", src: "ABCD D0,D1", d: regs{0: 0x01, 1: 0x99}, wantD: regs{1: 0x00}, ccr: "X-z-C"},
		{name: "ABCD memory", src: "ABCD -(A1),-(A0)", a: regs{0: 0x0201, 1: 0x0101},
			mem:   []mem{{0x0200, Byte, 0x01}, {0x0100, Byte, 0x09}},
			wantA: regs{0: 0x0200, 1: 0x0100}, wantMem: []mem{{0x0200, Byte, 0x10}}},
		{name: "SBCD borrow", src: "SBCD D0,D1", d: regs{0: 0x01, 1: 0x00}, wantD: regs{1: 0x99}, ccr: "X-z-C"},
		{name: "NBCD register", src: "NBCD D3", sr: srX, d: regs{3: 0x01}, wantD: regs{3: 0x98}, ccr: "XNzvC"},
		{name: "NBCD zero", src: "NBCD D2", sr: 0x2700 | srZero, wantD: regs{2: 0x00}, ccr: "xnZvc"},
		{name: "NBCD zero needs prior Z", src: "NBCD D2", wantD: regs{2: 0x00}, ccr: "--z--"},
		{name: "NBCD byte steps A7 by 2", src: "NBCD -(A7)", a: regs{7: 0x3002},
			mem: []mem{{0x3000, Byte, 0x01}}, wantA: regs{7: 0x3000}, wantMem: []mem{{0x3000, Byte, 0x99}}},
		// Z is only ever cleared: it stays set for a zero result.
		{name: "ABCD zero stays set", src: "ABCD D0,D1", sr: 0x2700 | srZero, wantD: regs{1: 0x00}, ccr: "--Z--"},
		{name: "ABCD zero clears", src: "ABCD D0,D1", sr: 0x2700 | srZero, d: regs{0: 0x01}, wantD: regs{1: 0x01}, ccr: "--z--"},
		{name: "ABCD zero needs prior Z", src: "ABCD D0,D1", wantD: regs{1: 0x00}, ccr: "--z--"},
		{name: "SBCD zero clears", src: "SBCD D0,D1", sr: 0x2700 | srZero, d: regs{1: 0x01}, wantD: regs{1: 0x01}, ccr: "--z--"},
		{name: "SBCD zero needs prior Z", src: "SBCD D0,D1", wantD: regs{1: 0x00}, ccr: "--z--"},
		// N is the result's top bit, V is set when the decimal correction
		// changed it, as on the MC68000.
		{name: "ABCD correction sets V", src: "ABCD D0,D1", d: regs{0: 0x01, 1: 0x79}, wantD: regs{1: 0x80}, ccr: "xNzVc"},
		{name: "SBCD correction sets V", src: "SBCD D0,D1", d: regs{0: 0x80, 1: 0x00}, wantD: regs{1: 0x20}, ccr: "XnzVC"},
		// Digits above 9: the high digit is corrected only past 0x9f.
		{name: "ABCD invalid digits", src: "ABCD D0,D1", d: regs{0: 0x2d, 1: 0x69}, wantD: regs{1: 0x9c}, ccr: "xNzvc"},
		{name: "SBCD invalid digits", src: "SBCD D0,D1", d: regs{0: 0xec, 1: 0xf1}, wantD: regs{1: 0xff}, ccr: "XNzvC"},
		// -(An),-(An) decrements An for each operand in turn.
		{name: "ABCD same register", src: "ABCD -(A5),-(A5)", a: regs{5: 0x3002},
			mem:   []mem{{0x3000, Byte, 0x19}, {0x3001, Byte, 0x20}},
			wantA: regs{5: 0x3000}, wantMem: []mem{{0x3000, Byte, 0x39}}},
		{name: "SBCD same register", src: "SBCD -(A1),-(A1)", a: regs{1: 0x3002},
			mem:   []mem{{0x3000, Byte, 0x39}, {0x3001, Byte, 0x20}},
			wantA: regs{1: 0x3000}, wantMem: []mem{{0x3000, Byte, 0x19}}},
	})
}

// TestNBCDMemoryOperands covers the memory forms besides -(An): 0 - 25 is 75
// in BCD with a borrow.
func TestNBCDMemoryOperands(t *testing.T) {
	var cases []instrCase
	for _, tc := range []struct {
		src          string
		addr, postA0 uint32
	}{
		{"NBCD (A0)", 0x3000, 0x3000},
		{"NBCD (A0)+", 0x3000, 0x3001},
		{"NBCD 4(A0)", 0x3004, 0x3000},
		{"NBCD $3010.W", 0x3010, 0x3000},
		{"NBCD $3010.L", 0x3010, 0x3000},
	} {
		cases = append(cases, instrCase{name: tc.src, src: tc.src, a: regs{0: 0x3000},
			mem: []mem{{tc.addr, Byte, 0x25}}, wantMem: []mem{{tc.addr, Byte, 0x75}},
			wantA: regs{0: tc.postA0}, ccr: "----C"})
	}
	runInstrCases(t, cases)
}

func TestCompare(t *testing.T) {
	// CMP, CMPI, CMPA and CMPM leave X and their destination alone.
	runInstrCases(t, []instrCase{
		{name: "CMP.L", src: "CMP.L D1,D0", sr: srX, d: regs{0: 3, 1: 5}, wantD: regs{0: 3}, ccr: "XNzvC"},
		{name: "CMPI.B", src: "CMPI.B #$12,D2", sr: srX, d: regs{2: 0x12}, wantD: regs{2: 0x12}, ccr: "XnZvc"},
		{name: "CMPI.L absolute", src: "CMPI.L #2,$3000", sr: srX, mem: []mem{{0x3000, Long, 3}},
			wantMem: []mem{{0x3000, Long, 3}}, ccr: "Xnzvc"},
		{name: "CMPM.W", src: "CMPM.W (A0)+,(A1)+", a: regs{0: 0x3000, 1: 0x4000},
			mem: []mem{{0x3000, Word, 3}, {0x4000, Word, 5}}, wantA: regs{0: 0x3002, 1: 0x4002}, ccr: "-nzvc"},
		{name: "CMPM.B steps A7 by 2", src: "CMPM.B (A7)+,(A0)+", a: regs{7: 0x3000, 0: 0x4000},
			mem: []mem{{0x3000, Byte, 0x12}, {0x4000, Byte, 0x12}}, wantA: regs{7: 0x3002, 0: 0x4001}},
		{name: "CMPA.W sign-extends", src: "CMPA.W #-1,A0", sr: srX, a: regs{0: 0xffffffff},
			wantA: regs{0: 0xffffffff}, ccr: "XnZvc"},
		{name: "CMPA.L", src: "CMPA.L #$12345678,A1", a: regs{1: 0x12345678}, wantA: regs{1: 0x12345678}, ccr: "-nZvc"},
	})
}

func TestAddSub(t *testing.T) {
	const xz = srExtend | srZero
	runInstrCases(t, []instrCase{
		{name: "ADDX.L", src: "ADDX.L D0,D1", sr: xz, d: regs{0: 1, 1: 1}, wantD: regs{1: 3}, ccr: "xnzvc"},
		{name: "SUBX.W keeps Z only when zero", src: "SUBX.W D0,D1", sr: xz, d: regs{0: 1, 1: 1},
			wantD: regs{1: 0xffff}, ccr: "X-z-C"},
		{name: "NEGX.B clears Z", src: "NEGX.B D2", sr: xz, d: regs{2: 1}, wantD: regs{2: 0xfe}, ccr: "X-z-C"},
		{name: "ADDX.B steps A7 by 2", src: "ADDX.B -(A7),-(A0)", a: regs{7: 0x3002, 0: 0x4001},
			mem: []mem{{0x3000, Byte, 1}, {0x4000, Byte, 2}}, wantA: regs{7: 0x3000, 0: 0x4000},
			wantMem: []mem{{0x4000, Byte, 3}}},
		{name: "ADD.L", src: "ADD.L D1,D0", d: regs{0: 2, 1: 1}, wantD: regs{0: 3}, ccr: "-nzvc"},
		{name: "SUBQ.W", src: "SUBQ.W #1,D2", d: regs{2: 1}, wantD: regs{2: 0}, ccr: "--Z--"},
		{name: "ADDQ.B", src: "ADDQ.B #1,D0", d: regs{0: 1}, wantD: regs{0: 2}, ccr: "xnzvc"},
		{name: "SUB.L", src: "SUB.L D1,D0", d: regs{0: 5, 1: 3}, wantD: regs{0: 2}, ccr: "xnzvc"},
		{name: "ADDI.B", src: "ADDI.B #1,D0", d: regs{0: 0x1234ff}, wantD: regs{0: 0x123400}, ccr: "XnZvC"},
		{name: "SUBI.W", src: "SUBI.W #1,D1", d: regs{1: 0x12340000}, wantD: regs{1: 0x1234ffff}, ccr: "XNzvC"},
		{name: "ADDI.L memory", src: "ADDI.L #2,$3000", mem: []mem{{0x3000, Long, 1}},
			wantMem: []mem{{0x3000, Long, 3}}, ccr: "xnzvc"},
		// ADDA and SUBA sign-extend a word source and leave the flags alone.
		{name: "ADDA.W", src: "ADDA.W #-1,A0", wantA: regs{0: 0xffffffff}, wantSR: 0x2700},
		{name: "ADDA.W, SUBA.L", src: "ADDA.W #-1,A0\nSUBA.L #1,A0", wantA: regs{0: 0xfffffffe}, wantSR: 0x2700},
		{name: "SUBA.L A0,A1", src: "SUBA.L A0,A1", sr: 0x271b, a: regs{0: 3, 1: 0x10}, wantA: regs{1: 0x0d}, wantSR: 0x271b},
		{name: "SUBA.W A0,A1", src: "SUBA.W A0,A1", sr: 0x271b, a: regs{0: 0x1234ffff, 1: 5}, wantA: regs{1: 6}, wantSR: 0x271b},
		{name: "ADDA.L A0,A1", src: "ADDA.L A0,A1", sr: 0x271b, a: regs{0: 3, 1: 5}, wantA: regs{1: 8}, wantSR: 0x271b},
		{name: "ADDA.W A0,A1", src: "ADDA.W A0,A1", sr: 0x271b, a: regs{0: 0x1234ffff, 1: 5}, wantA: regs{1: 4}, wantSR: 0x271b},
		// ADD and SUB with an address register source.
		{name: "ADD.L A3,D0", src: "ADD.L A3,D0", a: regs{3: 0xfffffff8}, d: regs{0: 0x0e}, wantD: regs{0: 6}},
		{name: "ADD.W A3,D0", src: "ADD.W A3,D0", a: regs{3: 0x1234ffff}, d: regs{0: 5}, wantD: regs{0: 4}},
		{name: "SUB.L A3,D0", src: "SUB.L A3,D0", a: regs{3: 3}, d: regs{0: 0x10}, wantD: regs{0: 0x0d}},
		{name: "SUB.W A3,D0", src: "SUB.W A3,D0", a: regs{3: 0x1234ffff}, d: regs{0: 5}, wantD: regs{0: 6}},
	})
}

func TestMulDivInstructions(t *testing.T) {
	cpu, ram := newEnvironment(t)
	cpu.regs.D[0] = 10
	cpu.regs.D[1] = 2
	cpu.regs.D[2] = 4
	cpu.regs.D[3] = 3
	cpu.regs.D[4] = 0xfffffffe

	code := assemble(t, "DIVU D1,D0\nMULU D2,D0\nDIVS D3,D0\nMULS D4,D0\n")
	for i, b := range code {
		if err := ram.Write(Byte, cpu.regs.PC+uint32(i), uint32(b)); err != nil {
			t.Fatalf("write code: %v", err)
		}
	}

	step := func(expect int32) {
		t.Helper()
		opcode, err := cpu.fetchOpcode()
		if err != nil {
			t.Fatalf("fetch: %v", err)
		}
		if err := cpu.executeInstruction(opcode); err != nil {
			t.Fatalf("exec: %v", err)
		}
		if cpu.regs.D[0] != uint32(expect) {
			t.Fatalf("expected %08x got %08x", expect, cpu.regs.D[0])
		}
	}

	step(0x00000005) // DIVU => quotient 5 remainder 0
	step(0x00000014) // MULU => 5*4
	step(0x00020006) // DIVS => quotient 6 remainder 2
	step(-12)        // MULS => 6 * -2 = -12
}

func TestDivByZeroTriggersExceptionVector(t *testing.T) {
	cpu, ram := newEnvironment(t)
	cpu.regs.D[0] = 10
	cpu.regs.D[1] = 0

	handler := uint32(0x3456)
	if err := ram.Write(Long, uint32(XDivByZero<<2), handler); err != nil {
		t.Fatalf("failed to install divide-by-zero vector: %v", err)
	}

	originalPC := cpu.regs.PC
	code := assemble(t, "DIVU D1,D0\n")
	for i, b := range code {
		if err := ram.Write(Byte, cpu.regs.PC+uint32(i), uint32(b)); err != nil {
			t.Fatalf("write code: %v", err)
		}
	}

	opcode, err := cpu.fetchOpcode()
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if err := cpu.executeInstruction(opcode); err != nil {
		t.Fatalf("exec: %v", err)
	}

	expectedSP := cpu.regs.SSP - exceptionFrameSize
	if cpu.regs.A[7] != expectedSP {
		t.Fatalf("SP after divide-by-zero = %08x, want %08x", cpu.regs.A[7], expectedSP)
	}

	stackedPC, err := ram.Read(Long, expectedSP+uint32(Word))
	if err != nil {
		t.Fatalf("read stacked PC: %v", err)
	}
	if want := originalPC + uint32(Word); stackedPC != want {
		t.Fatalf("stacked PC = %08x, want %08x", stackedPC, want)
	}

	if cpu.regs.PC != handler {
		t.Fatalf("PC after divide-by-zero = %08x, want %08x", cpu.regs.PC, handler)
	}

	state := cpu.DebugState()
	if !state.HasException || state.LastException.Vector != XDivByZero {
		t.Fatalf("expected divide-by-zero exception state, got %+v", state.LastException)
	}
	if want := originalPC + uint32(Word); state.LastException.PC != want {
		t.Fatalf("exception PC = %08x, want %08x", state.LastException.PC, want)
	}
}

func TestMulDivImmediateInstructions(t *testing.T) {
	cpu, ram := newEnvironment(t)
	cpu.regs.D[0] = 3
	cpu.regs.D[1] = 0xfffffff9

	code := []byte{
		0xC0, 0xFC, 0x00, 0x05, // MULU #5,D0
		0xC3, 0xFC, 0xFF, 0xFE, // MULS #-2,D1
	}
	for i, b := range code {
		if err := ram.Write(Byte, cpu.regs.PC+uint32(i), uint32(b)); err != nil {
			t.Fatalf("write code: %v", err)
		}
	}

	step := func(reg int, expect int32) {
		t.Helper()
		opcode, err := cpu.fetchOpcode()
		if err != nil {
			t.Fatalf("fetch: %v", err)
		}
		if err := cpu.executeInstruction(opcode); err != nil {
			t.Fatalf("exec: %v", err)
		}
		if cpu.regs.D[reg] != uint32(expect) {
			t.Fatalf("expected D%d=%08x got %08x", reg, expect, cpu.regs.D[reg])
		}
	}

	step(0, 15)
	step(1, 14)
}

// TestExtendArithmeticLong covers the carry out of a long and a source of
// all ones plus X, which wrap in 32 bits.
func TestExtendArithmeticLong(t *testing.T) {
	runInstrCases(t, []instrCase{
		{name: "ADDX.L carry out", src: "ADDX.L D6,D5", sr: 0x2718,
			d: regs{6: 0x7b56b0ad, 5: 0xd9537887}, wantD: regs{5: 0x54aa2935}, wantSR: 0x2711},
		{name: "ADDX.L all ones plus X", src: "ADDX.L D0,D1", sr: 0x2714,
			d: regs{0: 0xffffffff, 1: 0}, wantD: regs{1: 0}, ccr: "XnZvC"},
		{name: "SUBX.L all ones plus X", src: "SUBX.L D0,D1", sr: 0x2710,
			d: regs{0: 0xffffffff, 1: 0}, wantD: regs{1: 0}, ccr: "XnzvC"},
		{name: "SUBX.W overflow with X", src: "SUBX.W D0,D1", sr: 0x2710,
			d: regs{0: 0x7fff, 1: 0x8000}, wantD: regs{1: 0}, ccr: "xnzVc"},
		{name: "NEGX.L of all ones", src: "NEGX.L D0", sr: 0x2710,
			d: regs{0: 0xffffffff}, wantD: regs{0: 0}, ccr: "Xnz-C"},
	})
}

// TestDivideFlags covers the flags the manual leaves undefined for DIVU and
// DIVS, as the MC68000 sets them.
func TestDivideFlags(t *testing.T) {
	runInstrCases(t, []instrCase{
		{name: "DIVU overflow keeps N and Z", src: "DIVU D0,D1", sr: 0x270d, d: regs{0: 1, 1: 0x10000},
			wantD: regs{1: 0x10000}, ccr: "-NZVc"},
		{name: "DIVS sign overflow keeps N and Z", src: "DIVS D0,D1", sr: 0x270d, d: regs{0: 1, 1: 0x8000},
			wantD: regs{1: 0x8000}, ccr: "-NZVc"},
		{name: "DIVU by zero clears N, Z, V and C", src: "DIVU D0,D1", sr: 0x270f,
			mem: []mem{{5 << 2, Long, 0x4000}}, wantPC: 0x4000, wantSR: 0x2700},
		{name: "DIVS by zero clears N, Z, V and C", src: "DIVS D0,D1", sr: 0x271f,
			mem: []mem{{5 << 2, Long, 0x4000}}, wantPC: 0x4000, wantSR: 0x2710},
	})
}
