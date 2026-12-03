package m68kemu

import "testing"

// newEnvironment starts at PC $2000 with SSP $1000 and SR $2700.
func TestSystemInstructions(t *testing.T) {
	runInstrCases(t, []instrCase{
		{name: "CLR and TST", src: "CLR.L $3000\nTST.L $3000", sr: srX,
			mem: []mem{{0x3000, Long, 0xdeadbeef}}, wantMem: []mem{{0x3000, Long, 0}}, ccr: "X-Z--"},
		{name: "TRAP", src: "TRAP #1", sr: 0x0700, mem: []mem{{(XTrap + 1) << 2, Long, 0x123456}},
			wantPC: 0x123456, wantSR: 0x2700, wantA: regs{7: 0x1000 - 6},
			wantMem: []mem{{0x1000 - 6, Word, 0x0700}, {0x1000 - 4, Long, 0x2002}}},
		{name: "ILLEGAL", src: "ILLEGAL", mem: []mem{{XIllegal << 2, Long, 0xbeef}}, wantPC: 0xbeef},
		{name: "NEG.B", src: "NEG.B D0", d: regs{0: 1}, wantD: regs{0: 0xff}, ccr: "XN--C"},
		{name: "EXT.W", src: "EXT.W D1", d: regs{1: 0x80}, wantD: regs{1: 0xff80}, ccr: "-N-vc"},
		{name: "EXT.L", src: "EXT.W D1\nEXT.L D1", d: regs{1: 0x80}, wantD: regs{1: 0xffffff80}},
		{name: "SWAP keeps X", src: "SWAP D2", sr: srX, d: regs{2: 0x12345678}, wantD: regs{2: 0x56781234}, ccr: "X--vc"},
		{name: "EXG Dx,Dy", src: "EXG D3,D4", d: regs{3: 0xaaaaaaaa, 4: 0xbbbbbbbb}, wantD: regs{3: 0xbbbbbbbb, 4: 0xaaaaaaaa}},
		{name: "EXG Dx,Ay", src: "EXG D0,A0", d: regs{0: 0xff}, a: regs{0: 0x11111111},
			wantD: regs{0: 0x11111111}, wantA: regs{0: 0xff}},
		{name: "TAS", src: "TAS (A0)", sr: srExtend, a: regs{0: 0x4000}, mem: []mem{{0x4000, Byte, 0}},
			wantMem: []mem{{0x4000, Byte, 0x80}}, ccr: "XnZ--"},
		// The CCR has five bits: $33 restores $13.
		{name: "RTR", src: "RTR", mem: []mem{{0x1000, Word, 0x33}, {0x1002, Long, 0x4000}},
			wantPC: 0x4000, wantSR: 0x2713, wantA: regs{7: 0x1006}},
		// $12 | $7f ^ $3f = $2d, of which the five CCR bits stay.
		{name: "ORI/ANDI/EORI to CCR", src: "ORI #$12,CCR\nANDI #$7f,CCR\nEORI #$3f,CCR", wantSR: 0x270d},
		{name: "ORI to SR in user mode", src: "ORI #$700,SR", sr: 0x0700,
			mem: []mem{{XPrivViolation << 2, Long, 0x4000}}, wantPC: 0x4000},
		// MOVE (A7)+,CCR takes the low byte of the word, as saved by MOVE SR,-(A7).
		{name: "MOVE (A7)+,CCR", src: "MOVE (A7)+,CCR", mem: []mem{{0x1000, Word, 0x2714}},
			wantSR: 0x2714, wantA: regs{7: 0x1002}},
		{name: "MOVE SR,D2", src: "MOVE SR,D2", sr: 0xa7f0, wantD: regs{2: 0xa7f0}},
	})
}

