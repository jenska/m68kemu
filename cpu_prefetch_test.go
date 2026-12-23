package m68kemu

import (
	"bytes"
	"fmt"
	"slices"
	"testing"
)

// prefetchProgram writes MOVEQ #1,D0 over the instruction right after the
// write, which the MC68000 has prefetched, and later branches back to it.
const prefetchProgram = `
	ORG	$2000
	MOVE.W	#$7001,next
next:	MOVEQ	#2,D0
	BRA.S	next
`

func newPrefetchCPU(t *testing.T, m Model) *CPU {
	t.Helper()
	cpu, ram := newEnvironmentFor(t, m)
	load020(t, cpu, ram, prefetchProgram)
	return cpu
}

func expectD0(t *testing.T, cpu *CPU, want uint32, why string) {
	t.Helper()
	if d0 := cpu.Registers().D[0]; d0 != want {
		t.Fatalf("D0 = %d, want %d: %s", d0, want, why)
	}
}

func TestPrefetchHidesWriteToNextInstruction(t *testing.T) {
	for _, traced := range []bool{false, true} {
		cpu := newPrefetchCPU(t, M68000)
		var traces []TraceInfo
		if traced {
			cpu.SetHooks(Hooks{Trace: func(info TraceInfo) { traces = append(traces, info) }})
		}
		step(t, cpu)
		step(t, cpu)
		expectD0(t, cpu, 2, "the MC68000 runs the word it prefetched before the write")
		step(t, cpu) // BRA.S next empties the queue
		step(t, cpu)
		expectD0(t, cpu, 1, "after a branch the MC68000 fetches the new word")
		if traced {
			// The trace shows the words that ran: the old MOVEQ #2 first.
			if len(traces) != 4 {
				t.Fatalf("%d traces, want 4", len(traces))
			}
			if n := traces[1].PC - traces[0].PC; uint32(len(traces[0].Bytes)) != n {
				t.Errorf("MOVE trace has %d bytes, want %d", len(traces[0].Bytes), n)
			}
			for i, want := range map[int][]byte{1: {0x70, 0x02}, 2: {0x60, 0xfc}, 3: {0x70, 0x01}} {
				if !bytes.Equal(traces[i].Bytes, want) {
					t.Errorf("trace %d bytes = % x, want % x", i, traces[i].Bytes, want)
				}
			}
		}
	}
}

func TestLaterModelsSeeWriteToNextInstruction(t *testing.T) {
	cpu := newPrefetchCPU(t, M68020)
	step(t, cpu)
	step(t, cpu)
	expectD0(t, cpu, 1, "only the MC68000 prefetch is modelled")
}

func TestPrefetchSeesWriteTwoWordsAhead(t *testing.T) {
	cpu, ram := newEnvironmentFor(t, M68000)
	load020(t, cpu, ram, "\tORG $2000\n\tMOVE.W #$7001,after\n\tNOP\nafter:\tMOVEQ #2,D0\n")
	for range 3 {
		step(t, cpu)
	}
	expectD0(t, cpu, 1, "the word after the next instruction is fetched after the write")
}

func TestPrefetchEmptiedBySetPC(t *testing.T) {
	cpu := newPrefetchCPU(t, M68000)
	step(t, cpu)
	cpu.SetPC(cpu.Registers().PC)
	step(t, cpu)
	expectD0(t, cpu, 1, "SetPC empties the queue")
}

func TestPrefetchInSaveState(t *testing.T) {
	cpu := newPrefetchCPU(t, M68000)
	step(t, cpu)
	var buf bytes.Buffer
	if err := cpu.SaveState(&buf); err != nil {
		t.Fatal(err)
	}
	other, _ := newEnvironmentFor(t, M68000)
	if err := other.LoadState(&buf); err != nil {
		t.Fatal(err)
	}
	step(t, other)
	expectD0(t, other, 2, "the loaded queue holds the old word")
}

func TestPrefetchPastEndOfMemory(t *testing.T) {
	// The last word of RAM is a branch; prefetching the word after it fails
	// without a fault, since the CPU never uses it.
	cpu, ram := newEnvironmentFor(t, M68000)
	ram.Write(Word, 0xfffe, 0x60fe) // BRA.S *
	cpu.SetPC(0xfffe)
	for range 3 {
		step(t, cpu)
	}
	if pc := cpu.Registers().PC; pc != 0xfffe {
		t.Fatalf("PC = %#x, want $fffe", pc)
	}
}

// runD0 assembles source at $2000, steps it n times on model m and returns
// D0.
func runD0(t *testing.T, m Model, source string, n int) uint32 {
	t.Helper()
	cpu, ram := newEnvironmentFor(t, m)
	load020(t, cpu, ram, "\tORG $2000\n"+source)
	for range n {
		step(t, cpu)
	}
	return cpu.Registers().D[0]
}

