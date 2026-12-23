package m68kemu

import (
	"bytes"
	"errors"
	"testing"
)

func TestTraceCallbackReceivesSnapshot(t *testing.T) {
	helper := newStepTestHelper(t)
	program := helper.LoadAssembly("MOVEA.L #1,A1\n")

	var traces []TraceInfo
	helper.cpu.SetHooks(Hooks{Trace: func(info TraceInfo) {
		traces = append(traces, info)
	}})

	helper.RunInstructions(1)

	if len(traces) != 1 {
		t.Fatalf("expected 1 trace entry, got %d", len(traces))
	}

	got := traces[0]
	if got.PC != program.PCForLine(t, 1) {
		t.Fatalf("trace PC = 0x%x, want 0x%x", got.PC, program.PCForLine(t, 1))
	}
	if got.Registers.A[1] != 1 {
		t.Fatalf("trace A1 = %d, want 1", got.Registers.A[1])
	}
	if !bytes.Equal(got.Bytes, program.BytesForLine(t, 1)) {
		t.Fatalf("trace bytes = % x, want % x", got.Bytes, program.BytesForLine(t, 1))
	}
}

func TestExecuteBreakpointHaltsStep(t *testing.T) {
	cpu, _ := newEnvironment(t)

	cpu.AddBreakpoint(Breakpoint{Address: cpu.regs.PC, OnExecute: true, Halt: true})

	err := cpu.Step()
	hit, ok := errors.AsType[BreakpointHit](err)
	if !ok {
		t.Fatalf("expected breakpoint hit, got %v", err)
	}

	if hit.Type != BreakpointExecute {
		t.Fatalf("unexpected breakpoint type %v", hit.Type)
	}
	if hit.Address != cpu.regs.PC {
		t.Fatalf("breakpoint address = 0x%x, want 0x%x", hit.Address, cpu.regs.PC)
	}
}

func TestRemoveBreakpointLetsStepGoOn(t *testing.T) {
	helper := newStepTestHelper(t)
	helper.LoadAssembly("MOVEQ #1,D0\nMOVEQ #2,D1\n")
	cpu := helper.cpu
	start := cpu.regs.PC
	cpu.AddBreakpoint(Breakpoint{Address: start, OnExecute: true, Halt: true})
	cpu.AddBreakpoint(Breakpoint{Address: start + 2, OnExecute: true, Halt: true})

	if _, ok := errors.AsType[BreakpointHit](cpu.Step()); !ok {
		t.Fatal("Step() at the breakpoint did not return a BreakpointHit")
	}
	cpu.RemoveBreakpoint(start)
	cpu.RemoveBreakpoint(0x7000) // no breakpoint there: nothing happens
	if err := cpu.Step(); err != nil {
		t.Fatalf("Step() after RemoveBreakpoint = %v, want nil", err)
	}
	if cpu.regs.D[0] != 1 || cpu.regs.PC != start+2 {
		t.Fatalf("after Step D0 = %d, PC = %08x, want 1, %08x", cpu.regs.D[0], cpu.regs.PC, start+2)
	}
	if !cpu.debugActive {
		t.Error("debugActive = false with a breakpoint left, want true")
	}

	cpu.RemoveBreakpoint(start + 2)
	if cpu.breakpoints != nil || cpu.debugActive || !cpu.fastFetch {
		t.Errorf("after removing the last breakpoint: breakpoints = %v, debugActive = %v, fastFetch = %v; want nil, false, true",
			cpu.breakpoints, cpu.debugActive, cpu.fastFetch)
	}
	if err := cpu.Step(); err != nil || cpu.regs.D[1] != 2 {
		t.Fatalf("Step() = %v with D1 = %d, want nil and 2", err, cpu.regs.D[1])
	}
}

func TestWatchpointFiresOnWrite(t *testing.T) {
	cpu, ram := newEnvironment(t)

	target := uint32(0x3000)
	cpu.AddBreakpoint(Breakpoint{Address: target, OnWrite: true, Halt: true})

	err := cpu.write(Byte, target, 0xAA)
	hit, ok := errors.AsType[BreakpointHit](err)
	if !ok {
		t.Fatalf("expected breakpoint hit on write, got %v", err)
	}
	if hit.Type != BreakpointWrite {
		t.Fatalf("unexpected breakpoint type %v", hit.Type)
	}

	if val, _ := ram.Read(Byte, target); val != 0 {
		t.Fatalf("memory changed despite halted write: got 0x%x", val)
	}
}

func TestWatchpointCallbackWithoutHaltAllowsAccess(t *testing.T) {
	cpu, _ := newEnvironment(t)

	target := cpu.regs.PC // any readable address is fine for the bus alignment
	var called int
	cpu.AddBreakpoint(Breakpoint{Address: target, OnRead: true, Halt: false, Callback: func(BreakpointEvent) error {
		called++
		return nil
	}})

	if _, err := cpu.read(Word, target); err != nil {
		t.Fatalf("read failed with callback breakpoint: %v", err)
	}

	if called != 1 {
		t.Fatalf("expected callback to be invoked once, got %d", called)
	}
}
