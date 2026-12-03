package m68kemu

import (
	"encoding"
	"errors"
	"fmt"
	"io"

	"github.com/jenska/m68kemu/internal/state"
)

// Save states. SaveState writes everything that decides how the CPU goes on
// from the next instruction: the registers, the cycle count, whether the CPU
// is stopped or halted, the MC68000's prefetch queue and the MC68010's loop
// mode, the interrupt requests queued through RequestInterrupt, the MMU with
// its translation caches, every coprocessor and every device on the bus that
// implements encoding.BinaryMarshaler (RAM does, and so do the FPU and its
// coprocessor interface in packages fpu and fpu/cir), and the scheduler time.
//
// Not saved, because they are configuration or belong to the machine: the
// model and options, ROM, devices without encoding.BinaryMarshaler, the
// IRQSource, the hooks, breakpoints and history, and the scheduler's events,
// which are functions. LoadState drops the scheduler's events: the machine
// schedules its devices' events again from their restored state.
//
// LoadState needs a CPU built like the saved one: the same model, the same
// coprocessors and the same devices on the bus, in the same order. On an
// error it leaves the CPU, the coprocessors and the devices as they were.

// ErrStateMismatch reports a save state made by a CPU that is built
// differently: another model, or other coprocessors or devices.
var ErrStateMismatch = errors.New("m68kemu: the save state does not fit this CPU")

const cpuStateVersion = 1

type stateful interface {
	encoding.BinaryMarshaler
	encoding.BinaryUnmarshaler
}

// unwrapDevice returns the device that MapDevice wrapped, or dev.
func unwrapDevice(dev Device) Device {
	switch d := dev.(type) {
	case *mappedDevice:
		return unwrapDevice(d.device)
	case *mappedWaitStateDevice:
		return unwrapDevice(d.device)
	}
	return dev
}

// SaveState writes the CPU's save state to w.
func (cpu *CPU) SaveState(w io.Writer) error {
	data, err := cpu.saveState()
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// LoadState reads a save state that SaveState wrote from r and continues
// from it. It does not run the hooks, and the debug state (DebugState,
// History) starts empty.
func (cpu *CPU) LoadState(r io.Reader) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	return cpu.loadState(data)
}

// marshalPart returns the state of part, or nil if it has none.
func marshalPart(part any) ([]byte, error) {
	if s, ok := part.(stateful); ok {
		return s.MarshalBinary()
	}
	return nil, nil
}