func TestPrefetchAheadHidesWriteTwoAhead(t *testing.T) {
	// These instructions fetch the word two ahead before they write it, so
	// the MC68000 runs the old MOVEQ #1; later models see MOVEQ #2.
	for name, source := range map[string]string{
		"ADDQ.W #1,(A0)":     "\tLEA after,A0\n\tADDQ.W #1,(A0)\n",
		"MOVE.W #,-(A0)":     "\tLEA after+2,A0\n\tMOVE.W #$7002,-(A0)\n",
		"ADDX.W -(A1),-(A0)": "\tLEA one+2,A1\n\tLEA after+2,A0\n\tADDX.W -(A1),-(A0)\n",
	} {
		program := source + "\tNOP\nafter:\tMOVEQ #1,D0\n\tBRA.S *\none:\tDC.W 1\n"
		if d0 := runD0(t, M68000, program, 5); d0 != 1 {
			t.Errorf("%s: MC68000 D0 = %d, want 1: the word was prefetched before the write", name, d0)
		}
		if d0 := runD0(t, M68020, program, 5); d0 != 2 {
			t.Errorf("%s: MC68020 D0 = %d, want 2", name, d0)
		}
	}
}

func TestPrefetchBetweenADDXLongWrites(t *testing.T) {
	// ADDX.L -(A1),-(A0) writes the low word of its result, prefetches the
	// word two ahead and writes the high word: the prefetch sees the low
	// word but not the high one.
	for _, c := range []struct {
		name   string
		dst    string // A0 before the predecrement
		add    uint32
		wantD0 uint32
	}{
		{"low word", "after+2", 1, 2},
		{"high word", "after+4", 0x10000, 1},
	} {
		program := fmt.Sprintf(`	LEA	src+4,A1
	LEA	%s,A0
	ADDX.L	-(A1),-(A0)
	NOP
after:	MOVEQ	#1,D0
	NOP
	BRA.S	*
src:	DC.L	%d
`, c.dst, c.add)
		if d0 := runD0(t, M68000, program, 5); d0 != c.wantD0 {
			t.Errorf("%s: D0 = %d, want %d", c.name, d0, c.wantD0)
		}
	}
}

func TestLateMoveSeesWriteToNextInstruction(t *testing.T) {
	// MOVE from memory to an absolute long address writes before it fetches
	// the next opcode; MOVE from a register or immediate data does not.
	for _, c := range []struct {
		name   string
		move   string
		wantD0 uint32
	}{
		{"MOVE.W (A1),xxx.L", "\tDC.W $33d1\n\tDC.L next\n", 2},
		{"MOVE.W D1,xxx.L", "\tDC.W $33c1\n\tDC.L next\n", 1},
		{"MOVE.W #,xxx.L", "\tDC.W $33fc,$7002\n\tDC.L next\n", 1},
		{"MOVE.B 1(A1),xxx.L", "\tDC.W $13e9,1\n\tDC.L next+1\n", 2},
	} {
		program := "\tLEA val,A1\n\tMOVE.W (A1),D1\n" + c.move + "next:\tMOVEQ #1,D0\n\tBRA.S *\nval:\tDC.W $7002\n"
		if d0 := runD0(t, M68000, program, 4); d0 != c.wantD0 {
			t.Errorf("%s: D0 = %d, want %d", c.name, d0, c.wantD0)
		}
	}
}

func TestPrefetchAheadOrderOnBus(t *testing.T) {
	// ADDQ.W #1,(A0) at $2004 prefetches the next opcode, reads its operand,
	// prefetches the word two ahead and writes. The NOP after it takes that
	// word from the queue without reading it again.
	cpu, ram := newEnvironmentFor(t, M68000)
	load020(t, cpu, ram, "\tORG $2000\n\tMOVEA.W #$3000,A0\n\tADDQ.W #1,(A0)\n\tNOP\n\tNOP\n")
	step(t, cpu)
	var accesses []BusAccessInfo
	cpu.SetHooks(Hooks{Bus: func(info BusAccessInfo) { accesses = append(accesses, info) }})
	step(t, cpu)
	step(t, cpu)
	type access struct {
		address uint32
		write   bool
	}
	want := []access{{0x2006, false}, {0x3000, false}, {0x2008, false}, {0x3000, true}}
	var got []access
	for _, a := range accesses {
		got = append(got, access{a.Address, a.Write})
	}
	if !slices.Equal(got, want) {
		t.Errorf("bus accesses = %+v, want %+v", got, want)
	}
}

