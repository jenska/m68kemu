package m68kemu

import (
	"errors"
	"testing"
)

// newHaltEnvironment returns a CPU of model m running source at $2000 in
// supervisor mode with the stack pointer at ssp.
func newHaltEnvironment(t *testing.T, m Model, ssp uint32, source string) *CPU {
	t.Helper()
	cpu, ram := newEnvironmentFor(t, m)
	for _, vector := range []uint32{XBusError, XAddressError, XIllegal, autoVectorBase + 5} {
		ram.Write(Long, vector<<2, 0x3000)
	}
	ram.Write(Word, 0x3000, 0x4e71) // NOP
	load020(t, cpu, ram, source)
	regs := cpu.Registers()
	regs.A[7] = ssp
	cpu.SetRegisters(regs)
	return cpu
}

func expectHalt(t *testing.T, cpu *CPU, err error, fault any) {
	t.Helper()
	if !errors.Is(err, ErrHalted) {
		t.Fatalf("err = %v, want ErrHalted", err)
	}
	switch fault.(type) {
	case BusError:
		if _, ok := errors.AsType[BusError](err); !ok {
			t.Errorf("err = %v, want it to wrap a BusError", err)
		}
	case AddressError:
		if _, ok := errors.AsType[AddressError](err); !ok {
			t.Errorf("err = %v, want it to wrap an AddressError", err)
		}
	}
	if !cpu.Halted() || !cpu.DebugState().Halted {
		t.Fatal("CPU not halted")
	}
}

func TestDoubleBusFaultHalts(t *testing.T) {
	const unmapped = 0x200000
	for _, m := range []Model{M68000, M68010, M68020, M68030, M68040} {
		if m <= M68010 {
			// From the MC68020 on, an odd stack pointer is legal.
			t.Run(m.String()+"/address error with odd SSP", func(t *testing.T) {
				cpu := newHaltEnvironment(t, m, 0x1001, "MOVE.L $2001,D0\n")
				expectHalt(t, cpu, cpu.Step(), AddressError(0))
			})
		}
		t.Run(m.String()+"/bus error with unmapped stack", func(t *testing.T) {
			cpu := newHaltEnvironment(t, m, unmapped, "MOVE.W $200000,D0\n")
			expectHalt(t, cpu, cpu.Step(), BusError(0))
		})
	}
}

func TestFaultWhileStackingGroup12ExceptionIsBusError(t *testing.T) {
	// An illegal instruction whose frame cannot be stacked takes an address
	// error, whose frame cannot be stacked either.
	cpu := newHaltEnvironment(t, M68000, 0x1001, "ILLEGAL\n")
	expectHalt(t, cpu, cpu.Step(), AddressError(0))
}

func TestInterruptWithBadStackHalts(t *testing.T) {
	cpu := newHaltEnvironment(t, M68000, 0x1001, "NOP\n")
	regs := cpu.Registers()
	regs.SR = 0x2000
	cpu.SetRegisters(regs)
	if err := cpu.RequestInterrupt(5, AutoVector); err != nil {
		t.Fatal(err)
	}
	expectHalt(t, cpu, cpu.Step(), AddressError(0))
}

func TestTraceWithBadStackHalts(t *testing.T) {
	cpu := newHaltEnvironment(t, M68000, 0x1001, "NOP\n")
	regs := cpu.Registers()
	regs.SR = 0xa700
	cpu.SetRegisters(regs)
	expectHalt(t, cpu, cpu.Step(), AddressError(0))
}

func TestHaltedCPU(t *testing.T) {
	cpu := newHaltEnvironment(t, M68000, 0x1001, "MOVE.L $2001,D0\n")
	scheduler := NewCycleScheduler()
	cpu.SetScheduler(scheduler)
	if err := cpu.Step(); !errors.Is(err, ErrHalted) {
		t.Fatalf("err = %v, want ErrHalted", err)
	}
	if err := cpu.RequestInterrupt(7, AutoVector); err != nil {
		t.Fatal(err)
	}
	pc := cpu.Registers().PC

	// Step executes nothing and takes no interrupt.
	if err := cpu.Step(); err != ErrHalted {
		t.Fatalf("Step = %v, want ErrHalted", err)
	}
	if got := cpu.Registers().PC; got != pc {
		t.Fatalf("PC = %#x, want %#x", got, pc)
	}

	// RunCycles lets the time pass and runs scheduler events.
	fired := false
	scheduler.ScheduleAfter(500, func(uint64) { fired = true })
	start := cpu.Cycles()
	if err := cpu.RunCycles(1000); err != nil {
		t.Fatalf("RunCycles = %v", err)
	}
	if got := cpu.Cycles() - start; got != 1000 {
		t.Errorf("RunCycles advanced %d cycles, want 1000", got)
	}
	if !fired {
		t.Error("scheduler event did not run while halted")
	}

	result, err := cpu.RunUntil(RunUntilOptions{MaxInstructions: 10})
	if err != nil || result.Reason != RunStopHalted || result.Instructions != 0 {
		t.Fatalf("RunUntil = %+v, %v; want RunStopHalted", result, err)
	}

	// Reset ends the halt.
	if err := cpu.Reset(); err != nil {
		t.Fatal(err)
	}
	if cpu.Halted() {
		t.Fatal("still halted after Reset")
	}
	step(t, cpu)
}

func TestSchedulerEventResetsHaltedCPU(t *testing.T) {
	// A device that resets the CPU, as a reset button does, ends the halt
	// inside RunCycles, and the CPU runs from the reset vectors: SSP $1000,
	// so the address error is now taken normally.
	cpu := newHaltEnvironment(t, M68000, 0x1001, "MOVE.L $2001,D0\n")
	scheduler := NewCycleScheduler()
	cpu.SetScheduler(scheduler)
	if err := cpu.Step(); !errors.Is(err, ErrHalted) {
		t.Fatalf("err = %v, want ErrHalted", err)
	}
	scheduler.ScheduleAfter(100, func(uint64) {
		if err := cpu.Reset(); err != nil {
			t.Error(err)
		}
	})
	if err := cpu.RunCycles(1000); err != nil {
		t.Fatalf("RunCycles = %v", err)
	}
	if cpu.Halted() {
		t.Fatal("still halted after the reset")
	}
	if ex := cpu.DebugState(); !ex.HasException || ex.LastException.Vector != XAddressError {
		t.Fatalf("last exception = %+v, want the address error", ex.LastException)
	}
}

func TestResetWithUnreadableVectorsHalts(t *testing.T) {
	_, err := NewCPU(NewBus(NewRAM(0x10000, 0x1000)))
	if !errors.Is(err, ErrHalted) {
		t.Fatalf("NewCPU = %v, want ErrHalted", err)
	}
	if _, ok := errors.AsType[BusError](err); !ok {
		t.Errorf("err = %v, want it to wrap a BusError", err)
	}
}