// unmarshalPart loads data, saved by marshalPart, into part, named what.
func unmarshalPart(part any, data []byte, what string) error {
	s, ok := part.(stateful)
	switch {
	case !ok && data == nil:
		return nil
	case !ok || data == nil:
		return fmt.Errorf("%w: %s", ErrStateMismatch, what)
	}
	if err := s.UnmarshalBinary(data); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

func encodeRegisters(e *state.Encoder, r *Registers) {
	for _, v := range r.D {
		e.U32(v)
	}
	for _, v := range r.A {
		e.U32(v)
	}
	e.U32(r.PC)
	e.U16(r.SR)
	e.U32(r.SSP)
	e.U32(r.USP)
	e.U16(r.IR)
	e.U32(r.VBR)
	e.U8(r.SFC)
	e.U8(r.DFC)
	e.U32(r.MSP)
	e.U32(r.CACR)
	e.U32(r.CAAR)
}

func decodeRegisters(d *state.Decoder) Registers {
	var r Registers
	for i := range r.D {
		r.D[i] = d.U32()
	}
	for i := range r.A {
		r.A[i] = d.U32()
	}
	r.PC = d.U32()
	r.SR = d.U16()
	r.SSP = d.U32()
	r.USP = d.U32()
	r.IR = d.U16()
	r.VBR = d.U32()
	r.SFC = d.U8()
	r.DFC = d.U8()
	r.MSP = d.U32()
	r.CACR = d.U32()
	r.CAAR = d.U32()
	return r
}

func (cpu *CPU) saveState() ([]byte, error) {
	e := state.NewEncoder("m68kemu.CPU", cpuStateVersion)
	e.U8(uint8(cpu.model))
	encodeRegisters(e, &cpu.regs)
	e.U64(cpu.cycles)
	e.Bool(cpu.stopped)
	e.Bool(cpu.halted)
	e.Bool(cpu.prefetchValid && !cpu.flowChanged)
	e.U32(cpu.prefetchAddress)
	e.U16(cpu.prefetchWord)
	l := &cpu.loop
	e.Bool(l.active)
	e.U32(l.pc)
	e.U16(l.opcode)
	e.U16(l.dbcc)

	ic := cpu.interrupts
	ic.mu.Lock()
	for level := 1; level < 8; level++ {
		e.U32(uint32(len(ic.requests[level])))
		for _, r := range ic.requests[level] {
			e.U8(r.vector)
			e.Bool(r.autoVector)
		}
	}
	ic.mu.Unlock()

	for _, busy := range cpu.coprocessorBusy {
		e.U64(busy)
	}
	mmuState, err := marshalPart(cpu.mmu)
	if err != nil {
		return nil, fmt.Errorf("MMU: %w", err)
	}
	e.Bytes(mmuState)
	for id, cp := range cpu.coprocessors {
		data, err := marshalPart(cp)
		if err != nil {
			return nil, fmt.Errorf("coprocessor %d: %w", id, err)
		}
		e.Bytes(data)
	}

	e.U32(uint32(len(cpu.bus.devices)))
	for i, dev := range cpu.bus.devices {
		data, err := marshalPart(unwrapDevice(dev))
		if err != nil {
			return nil, fmt.Errorf("device %d: %w", i, err)
		}
		e.Bytes(data)
	}

	s := cpu.scheduler
	e.Bool(s != nil)
	if s != nil {
		s.sync()
		e.U64(s.now)
		e.U64(s.carry)
	}
	return e.Data(), nil
}

func (cpu *CPU) loadState(data []byte) error {
	d, _, err := state.NewDecoder(data, "m68kemu.CPU", cpuStateVersion)
	if err != nil {
		return err
	}
	if m := Model(d.U8()); d.Err() == nil && m != cpu.model {
		return fmt.Errorf("%w: a save state of an %v, not an %v", ErrStateMismatch, m, cpu.model)
	}
	regs := decodeRegisters(d)
	cycles := d.U64()
	stopped := d.Bool()
	halted := d.Bool()
	prefetchValid := d.Bool()
	prefetchAddress := d.U32()
	prefetchWord := d.U16()
	loop := loopState{active: d.Bool(), pc: d.U32(), opcode: d.U16(), dbcc: d.U16()}
	if loop.active {
		var ok bool
		if loop.times, ok = loopTimes(loop.opcode); !ok || !cpu.loopCapable {
			d.Fail("loop mode with an instruction that cannot loop")
		}
	}
	var requests [8][]pendingInterrupt
	for level := 1; level < 8; level++ {
		n := d.U32()
		if d.Err() != nil {
			break
		}
		for range n {
			r := pendingInterrupt{vector: d.U8(), autoVector: d.Bool()}
			if d.Err() != nil {
				break
			}
			requests[level] = append(requests[level], r)
		}
	}
	var busy [8]uint64
	for i := range busy {
		busy[i] = d.U64()
	}
	mmuState := d.Bytes()
	var coprocessors [8][]byte
	for i := range coprocessors {
		coprocessors[i] = d.Bytes()
	}
	if n := d.U32(); d.Err() == nil && n != uint32(len(cpu.bus.devices)) {
		return fmt.Errorf("%w: %d devices on the bus, not %d", ErrStateMismatch, len(cpu.bus.devices), n)
	}
	devices := make([][]byte, len(cpu.bus.devices))
	for i := range devices {
		devices[i] = d.Bytes()
	}
	hasScheduler := d.Bool()
	var now, carry uint64
	if hasScheduler {
		now, carry = d.U64(), d.U64()
	}
	if err := d.Finish(); err != nil {
		return err
	}

	// Load the parts, and put back the ones loaded already if one fails.
	type undo struct {
		part stateful
		data []byte
	}
	var undos []undo
	load := func(part any, data []byte, what string) error {
		s, ok := part.(stateful)
		if !ok || data == nil {
			return unmarshalPart(part, data, what)
		}
		before, err := s.MarshalBinary()
		if err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		if err := unmarshalPart(part, data, what); err != nil {
			return err
		}
		undos = append(undos, undo{s, before})
		return nil
	}
	err = load(cpu.mmu, mmuState, "MMU")
	for id := 0; id < len(cpu.coprocessors) && err == nil; id++ {
		err = load(cpu.coprocessors[id], coprocessors[id], fmt.Sprintf("coprocessor %d", id))
	}
	for i := 0; i < len(cpu.bus.devices) && err == nil; i++ {
		err = load(unwrapDevice(cpu.bus.devices[i]), devices[i], fmt.Sprintf("device %d", i))
	}
	if err != nil {
		for i := len(undos) - 1; i >= 0; i-- {
			_ = undos[i].part.UnmarshalBinary(undos[i].data)
		}
		return err
	}

	cpu.regs = regs
	cpu.regs.SR &= cpu.srMask
	cpu.restartRegs = cpu.regs
	cpu.cycles = cycles
	cpu.instructionStartCycles = cycles
	cpu.stopped = stopped
	cpu.halted = halted
	cpu.prefetchValid = prefetchValid && cpu.prefetch
	cpu.prefetchAddress, cpu.prefetchWord = prefetchAddress, prefetchWord
	cpu.flowChanged = false
	cpu.loop = loop
	cpu.coprocessorBusy = busy
	cpu.code, cpu.data = fastPage{}, fastPage{}
	cpu.refreshTracing()
	cpu.refreshTranslation()

	ic := cpu.interrupts
	ic.mu.Lock()
	ic.requests = requests
	highest := uint32(0)
	for level := 7; level > 0; level-- {
		if len(requests[level]) > 0 {
			highest = uint32(level)
			break
		}
	}
	ic.maxLevel.Store(highest)
	ic.mu.Unlock()

	cpu.fault = faultInfo{}
	cpu.inException = false
	cpu.lastException = ExceptionInfo{}
	cpu.lastExceptionValid = false
	cpu.lastInterrupt = InterruptInfo{}
	cpu.lastInterruptValid = false
	cpu.lastOpcodePC = 0
	cpu.lastOpcodePCValid = false
	cpu.currentOpcodePC = 0
	cpu.currentOpcodeValid = false
	cpu.resetStepDebugState()
	cpu.historyNext = 0
	cpu.historyCount = 0
	cpu.refreshDebugModes()

	if s := cpu.scheduler; s != nil {
		if hasScheduler {
			s.Reset(now)
			s.carry = carry
		} else {
			s.Reset(cycles)
		}
	}
	return nil
}
