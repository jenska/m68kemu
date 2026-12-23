package m68kemu_test

import (
	"bytes"
	"errors"
	"testing"

	asm "github.com/jenska/m68kasm"
	m68kemu "github.com/jenska/m68kemu"
	"github.com/jenska/m68kemu/fpu"
)

// stateLoop writes a running sum to $4000-$40FF over and over.
const stateLoop = `
	MOVEQ	#0,D0
start:	LEA	$4000,A0
loop:	ADDQ.L	#3,D0
	MOVE.L	D0,(A0)+
	ROL.L	#1,D0
%s
	CMPA.L	#$4100,A0
	BNE.S	loop
	BRA.S	start
`

// stateFPU adds FPU work to stateLoop.
const stateFPU = `
	FMOVE.L	D0,FP1
	FADD.X	FP1,FP0
	FMUL.X	FP0,FP1
	FMOVE.L	FP0,D2
`

type stateMachine struct {
	name   string
	opts   []m68kemu.Option
	target asm.Target
	body   string
}

var stateMachines = []stateMachine{
	{"MC68000", nil, asm.Target68000, ""},
	{"MC68010", []m68kemu.Option{m68kemu.WithModel(m68kemu.M68010)}, asm.Target68000, ""},
	{"MC68020", []m68kemu.Option{m68kemu.WithModel(m68kemu.M68020)}, asm.Target{CPU: asm.CPU68020}, ""},
	{"MC68030", []m68kemu.Option{m68kemu.WithModel(m68kemu.M68030)}, asm.Target{CPU: asm.CPU68030}, ""},
	{"MC68040", []m68kemu.Option{m68kemu.WithModel(m68kemu.M68040)},
		asm.Target{CPU: asm.CPU68040, Features: asm.FeatFPU}, stateFPU},
	{"MC68020+MC68882", nil, asm.Target{CPU: asm.CPU68020, Features: asm.FeatFPU}, stateFPU},
}

// build returns a CPU of the machine with the loop in RAM, an interrupt
// request queued behind the mask and a scheduler attached.
func (m stateMachine) build(t *testing.T) *m68kemu.CPU {
	t.Helper()
	opts := m.opts
	if m.name == "MC68020+MC68882" {
		opts = []m68kemu.Option{m68kemu.WithModel(m68kemu.M68020),
			m68kemu.WithCoprocessor(1, fpu.New(fpu.MC68882).Coprocessor())}
	}
	code, err := asm.AssembleStringWithOptions(sprintf(stateLoop, m.body), asm.ParseOptions{Target: m.target})
	if err != nil {
		t.Fatal(err)
	}
	ram := m68kemu.NewRAM(0, 0x10000)
	ram.Write(m68kemu.Long, 0, 0x8000)
	ram.Write(m68kemu.Long, 4, 0x2000)
	if err := ram.Load(0x2000, code); err != nil {
		t.Fatal(err)
	}
	cpu, err := m68kemu.NewCPU(m68kemu.NewBus(ram), opts...)
	if err != nil {
		t.Fatal(err)
	}
	cpu.SetScheduler(m68kemu.NewCycleScheduler())
	if err := cpu.RequestInterrupt(3, m68kemu.AutoVector); err != nil {
		t.Fatal(err)
	}
	return cpu
}

func sprintf(format, body string) string {
	return string(bytes.Replace([]byte(format), []byte("%s"), []byte(body), 1))
}

