package m68kemu

import (
	"bytes"
	"testing"

	asm "github.com/jenska/m68kasm"
)

// loopProgram copies ten words from $4000 to $5000 with a DBcc loop.
const loopProgram = `
	ORG	$2000
	LEA	$4000,A0
	LEA	$5000,A1
	MOVEQ	#9,D0
loop:	MOVE.W	(A0)+,(A1)+
	%s	D0,loop
done:	NOP
`

const doneLabel = "done"

// newLoopCPU returns a CPU of model m with loopProgram, using dbcc as the
// loop's DBcc, and the words of data at $4000. It runs the three setup
// instructions and returns the address of done.
func newLoopCPU(t *testing.T, m Model, dbcc string, data ...uint16) (*CPU, *RAM, uint32) {
	t.Helper()
	cpu, ram := newEnvironmentFor(t, m)
	source := string(bytes.Replace([]byte(loopProgram), []byte("%s"), []byte(dbcc), 1))
	result, err := asm.AssembleDetailedWithOptions(bytes.NewReader([]byte(source)),
		asm.ParseOptions{Target: asm.Target{CPU: asm.CPU68020}})
	if err != nil {
		t.Fatal(err)
	}
	if err := ram.Load(result.Origin, result.Bytes); err != nil {
		t.Fatal(err)
	}
	for i, w := range data {
		ram.Write(Word, 0x4000+2*uint32(i), uint32(w))
	}
	for range 3 {
		step(t, cpu)
	}
	if pc := cpu.Registers().PC; pc != result.Labels["loop"] {
		t.Fatalf("PC = %#x after the setup, want the loop at %#x", pc, result.Labels["loop"])
	}
	return cpu, ram, result.Labels[doneLabel]
}

// runTo steps the CPU until PC is at and returns the cycles it took.
func runTo(t *testing.T, cpu *CPU, at uint32) uint64 {
	t.Helper()
	start := cpu.Cycles()
	for i := 0; cpu.Registers().PC != at; i++ {
		if i > 1000 {
			t.Fatalf("PC %#x never reached", at)
		}
		step(t, cpu)
	}
	return cpu.Cycles() - start
}

func ones(n int) []uint16 {
	data := make([]uint16, n)
	for i := range data {
		data[i] = uint16(i + 1)
	}
	return data
}

func TestLoopModeTiming(t *testing.T) {
	// The first MOVE and DBRA run normally (12 + 10). The DBRA enters loop
	// mode; eight pairs continue the loop (14 each, table 9-3) and the last
	// ends it with the count expired (18).
	cpu, ram, done := newLoopCPU(t, M68010, "DBRA", ones(10)...)
	fetches := 0
	cpu.SetHooks(Hooks{Bus: func(info BusAccessInfo) {
		if info.InstructionFetch {
			fetches++
		}
	}})
	if got := runTo(t, cpu, done); got != 22+8*14+18 {
		t.Errorf("loop took %d cycles, want %d", got, 22+8*14+18)
	}
	// MOVE, DBRA and its displacement once; nothing in loop mode.
	if fetches != 3 {
		t.Errorf("%d instruction fetches, want 3", fetches)
	}
	for i := range 10 {
		if v, _ := ram.Read(Word, 0x5000+2*uint32(i)); v != uint32(i+1) {
			t.Fatalf("word %d = %d, want %d", i, v, i+1)
		}
	}
	if cpu.loop.active {
		t.Error("still in loop mode after the loop")
	}
}

func TestLoopModeEndsOnCondition(t *testing.T) {
	// DBEQ ends at the zero word: the first pair runs normally (22), three
	// continue (14 each) and the fourth ends with cc true (20).
	cpu, _, done := newLoopCPU(t, M68010, "DBEQ", 1, 2, 3, 4, 0, 6)
	if got := runTo(t, cpu, done); got != 22+3*14+20 {
		t.Errorf("loop took %d cycles, want %d", got, 22+3*14+20)
	}
	if d0 := uint16(cpu.Registers().D[0]); d0 != 5 {
		t.Errorf("D0 = %d, want 5", d0)
	}
}

func TestNoLoopModeOnMC68000(t *testing.T) {
	cpu, _, done := newLoopCPU(t, M68000, "DBRA", ones(10)...)
	// MOVE 12 and DBRA 10 per iteration, the last DBRA 14.
	if got := runTo(t, cpu, done); got != 10*12+9*10+14 {
		t.Errorf("loop took %d cycles, want %d", got, 10*12+9*10+14)
	}
}

func TestLoopModeTakesInterruptsAfterDBcc(t *testing.T) {
	cpu, ram, done := newLoopCPU(t, M68010, "DBRA", ones(10)...)
	ram.Write(Long, (autoVectorBase+5)<<2, 0x3000)
	ram.Write(Word, 0x3000, 0x4e73) // RTE
	regs := cpu.Registers()
	regs.SR = 0x2000
	cpu.SetRegisters(regs)
	loop := regs.PC

	step(t, cpu) // MOVE
	step(t, cpu) // DBRA: loop mode
	if !cpu.loop.active {
		t.Fatal("not in loop mode")
	}
	if err := cpu.RequestInterrupt(5, AutoVector); err != nil {
		t.Fatal(err)
	}
	step(t, cpu) // the looped MOVE
	if pc := cpu.Registers().PC; pc != loop+2 {
		t.Fatalf("PC = %#x after the looped MOVE, want the DBRA: no interrupt yet", pc)
	}
	step(t, cpu) // DBRA, then the interrupt
	if pc := cpu.Registers().PC; pc != 0x3000 {
		t.Fatalf("PC = %#x after the DBRA, want the interrupt handler", pc)
	}
	runTo(t, cpu, done)
	for i := range 10 {
		if v, _ := ram.Read(Word, 0x5000+2*uint32(i)); v != uint32(i+1) {
			t.Fatalf("word %d = %d, want %d", i, v, i+1)
		}
	}
}