func TestExecuteInstructionTrapUsesSharedSynchronousExceptionFrame(t *testing.T) {
	cpu, ram := newEnvironment(t)

	cpu.regs.SR = 0x0700
	cpu.regs.USP = 0x4000
	cpu.regs.A[7] = cpu.regs.USP
	cpu.regs.SSP = 0x1800

	handler := uint32(0x654321)
	vectorNumber := uint32(XTrap + 5)
	if err := ram.Write(Long, vectorNumber<<2, handler); err != nil {
		t.Fatalf("failed to write vector: %v", err)
	}

	startPC := cpu.regs.PC
	if err := cpu.executeInstruction(0x4e45); err != nil {
		t.Fatalf("failed to execute TRAP directly: %v", err)
	}

	expectedSP := uint32(0x1800 - exceptionFrameSize)
	if cpu.regs.A[7] != expectedSP {
		t.Fatalf("unexpected SP after direct trap: got %08x want %08x", cpu.regs.A[7], expectedSP)
	}

	stackedSR, err := ram.Read(Word, expectedSP)
	if err != nil {
		t.Fatalf("failed reading stacked SR: %v", err)
	}
	if stackedSR != 0x0700 {
		t.Fatalf("stacked SR mismatch: got %04x want %04x", stackedSR, 0x0700)
	}

	stackedPC, err := ram.Read(Long, expectedSP+uint32(Word))
	if err != nil {
		t.Fatalf("failed reading stacked PC: %v", err)
	}
	if want := startPC + uint32(Word); stackedPC != want {
		t.Fatalf("stacked PC mismatch: got %08x want %08x", stackedPC, want)
	}

	if cpu.regs.PC != handler {
		t.Fatalf("PC did not jump to handler: got %08x want %08x", cpu.regs.PC, handler)
	}
	if cpu.regs.SR&srSupervisor == 0 {
		t.Fatalf("trap did not set supervisor bit; SR=%04x", cpu.regs.SR)
	}
	if cpu.regs.USP != 0x4000 {
		t.Fatalf("USP changed after trap: got %08x want %08x", cpu.regs.USP, uint32(0x4000))
	}

	state := cpu.DebugState()
	if !state.HasException || state.LastException.Vector != vectorNumber {
		t.Fatalf("expected trap exception state, got %+v", state.LastException)
	}
	want := startPC + uint32(Word)
	if state.LastException.PC != want {
		t.Fatalf("exception PC mismatch: got %08x want %08x", state.LastException.PC, want)
	}
	if state.LastException.Frame.PC != want {
		t.Fatalf("frame PC mismatch: got %08x want %08x", state.LastException.Frame.PC, want)
	}
}

func TestNopAdvancesPCAndLeavesState(t *testing.T) {
	cpu, ram := newEnvironment(t)

	opcode := uint16(0x4e71)
	if err := ram.Write(Word, cpu.regs.PC, uint32(opcode)); err != nil {
		t.Fatalf("failed to write NOP opcode: %v", err)
	}

	initialPC := cpu.regs.PC
	initialSR := cpu.regs.SR
	initialD := cpu.regs.D
	initialA := cpu.regs.A

	if err := cpu.Step(); err != nil {
		t.Fatalf("failed to execute NOP: %v", err)
	}

	if cpu.regs.PC != initialPC+uint32(Word) {
		t.Fatalf("PC not advanced after NOP: got %08x want %08x", cpu.regs.PC, initialPC+uint32(Word))
	}

	if cpu.regs.SR != initialSR {
		t.Fatalf("SR changed after NOP: got %04x want %04x", cpu.regs.SR, initialSR)
	}

	if cpu.regs.D != initialD {
		t.Fatalf("data registers changed after NOP: got %+v want %+v", cpu.regs.D, initialD)
	}

	if cpu.regs.A != initialA {
		t.Fatalf("address registers changed after NOP: got %+v want %+v", cpu.regs.A, initialA)
	}
}

func TestTrapvResetAndStop(t *testing.T) {
	cpu, ram := newEnvironment(t)

	ram.Write(Long, 7<<2, 0x2222)
	ram.Write(Long, (autoVectorBase+2)<<2, 0x2008)

	code := assemble(t, "TRAPV\nRESET\nSTOP #$2000\n")
	for i, b := range code {
		ram.Write(Byte, cpu.regs.PC+uint32(i), uint32(b))
	}

	cpu.regs.SR |= srOverflow
	opcode, _ := cpu.fetchOpcode()
	if err := cpu.executeInstruction(opcode); err != nil {
		t.Fatalf("TRAPV failed: %v", err)
	}
	if cpu.regs.PC != 0x2222 {
		t.Fatalf("expected TRAPV to vector to 0x2222, PC=%04x", cpu.regs.PC)
	}

	// Execute RESET
	cpu.regs.PC = 0x2002
	opcode, _ = cpu.fetchOpcode()
	if err := cpu.executeInstruction(opcode); err != nil {
		t.Fatalf("RESET failed: %v", err)
	}
	if cpu.regs.SR != 0x2702 {
		t.Fatalf("RESET should preserve SR bits, got %04x", cpu.regs.SR)
	}
	if val, _ := ram.Read(Word, 0x2004); val != 0x4e72 {
		t.Fatalf("RESET should not clear guest RAM, STOP opcode missing: %04x", val)
	}
	handler := assemble(t, "NOP")
	for i, b := range handler {
		ram.Write(Byte, 0x2008+uint32(i), uint32(b))
	}

	// Execute STOP and resume via interrupt
	opcode, _ = cpu.fetchOpcode()
	if err := cpu.executeInstruction(opcode); err != nil {
		t.Fatalf("STOP failed: %v", err)
	}
	if !cpu.stopped {
		t.Fatalf("CPU should be stopped")
	}

	if err := cpu.RequestInterrupt(2, AutoVector); err != nil {
		t.Fatalf("failed to request interrupt: %v", err)
	}
	if err := cpu.Step(); err != nil {
		t.Fatalf("failed to service interrupt: %v", err)
	}
	if cpu.stopped {
		t.Fatalf("CPU should resume after interrupt")
	}
	if cpu.regs.PC != 0x200a {
		t.Fatalf("expected autovector handler to execute, PC=%04x", cpu.regs.PC)
	}
}

