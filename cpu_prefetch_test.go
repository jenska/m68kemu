package m68kemu

import (
	"bytes"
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