func saveState(t *testing.T, cpu *m68kemu.CPU) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := cpu.SaveState(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func loadState(t *testing.T, cpu *m68kemu.CPU, state []byte) {
	t.Helper()
	if err := cpu.LoadState(bytes.NewReader(state)); err != nil {
		t.Fatal(err)
	}
}

func runSteps(t *testing.T, cpu *m68kemu.CPU, n int) {
	t.Helper()
	for range n {
		if err := cpu.Step(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSaveStateContinuesIdentically(t *testing.T) {
	for _, m := range stateMachines {
		t.Run(m.name, func(t *testing.T) {
			cpu := m.build(t)
			runSteps(t, cpu, 37)
			saved := saveState(t, cpu)
			runSteps(t, cpu, 500)
			want := saveState(t, cpu)
			wantRegs, wantCycles := cpu.Registers(), cpu.Cycles()

			check := func(label string, c *m68kemu.CPU) {
				t.Helper()
				loadState(t, c, saved)
				runSteps(t, c, 500)
				if c.Registers() != wantRegs || c.Cycles() != wantCycles {
					t.Fatalf("%s: registers %+v at cycle %d, want %+v at cycle %d",
						label, c.Registers(), c.Cycles(), wantRegs, wantCycles)
				}
				if got := saveState(t, c); !bytes.Equal(got, want) {
					t.Fatalf("%s: the state after 500 steps differs", label)
				}
			}
			check("same CPU", cpu)
			check("new CPU", m.build(t))
		})
	}
}

func TestSaveStateKeepsStopAndHalt(t *testing.T) {
	newCPU := func(words ...uint16) *m68kemu.CPU {
		ram := m68kemu.NewRAM(0, 0x10000)
		ram.Write(m68kemu.Long, 0, 0x8001) // odd: an address error halts
		ram.Write(m68kemu.Long, 4, 0x2000)
		for i, w := range words {
			ram.Write(m68kemu.Word, 0x2000+2*uint32(i), uint32(w))
		}
		cpu, err := m68kemu.NewCPU(m68kemu.NewBus(ram))
		if err != nil {
			t.Fatal(err)
		}
		return cpu
	}
	stoppedCPU := newCPU(0x4e72, 0x2700) // STOP #$2700
	runSteps(t, stoppedCPU, 1)
	stopped := saveState(t, stoppedCPU)

	haltedCPU := newCPU(0x2038, 0x2001) // MOVE.L $2001,D0
	if err := haltedCPU.Step(); !errors.Is(err, m68kemu.ErrHalted) {
		t.Fatalf("Step = %v, want ErrHalted", err)
	}
	halted := saveState(t, haltedCPU)

	cpu := newCPU()
	loadState(t, cpu, stopped)
	if cpu.Halted() {
		t.Fatal("halted after loading a stopped state")
	}
	// A running CPU would execute the zero word at $2004.
	runSteps(t, cpu, 1)
	if pc := cpu.Registers().PC; pc != 0x2004 {
		t.Fatalf("PC = %#x after a step, want the CPU still stopped at $2004", pc)
	}

	loadState(t, cpu, halted)
	if !cpu.Halted() {
		t.Fatal("not halted after loading a halted state")
	}
	if err := cpu.Step(); !errors.Is(err, m68kemu.ErrHalted) {
		t.Fatalf("Step = %v, want ErrHalted", err)
	}
}

func TestLoadStateDropsSchedulerEvents(t *testing.T) {
	cpu := stateMachines[0].build(t)
	scheduler := cpu.Scheduler()
	runSteps(t, cpu, 10)
	now := scheduler.Now()
	saved := saveState(t, cpu)

	fired := false
	scheduler.ScheduleAfter(1, func(uint64) { fired = true })
	runSteps(t, cpu, 10)
	loadState(t, cpu, saved)
	if scheduler.Now() != now {
		t.Fatalf("scheduler time = %d, want %d", scheduler.Now(), now)
	}
	fired = false
	scheduler.ScheduleAfter(1000, func(uint64) { fired = true })
	if err := cpu.RunCycles(100); err != nil {
		t.Fatal(err)
	}
	if fired {
		t.Fatal("an event scheduled after the load ran too early")
	}
	if err := cpu.RunCycles(1000); err != nil {
		t.Fatal(err)
	}
	if !fired {
		t.Fatal("an event scheduled after the load did not run")
	}
}

func TestLoadStateRejectsOtherMachines(t *testing.T) {
	saved := saveState(t, stateMachines[0].build(t))

	newCPU := func(devices ...m68kemu.Device) *m68kemu.CPU {
		ram := m68kemu.NewRAM(0, 0x10000)
		ram.Write(m68kemu.Long, 0, 0x8000)
		ram.Write(m68kemu.Long, 4, 0x2000)
		cpu, err := m68kemu.NewCPU(m68kemu.NewBus(append([]m68kemu.Device{ram}, devices...)...))
		if err != nil {
			t.Fatal(err)
		}
		return cpu
	}
	tests := []struct {
		name string
		cpu  *m68kemu.CPU
	}{
		{"model", stateMachines[1].build(t)},
		{"device count", newCPU(m68kemu.NewROM(0x20000, make([]byte, 16)))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := saveState(t, tt.cpu)
			if err := tt.cpu.LoadState(bytes.NewReader(saved)); !errors.Is(err, m68kemu.ErrStateMismatch) {
				t.Fatalf("LoadState = %v, want ErrStateMismatch", err)
			}
			if !bytes.Equal(saveState(t, tt.cpu), before) {
				t.Fatal("a failed LoadState changed the CPU")
			}
		})
	}
}

func TestLoadStateRollsBackDevices(t *testing.T) {
	// Two RAMs: the first loads, the second has another size, so the load
	// fails and the first must get its contents back.
	build := func(secondSize uint32) (*m68kemu.CPU, *m68kemu.RAM) {
		low := m68kemu.NewRAM(0, 0x10000)
		low.Write(m68kemu.Long, 0, 0x8000)
		low.Write(m68kemu.Long, 4, 0x2000)
		cpu, err := m68kemu.NewCPU(m68kemu.NewBus(low, m68kemu.NewRAM(0x20000, secondSize)))
		if err != nil {
			t.Fatal(err)
		}
		return cpu, low
	}
	source, sourceRAM := build(0x100)
	sourceRAM.Write(m68kemu.Long, 0x4000, 0x11111111)
	saved := saveState(t, source)

	cpu, low := build(0x200)
	low.Write(m68kemu.Long, 0x4000, 0x22222222)
	before := saveState(t, cpu)
	if err := cpu.LoadState(bytes.NewReader(saved)); !errors.Is(err, m68kemu.ErrStateMismatch) {
		t.Fatalf("LoadState = %v, want ErrStateMismatch", err)
	}
	if v, _ := low.Read(m68kemu.Long, 0x4000); v != 0x22222222 {
		t.Fatalf("first RAM holds %#x after a failed load, want its old contents", v)
	}
	if !bytes.Equal(saveState(t, cpu), before) {
		t.Fatal("a failed LoadState changed the CPU")
	}
}

func TestLoadStateRejectsCorruptData(t *testing.T) {
	cpu := stateMachines[0].build(t)
	saved := saveState(t, cpu)
	before := saveState(t, cpu)
	// The format version follows the tag, a 4-byte length and "m68kemu.CPU".
	const versionAt = 4 + len("m68kemu.CPU")
	newer := bytes.Clone(saved)
	newer[versionAt]++
	tests := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"truncated", saved[:len(saved)/2]},
		{"trailing byte", append(bytes.Clone(saved), 0)},
		{"unknown version", newer},
	}
	for _, tt := range tests {
		if err := cpu.LoadState(bytes.NewReader(tt.data)); !errors.Is(err, m68kemu.ErrStateCorrupt) {
			t.Errorf("LoadState(%s) = %v, want ErrStateCorrupt", tt.name, err)
		}
	}
	if !bytes.Equal(saveState(t, cpu), before) {
		t.Fatal("a failed LoadState changed the CPU")
	}
}