func TestStopInterruptRunsHandlerInstruction(t *testing.T) {
	cpu, ram := newEnvironment(t)

	handlerAddr := uint32(0x2010)
	ram.Write(Long, (autoVectorBase+2)<<2, handlerAddr)

	code := assemble(t, "STOP #$2000\n")
	for i, b := range code {
		ram.Write(Byte, cpu.regs.PC+uint32(i), uint32(b))
	}

	handler := assemble(t, "MOVEQ #1,D0\n")
	for i, b := range handler {
		ram.Write(Byte, handlerAddr+uint32(i), uint32(b))
	}

	if err := cpu.Step(); err != nil {
		t.Fatalf("STOP failed: %v", err)
	}
	if !cpu.stopped {
		t.Fatalf("CPU should be stopped")
	}

	if err := cpu.RequestInterrupt(2, AutoVector); err != nil {
		t.Fatalf("failed to request interrupt: %v", err)
	}
	if err := cpu.Step(); err != nil {
		t.Fatalf("failed to resume from STOP: %v", err)
	}
	if cpu.stopped {
		t.Fatalf("CPU should resume after interrupt")
	}
	if cpu.regs.D[0] != 1 {
		t.Fatalf("expected handler to execute MOVEQ, got D0=%d", cpu.regs.D[0])
	}
	if cpu.regs.PC != handlerAddr+uint32(Word) {
		t.Fatalf("expected PC to advance past handler, got %04x", cpu.regs.PC)
	}
}

func TestMoveToSrAndCcr(t *testing.T) {
	cpu, ram := newEnvironment(t)

	cpu.regs.SR = srSupervisor
	originalSSP := cpu.regs.A[7]
	cpu.regs.SSP = originalSSP
	cpu.regs.USP = 0x5000

	addr := cpu.regs.PC
	ram.Write(Word, addr, 0x46fc) // MOVE #<data>,SR
	ram.Write(Word, addr+uint32(Word), 0x0000)
	ram.Write(Word, addr+uint32(2*Word), 0x44fc) // MOVE #<data>,CCR
	ram.Write(Word, addr+uint32(3*Word), 0x000f)
	cpu.regs.PC = addr

	if err := cpu.Step(); err != nil {
		t.Fatalf("MOVE to SR failed: %v", err)
	}
	if cpu.regs.SR != 0x0000 {
		t.Fatalf("MOVE to SR should clear SR, got %04x", cpu.regs.SR)
	}
	if cpu.regs.A[7] != cpu.regs.USP {
		t.Fatalf("MOVE to SR should switch to USP, SP=%04x USP=%04x", cpu.regs.A[7], cpu.regs.USP)
	}
	if cpu.regs.SSP != originalSSP {
		t.Fatalf("MOVE to SR should preserve SSP, got %04x want %04x", cpu.regs.SSP, originalSSP)
	}

	if err := cpu.Step(); err != nil {
		t.Fatalf("MOVE to CCR failed: %v", err)
	}
	expected := uint16(0x000f)
	if cpu.regs.SR != expected {
		t.Fatalf("MOVE to CCR should update low byte only, got %04x want %04x", cpu.regs.SR, expected)
	}
}

func TestSrInstructionsSwitchToUspWhenSupervisorBitClears(t *testing.T) {
	tests := []struct {
		name       string
		program    string
		expectedSR uint16
		expectStop bool
	}{
		{name: "AndiToSr", program: "ANDI #$DFFF,SR", expectedSR: 0x0000},
		{name: "EoriToSr", program: "EORI #$2000,SR", expectedSR: 0x0000},
		{name: "Stop", program: "STOP #$0000", expectedSR: 0x0000, expectStop: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cpu, ram := newEnvironment(t)

			originalSSP := cpu.regs.A[7]
			cpu.regs.SR = srSupervisor
			cpu.regs.SSP = originalSSP
			cpu.regs.USP = 0x5000

			code := assemble(t, tt.program)
			for i, b := range code {
				if err := ram.Write(Byte, cpu.regs.PC+uint32(i), uint32(b)); err != nil {
					t.Fatalf("write program: %v", err)
				}
			}

			if err := cpu.Step(); err != nil {
				t.Fatalf("%s failed: %v", tt.name, err)
			}

			if cpu.regs.SR != tt.expectedSR {
				t.Fatalf("SR=%04x, want %04x", cpu.regs.SR, tt.expectedSR)
			}
			if cpu.regs.A[7] != cpu.regs.USP {
				t.Fatalf("SP=%04x, want USP=%04x after %s", cpu.regs.A[7], cpu.regs.USP, tt.name)
			}
			if cpu.regs.SSP != originalSSP {
				t.Fatalf("SSP=%04x, want %04x after %s", cpu.regs.SSP, originalSSP, tt.name)
			}
			if cpu.stopped != tt.expectStop {
				t.Fatalf("stopped=%v, want %v", cpu.stopped, tt.expectStop)
			}
		})
	}
}