func TestLoopModeKeepsLoopedInstruction(t *testing.T) {
	// A write over the looped instruction does not change it in loop mode.
	cpu, ram, done := newLoopCPU(t, M68010, "DBRA", ones(10)...)
	loop := cpu.Registers().PC
	step(t, cpu)
	step(t, cpu)
	ram.Write(Word, loop, 0x4e71) // NOP
	runTo(t, cpu, done)
	if v, _ := ram.Read(Word, 0x5000+18); v != 10 {
		t.Fatalf("last word = %d, want 10: the loop kept the MOVE", v)
	}
}

func TestLoopModeNotWhileTracing(t *testing.T) {
	cpu, ram, done := newLoopCPU(t, M68010, "DBRA", ones(10)...)
	ram.Write(Long, XTrace<<2, 0x3000)
	ram.Write(Word, 0x3000, 0x4e73) // RTE
	regs := cpu.Registers()
	regs.SR = 0xa700
	cpu.SetRegisters(regs)
	for i := 0; cpu.Registers().PC != done; i++ {
		if i > 1000 {
			t.Fatal("loop did not end")
		}
		step(t, cpu)
		if cpu.loop.active {
			t.Fatal("loop mode while tracing")
		}
	}
}

func TestLoopModeInSaveState(t *testing.T) {
	cpu, _, done := newLoopCPU(t, M68010, "DBRA", ones(10)...)
	step(t, cpu)
	step(t, cpu)
	var buf bytes.Buffer
	if err := cpu.SaveState(&buf); err != nil {
		t.Fatal(err)
	}
	want := runTo(t, cpu, done)

	other, _ := newEnvironmentFor(t, M68010)
	if err := other.LoadState(&buf); err != nil {
		t.Fatal(err)
	}
	if !other.loop.active {
		t.Fatal("loop mode not restored")
	}
	if got := runTo(t, other, done); got != want {
		t.Fatalf("after loading, the loop took %d cycles, want %d", got, want)
	}
}

func TestLoopTimes(t *testing.T) {
	tests := []struct {
		source string
		want   [3]uint32
		ok     bool
	}{
		{"MOVE.B D0,(A1)+", [3]uint32{10, 18, 16}, true},
		{"MOVE.W A0,(A1)", [3]uint32{10, 18, 16}, true},
		{"MOVE.L D0,(A1)", [3]uint32{14, 20, 18}, true},
		{"MOVE.W D0,-(A1)", [3]uint32{}, false},
		{"MOVE.W (A0)+,-(A1)", [3]uint32{16, 22, 20}, true},
		{"MOVE.L -(A0),-(A1)", [3]uint32{26, 32, 28}, true},
		{"MOVE.W (A0),D1", [3]uint32{}, false},
		{"ADD.W (A0)+,D1", [3]uint32{16, 22, 20}, true},
		{"ADD.L (A0)+,D1", [3]uint32{22, 28, 26}, true},
		{"SUB.L (A0)+,D1", [3]uint32{20, 26, 24}, true},
		{"ADD.L D1,-(A0)", [3]uint32{26, 32, 30}, true},
		{"EOR.W D1,(A0)", [3]uint32{16, 22, 20}, true},
		{"CMP.B (A0)+,D1", [3]uint32{12, 18, 16}, true},
		{"CMPA.L (A0)+,A1", [3]uint32{18, 24, 20}, true},
		{"SUBA.W -(A0),A1", [3]uint32{20, 26, 24}, true},
		{"ADDA.L (A0),A1", [3]uint32{22, 28, 26}, true},
		{"CMPM.L (A0)+,(A1)+", [3]uint32{24, 30, 26}, true},
		{"ADDX.W -(A0),-(A1)", [3]uint32{22, 28, 26}, true},
		{"SUBX.L -(A0),-(A1)", [3]uint32{32, 38, 36}, true},
		{"ABCD -(A0),-(A1)", [3]uint32{24, 30, 28}, true},
		{"ADDX.W D0,D1", [3]uint32{}, false},
		{"CLR.W -(A0)", [3]uint32{12, 20, 18}, true},
		{"CLR.L (A0)+", [3]uint32{14, 22, 20}, true},
		{"NEG.L (A0)", [3]uint32{24, 30, 28}, true},
		{"TST.L -(A0)", [3]uint32{20, 26, 22}, true},
		{"NBCD (A0)+", [3]uint32{18, 24, 22}, true},
		{"ASL.W (A0)", [3]uint32{18, 24, 22}, true},
		{"ROXR.W -(A0)", [3]uint32{20, 26, 24}, true},
		{"ADDQ.W #1,(A0)+", [3]uint32{}, false},
		{"MULU (A0),D1", [3]uint32{}, false},
		{"EXG D0,D1", [3]uint32{}, false},
		{"MOVE.W (A0),SR", [3]uint32{}, false},
		{"TAS (A0)", [3]uint32{}, false},
	}
	for _, tt := range tests {
		code, err := asm.AssembleStringWithOptions(tt.source+"\n", asm.ParseOptions{Target: asm.Target68000})
		if err != nil {
			t.Fatalf("%s: %v", tt.source, err)
		}
		opcode := uint16(code[0])<<8 | uint16(code[1])
		got, ok := loopTimes(opcode)
		if ok != tt.ok || got != tt.want {
			t.Errorf("%s ($%04x): loopTimes = %v, %v; want %v, %v", tt.source, opcode, got, ok, tt.want, tt.ok)
		}
	}
}
