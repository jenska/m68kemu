package m68kemu

import "testing"

const (
	traceHandler        = 0x3000
	trapHandler         = 0x4000
	interruptHandler    = 0x5000
	traceIllegalHandler = 0x6000
)

// newTraceEnvironment returns a CPU of model m with handlers for the trace,
// TRAP #0, illegal instruction, privilege violation and level 5 autovector
// exceptions, each an RTE, and source assembled at the reset PC $2000.
func newTraceEnvironment(t *testing.T, m Model, sr uint16, source string) (*CPU, *RAM) {
	t.Helper()
	cpu, ram := newEnvironmentFor(t, m)
	for vector, handler := range map[uint32]uint32{
		XTrace: traceHandler, XTrap: trapHandler, autoVectorBase + 5: interruptHandler,
		XIllegal: traceIllegalHandler, XPrivViolation: traceIllegalHandler,
	} {
		ram.Write(Long, vector<<2, handler)
		ram.Write(Word, handler, 0x4e73) // RTE
	}
	load020(t, cpu, ram, source)
	regs := cpu.Registers()
	regs.SR = sr
	cpu.SetRegisters(regs)
	return cpu, ram
}

func TestTraceFramePerModel(t *testing.T) {
	for _, m := range []Model{M68000, M68010, M68020, M68030, M68040} {
		t.Run(m.String(), func(t *testing.T) {
			cpu, ram := newTraceEnvironment(t, m, 0xa700, "MOVEQ #5,D0\nMOVEQ #6,D0\n")
			start := cpu.Cycles()
			step(t, cpu)

			regs := cpu.Registers()
			if regs.PC != traceHandler || regs.D[0] != 5 {
				t.Fatalf("PC = %#x, D0 = %d; want the trace handler after MOVEQ #5", regs.PC, regs.D[0])
			}
			if regs.SR != 0x2700 {
				t.Errorf("SR = %#04x, want $2700 (trace bits cleared)", regs.SR)
			}
			if got := cpu.Cycles() - start; m == M68000 && got != uint64(4+exceptionCyclesTrace) {
				t.Errorf("cycles = %d, want %d", got, 4+exceptionCyclesTrace)
			}
			sp := regs.A[7]
			sr, _ := ram.Read(Word, sp)
			pc, _ := ram.Read(Long, sp+2)
			if sr != 0xa700 || pc != 0x2002 {
				t.Errorf("frame SR = %#04x, PC = %#x; want $a700, $2002", sr, pc)
			}
			switch {
			case m == M68010:
				if fv, _ := ram.Read(Word, sp+6); fv != 0x0024 {
					t.Errorf("format/vector = %#04x, want $0024", fv)
				}
			case m >= M68020:
				fv, _ := ram.Read(Word, sp+6)
				addr, _ := ram.Read(Long, sp+8)
				if fv != 0x2024 || addr != 0x2000 {
					t.Errorf("format/vector = %#04x, address = %#x; want $2024, $2000", fv, addr)
				}
			}

			// RTE is not traced (the handler runs with T clear) and returns
			// to the traced program, whose next instruction traces again.
			step(t, cpu)
			if regs := cpu.Registers(); regs.PC != 0x2002 || regs.SR != 0xa700 {
				t.Fatalf("after RTE PC = %#x, SR = %#04x; want $2002, $a700", regs.PC, regs.SR)
			}
			step(t, cpu)
			if regs := cpu.Registers(); regs.PC != traceHandler || regs.D[0] != 6 {
				t.Fatalf("PC = %#x, D0 = %d; want the trace handler after MOVEQ #6", regs.PC, regs.D[0])
			}
		})
	}
}

func TestTraceAfterTrapRunsTraceHandlerFirst(t *testing.T) {
	cpu, ram := newTraceEnvironment(t, M68000, 0xa700, "TRAP #0\n")
	step(t, cpu)

	regs := cpu.Registers()
	if regs.PC != traceHandler {
		t.Fatalf("PC = %#x, want the trace handler", regs.PC)
	}
	// The trace frame returns to the TRAP handler, in supervisor mode with
	// T clear; the TRAP frame below it returns after the TRAP.
	sr, _ := ram.Read(Word, regs.A[7])
	pc, _ := ram.Read(Long, regs.A[7]+2)
	if sr != 0x2700 || pc != trapHandler {
		t.Errorf("trace frame SR = %#04x, PC = %#x; want $2700, %#x", sr, pc, trapHandler)
	}
	sr, _ = ram.Read(Word, regs.A[7]+6)
	pc, _ = ram.Read(Long, regs.A[7]+8)
	if sr != 0xa700 || pc != 0x2002 {
		t.Errorf("TRAP frame SR = %#04x, PC = %#x; want $a700, $2002", sr, pc)
	}
}