func TestRteRestoresExceptionFrame(t *testing.T) {
	cpu, ram := newEnvironment(t)

	cpu.regs.SR = srSupervisor | 0x0700
	cpu.regs.SSP = cpu.regs.A[7]
	cpu.regs.USP = 0x6000
	stackBase := uint32(0x3000)
	cpu.regs.A[7] = stackBase

	returnSR := uint16(0x0000)
	returnPC := uint32(0x002000)

	ram.Write(Word, stackBase, uint32(returnSR))
	ram.Write(Long, stackBase+uint32(Word), returnPC)

	code := assemble(t, "RTE")
	for i, b := range code {
		ram.Write(Byte, cpu.regs.PC+uint32(i), uint32(b))
	}

	if err := cpu.Step(); err != nil {
		t.Fatalf("RTE failed: %v", err)
	}
	if cpu.regs.PC != returnPC {
		t.Fatalf("RTE should restore PC, got %08x want %08x", cpu.regs.PC, returnPC)
	}
	if cpu.regs.SR != returnSR {
		t.Fatalf("RTE should restore SR, got %04x want %04x", cpu.regs.SR, returnSR)
	}
	if cpu.regs.SSP != stackBase+exceptionFrameSize {
		t.Fatalf("RTE should advance SSP, got %04x want %04x", cpu.regs.SSP, stackBase+exceptionFrameSize)
	}
	if cpu.regs.A[7] != cpu.regs.USP {
		t.Fatalf("RTE should switch to USP after clearing S bit, SP=%04x USP=%04x", cpu.regs.A[7], cpu.regs.USP)
	}
}

func TestMovecProbesTrapAsIllegalOn68000(t *testing.T) {
	tests := []struct {
		name   string
		opcode uint16
	}{
		{name: "MoveFromControl", opcode: 0x4e7a},
		{name: "MoveToControl", opcode: 0x4e7b},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cpu, ram := newEnvironment(t)
			illegalHandler := uint32(0x4000)
			privHandler := uint32(0x5000)
			startPC := cpu.regs.PC

			cpu.regs.SR &^= srSupervisor

			if err := ram.Write(Long, uint32(XIllegal<<2), illegalHandler); err != nil {
				t.Fatalf("failed to seed illegal vector: %v", err)
			}
			if err := ram.Write(Long, uint32(XPrivViolation<<2), privHandler); err != nil {
				t.Fatalf("failed to seed privilege vector: %v", err)
			}

			if err := ram.Write(Word, startPC, uint32(tt.opcode)); err != nil {
				t.Fatalf("failed to write MOVEC opcode: %v", err)
			}
			if err := ram.Write(Word, startPC+uint32(Word), 0x0001); err != nil {
				t.Fatalf("failed to write MOVEC extension: %v", err)
			}

			if err := cpu.Step(); err != nil {
				t.Fatalf("MOVEC probe failed: %v", err)
			}

			if cpu.regs.PC != illegalHandler {
				t.Fatalf("MOVEC probe should trap to illegal handler, PC=%08x want %08x", cpu.regs.PC, illegalHandler)
			}

			expectedSP := cpu.regs.SSP - exceptionFrameSize
			if cpu.regs.A[7] != expectedSP {
				t.Fatalf("unexpected SP after MOVEC probe: got %08x want %08x", cpu.regs.A[7], expectedSP)
			}

			stackedPC, err := ram.Read(Long, expectedSP+uint32(Word))
			if err != nil {
				t.Fatalf("failed to read stacked PC: %v", err)
			}
			if stackedPC != startPC+uint32(Word) {
				t.Fatalf("MOVEC probe should fault before extension word: stacked PC=%08x want %08x", stackedPC, startPC+uint32(Word))
			}

			if cpu.Cycles() != uint64(exceptionCyclesIllegal) {
				t.Fatalf("unexpected cycles for MOVEC probe: got %d want %d", cpu.Cycles(), exceptionCyclesIllegal)
			}

			if cpu.regs.PC == privHandler {
				t.Fatalf("MOVEC probe should not raise privilege violation")
			}
		})
	}
}
