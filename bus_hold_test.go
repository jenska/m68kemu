package m68kemu

import (
	"bytes"
	"testing"
)

// blitterDevice takes the bus for hold cycles when its register is written,
// as a blitter does when the CPU starts it.
type blitterDevice struct {
	bus  *Bus
	hold uint64
}

func (*blitterDevice) AddressRange() (uint32, uint32)    { return 0x900000, 0x90003f }
func (*blitterDevice) Read(Size, uint32) (uint32, error) { return 0, nil }
func (d *blitterDevice) Write(Size, uint32, uint32) error {
	d.bus.Hold(d.hold)
	return nil
}
func (*blitterDevice) Reset() {}

// stepCycles runs one Step and returns the cycles it took.
func stepCycles(t *testing.T, cpu *CPU) uint64 {
	t.Helper()
	before := cpu.cycles
	if err := cpu.Step(); err != nil {
		t.Fatalf("Step() = %v", err)
	}
	return cpu.cycles - before
}

func loadCode(t *testing.T, ram *RAM, source string) {
	t.Helper()
	if err := ram.Load(0x2000, assemble(t, source)); err != nil {
		t.Fatal(err)
	}
}

func TestHoldFromDeviceWrite(t *testing.T) {
	dev := &blitterDevice{hold: 100}
	cpu, ram := newEnvironmentFor(t, M68000, dev)
	dev.bus = cpu.bus
	loadCode(t, ram, "MOVE.W D0,(A0)\nNOP\nNOP")
	cpu.regs.A[0] = 0x900000
	move := uint64(cpu.ops.cycles[0x3080])

	if got := stepCycles(t, cpu); got != move {
		t.Errorf("MOVE.W D0,(A0) took %d cycles, want %d", got, move)
	}
	// The hold starts where the write lands, at the end of the MOVE, so the
	// NOP waits for it.
	if got := stepCycles(t, cpu); got != 100+4 {
		t.Errorf("NOP after the hold took %d cycles, want %d", got, 100+4)
	}
	if got := stepCycles(t, cpu); got != 4 {
		t.Errorf("next instruction took %d cycles, want 4: the bus is free", got)
	}
}

func TestHoldsQueue(t *testing.T) {
	cpu, ram := newEnvironmentFor(t, M68000)
	loadCode(t, ram, "NOP")
	cpu.bus.Hold(50)
	cpu.bus.Hold(30)
	cpu.bus.Hold(0) // nothing
	if got := stepCycles(t, cpu); got != 50+30+4 {
		t.Errorf("NOP took %d cycles, want %d", got, 50+30+4)
	}
}

func TestHoldDelaysInterruptAndPassesWithStop(t *testing.T) {
	cpu, ram := newEnvironmentFor(t, M68000)
	ram.Write(Long, 64<<2, 0x3000)
	loadCode(t, ram, "STOP #$2000")
	scheduler := NewCycleScheduler()
	cpu.SetScheduler(scheduler)
	if err := cpu.Step(); err != nil || !cpu.stopped {
		t.Fatalf("STOP: Step() = %v, stopped = %v", err, cpu.stopped)
	}

	var holdStart, taken uint64
	cpu.SetHooks(Hooks{Interrupt: func(InterruptInfo) { taken = cpu.Cycles() }})
	scheduler.ScheduleAfter(10, func(uint64) {
		holdStart = cpu.Cycles()
		cpu.bus.Hold(200)
	})
	// A vectored interrupt, so no E clock wait, in the middle of the hold.
	scheduler.ScheduleAfter(50, func(uint64) { cpu.RequestInterrupt(4, 64) })
	if err := cpu.RunCycles(400); err != nil {
		t.Fatal(err)
	}
	if cpu.regs.PC < 0x3000 {
		t.Fatalf("PC = %08x, want the handler at 00003000", cpu.regs.PC)
	}
	if want := holdStart + 200 + uint64(exceptionCyclesInterrupt); taken != want {
		t.Errorf("interrupt done at cycle %d, want %d: the hold ends at %d", taken, want, holdStart+200)
	}
}

func TestEventDuringHoldSeesItsTime(t *testing.T) {
	cpu, ram := newEnvironmentFor(t, M68000)
	loadCode(t, ram, "NOP")
	scheduler := NewCycleScheduler()
	cpu.SetScheduler(scheduler)
	start := cpu.cycles

	var seen uint64
	scheduler.ScheduleAfter(300, func(uint64) {
		seen = cpu.Cycles()
		cpu.bus.Hold(100) // starts when the first hold ends
	})
	cpu.bus.Hold(1000)
	if got := stepCycles(t, cpu); got != 1000+100+4 {
		t.Errorf("NOP took %d cycles, want %d", got, 1000+100+4)
	}
	if seen != start+300 {
		t.Errorf("event saw cycle %d, want %d", seen, start+300)
	}
}

func TestHoldSurvivesSaveState(t *testing.T) {
	cpu, ram := newEnvironmentFor(t, M68000)
	loadCode(t, ram, "NOP")
	cpu.bus.Hold(500)
	var saved bytes.Buffer
	if err := cpu.SaveState(&saved); err != nil {
		t.Fatal(err)
	}

	restored, _ := newEnvironmentFor(t, M68000)
	if err := restored.LoadState(bytes.NewReader(saved.Bytes())); err != nil {
		t.Fatalf("LoadState = %v", err)
	}
	if got := stepCycles(t, restored); got != 500+4 {
		t.Errorf("NOP after LoadState took %d cycles, want %d", got, 500+4)
	}

	// A version 1 state, which ends before the hold and the queued word,
	// loads without them.
	v1 := bytes.Clone(saved.Bytes()[:saved.Len()-8-3])
	v1[4+len("m68kemu.CPU")] = 1
	old, _ := newEnvironmentFor(t, M68000)
	if err := old.LoadState(bytes.NewReader(v1)); err != nil {
		t.Fatalf("LoadState(version 1) = %v", err)
	}
	if got := stepCycles(t, old); got != 4 {
		t.Errorf("NOP after a version 1 state took %d cycles, want 4", got)
	}
}

func TestHoldWithoutCPU(t *testing.T) {
	NewBus(NewRAM(0, 0x100)).Hold(10) // must not panic
}