func TestPrefetchAheadInSaveState(t *testing.T) {
	cpu, ram := newEnvironmentFor(t, M68000)
	load020(t, cpu, ram, "\tORG $2000\n\tLEA after,A0\n\tADDQ.W #1,(A0)\n\tNOP\nafter:\tMOVEQ #1,D0\n")
	step(t, cpu)
	step(t, cpu)
	var buf bytes.Buffer
	if err := cpu.SaveState(&buf); err != nil {
		t.Fatal(err)
	}
	other, _ := newEnvironmentFor(t, M68000)
	if err := other.LoadState(&buf); err != nil {
		t.Fatal(err)
	}
	step(t, other)
	step(t, other)
	expectD0(t, other, 1, "the loaded queue holds the word fetched before the write")
}

func TestPrefetchOrderOf(t *testing.T) {
	for _, c := range []struct {
		ir   uint16
		name string
		want prefetchOrder
	}{
		{0x3080, "MOVE.W D0,(A0)", prefetchAfterWrites},
		{0x3100, "MOVE.W D0,-(A0)", prefetchBeforeWrites},
		{0x2128, "MOVE.L d(A0),-(A0)", prefetchBeforeWrites},
		{0x23d1, "MOVE.L (A1),xxx.L", prefetchAfterLateWrites},
		{0x23c1, "MOVE.L D1,xxx.L", prefetchAfterWrites},
		{0x23fc, "MOVE.L #,xxx.L", prefetchAfterWrites},
		{0x31d1, "MOVE.W (A1),xxx.W", prefetchAfterWrites},
		{0x5250, "ADDQ.W #1,(A0)", prefetchBeforeWrites},
		{0x5240, "ADDQ.W #1,D0", prefetchAfterWrites},
		{0x50d0, "ST (A0)", prefetchBeforeWrites},
		{0x51c8, "DBF D0", prefetchAfterWrites},
		{0x0650, "ADDI.W #,(A0)", prefetchBeforeWrites},
		{0x0c50, "CMPI.W #,(A0)", prefetchAfterWrites},
		{0x08d0, "BSET #,(A0)", prefetchBeforeWrites},
		{0x0810, "BTST #,(A0)", prefetchAfterWrites},
		{0x0150, "BCHG D0,(A0)", prefetchBeforeWrites},
		{0x0188, "MOVEP.W D0,d(A0)", prefetchAfterWrites},
		{0x4250, "CLR.W (A0)", prefetchBeforeWrites},
		{0x40d0, "MOVE SR,(A0)", prefetchBeforeWrites},
		{0x4810, "NBCD (A0)", prefetchBeforeWrites},
		{0x4850, "PEA (A0)", prefetchBeforeWrites},
		{0x4878, "PEA xxx.W", prefetchAfterWrites},
		{0x4879, "PEA xxx.L", prefetchAfterWrites},
		{0x487a, "PEA d(PC)", prefetchBeforeWrites},
		{0x4ad0, "TAS (A0)", prefetchAfterWrites},
		{0x4890, "MOVEM.W regs,(A0)", prefetchAfterWrites},
		{0x4e50, "LINK A0", prefetchAfterWrites},
		{0xd150, "ADD.W D0,(A0)", prefetchBeforeWrites},
		{0xd050, "ADD.W (A0),D0", prefetchAfterWrites},
		{0xd148, "ADDX.W -(A0),-(A0)", prefetchBeforeWrites},
		{0xd188, "ADDX.L -(A0),-(A0)", prefetchBetweenWrites},
		{0x9188, "SUBX.L -(A0),-(A0)", prefetchBetweenWrites},
		{0xd180, "ADDX.L D0,D0", prefetchAfterWrites},
		{0xd1d0, "ADDA.L (A0),A0", prefetchAfterWrites},
		{0xc108, "ABCD -(A0),-(A0)", prefetchBeforeWrites},
		{0xc150, "AND.W D0,(A0)", prefetchBeforeWrites},
		{0xc148, "EXG A0,A0", prefetchAfterWrites},
		{0x8150, "OR.W D0,(A0)", prefetchBeforeWrites},
		{0xb150, "EOR.W D0,(A0)", prefetchBeforeWrites},
		{0xb148, "CMPM.W (A0)+,(A0)+", prefetchAfterWrites},
		{0xe0d0, "ASR (A0)", prefetchBeforeWrites},
		{0xe048, "LSR.W #8,D0", prefetchAfterWrites},
	} {
		if got := prefetchOrderOf(c.ir); got != c.want {
			t.Errorf("%04x %s: order %d, want %d", c.ir, c.name, got, c.want)
		}
	}
}