func TestTraceSkipsInstructionsThatDoNotRun(t *testing.T) {
	tests := []struct {
		name   string
		sr     uint16
		source string
	}{
		{"illegal", 0xa700, "ILLEGAL\n"},
		{"privileged", 0x8000, "MOVE #$2700,SR\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cpu, _ := newTraceEnvironment(t, M68000, tt.sr, tt.source)
			step(t, cpu)
			if pc := cpu.Registers().PC; pc != traceIllegalHandler {
				t.Fatalf("PC = %#x, want the exception handler %#x without a trace", pc, traceIllegalHandler)
			}
		})
	}
}

func TestTraceUsesSRAtInstructionStart(t *testing.T) {
	// Clearing T1 still traces the instruction that clears it.
	cpu, _ := newTraceEnvironment(t, M68000, 0xa700, "MOVE #$2700,SR\n")
	step(t, cpu)
	if pc := cpu.Registers().PC; pc != traceHandler {
		t.Fatalf("PC = %#x, want the trace handler", pc)
	}

	// Setting T1 traces only from the next instruction on.
	cpu, _ = newTraceEnvironment(t, M68000, 0x2700, "MOVE #$a700,SR\nNOP\n")
	step(t, cpu)
	if pc := cpu.Registers().PC; pc != 0x2004 {
		t.Fatalf("PC = %#x, want $2004", pc)
	}
	step(t, cpu)
	if pc := cpu.Registers().PC; pc != traceHandler {
		t.Fatalf("PC = %#x, want the trace handler", pc)
	}
}

func TestTraceEndsStop(t *testing.T) {
	cpu, _ := newTraceEnvironment(t, M68000, 0xa700, "STOP #$a700\n")
	step(t, cpu)
	if cpu.stopped {
		t.Fatal("CPU still stopped after a traced STOP")
	}
	if pc := cpu.Registers().PC; pc != traceHandler {
		t.Fatalf("PC = %#x, want the trace handler", pc)
	}
}

func TestTraceBeforePendingInterrupt(t *testing.T) {
	cpu, ram := newTraceEnvironment(t, M68000, 0xa000, "NOP\n")
	if err := cpu.RequestInterrupt(5, AutoVector); err != nil {
		t.Fatal(err)
	}
	step(t, cpu)

	// The interrupt is taken on top of the trace frame, so its handler runs
	// first and returns to the trace handler.
	regs := cpu.Registers()
	if regs.PC != interruptHandler {
		t.Fatalf("PC = %#x, want the interrupt handler", regs.PC)
	}
	if pc, _ := ram.Read(Long, regs.A[7]+2); pc != traceHandler {
		t.Errorf("interrupt frame PC = %#x, want the trace handler", pc)
	}
	if pc, _ := ram.Read(Long, regs.A[7]+8); pc != 0x2002 {
		t.Errorf("trace frame PC = %#x, want $2002", pc)
	}
}

func TestTraceOnChangeOfFlow(t *testing.T) {
	tests := []struct {
		name   string
		source string
		traced bool
	}{
		{"MOVEQ", "MOVEQ #1,D0\n", false},
		{"Bcc not taken", "BEQ.S *+4\n", false}, // Z is clear
		{"BRA", "BRA.S *+4\n", true},
		{"JMP", "JMP $2010\n", true},
		{"ORI to SR", "ORI #$0700,SR\n", true},
		{"MOVE to CCR", "MOVE #0,CCR\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cpu, _ := newTraceEnvironment(t, M68020, 0x6700, tt.source)
			step(t, cpu)
			if got := cpu.Registers().PC == traceHandler; got != tt.traced {
				t.Fatalf("traced = %v, want %v (PC = %#x)", got, tt.traced, cpu.Registers().PC)
			}
		})
	}
}

func TestTraceBitsMaskedByModel(t *testing.T) {
	// The MC68000 has no T0 or M bit: they read as zero and do not trace.
	cpu, _ := newTraceEnvironment(t, M68000, 0x7700, "BRA.S *+4\n")
	if sr := cpu.Registers().SR; sr != 0x2700 {
		t.Fatalf("SR = %#04x, want $2700", sr)
	}
	step(t, cpu)
	if pc := cpu.Registers().PC; pc == traceHandler {
		t.Fatal("MC68000 traced with T0 set")
	}
}
