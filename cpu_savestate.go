package m68kemu

import (
	"encoding"
	"errors"
	"fmt"
	"io"
	"slices"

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

// ErrStateCorrupt reports a save state that LoadState cannot read: it ends
// early, carries extra bytes, holds an impossible value or has a format
// version this build does not know. The UnmarshalBinary methods of RAM and
// of the fpu, mmu and cir types report it too.
var ErrStateCorrupt = state.ErrCorrupt

// ErrStateMismatch reports a save state made by a CPU that is built
// differently: another model, or other coprocessors or devices.
var ErrStateMismatch = errors.New("m68kemu: the save state does not fit this CPU")

// cpuStateVersion is the format of the CPU's save state: version 2 adds the
// end of a bus hold. LoadState reads version 1 as well.
const cpuStateVersion = 2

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

// cpuState is the CPU's own save state, with the saved states of its MMU,
// coprocessors and devices: saveState gathers it from the CPU, and
// loadState loads it whole before it changes anything.
type cpuState struct {
	model           Model
	regs            Registers
	cycles          uint64
	stopped, halted bool
	prefetchValid   bool
	prefetchAddress uint32
	prefetchWord    uint16
	loop            loopState
	requests        [8][]pendingInterrupt
	busy            [8]uint64
	mmu             []byte
	coprocessors    [8][]byte
	devices         [][]byte
	hasScheduler    bool
	now, carry      uint64
	busFreeAt       uint64
	aheadValid      bool
	aheadWord       uint16
}

// state lists the fields of the save state. When loading, st holds the
// model and the number of devices of the CPU that loads it.
func (st *cpuState) state(s *state.Stream) {
	model := st.model
	if state.Uint8(s, &model); model != st.model && s.Err() == nil {
		s.Error(fmt.Errorf("%w: a save state of an %v, not an %v", ErrStateMismatch, model, st.model))
		return
	}
	st.regs.state(s)
	s.U64(&st.cycles)
	s.Bools(&st.stopped, &st.halted, &st.prefetchValid)
	s.U32(&st.prefetchAddress)
	s.U16(&st.prefetchWord)
	st.loop.state(s)
	for level := 1; level < 8; level++ {
		state.Slice(s, &st.requests[level], func(s *state.Stream, r *pendingInterrupt) {
			s.U8(&r.vector)
			s.Bool(&r.autoVector)
		})
	}
	for i := range st.busy {
		s.U64(&st.busy[i])
	}
	s.Bytes(&st.mmu)
	for i := range st.coprocessors {
		s.Bytes(&st.coprocessors[i])
	}
	n := uint32(len(st.devices))
	if s.U32(&n); n != uint32(len(st.devices)) && s.Err() == nil {
		s.Error(fmt.Errorf("%w: %d devices on the bus, not %d", ErrStateMismatch, len(st.devices), n))
		return
	}
	for i := range st.devices {
		s.Bytes(&st.devices[i])
	}
	if s.Bool(&st.hasScheduler); st.hasScheduler {
		s.U64(&st.now)
		s.U64(&st.carry)
	}
	if s.Version() >= 2 {
		s.U64(&st.busFreeAt)
		s.Bool(&st.aheadValid)
		s.U16(&st.aheadWord)
	}
}

func (r *Registers) state(s *state.Stream) {
	for i := range r.D {
		s.U32(&r.D[i])
	}
	for i := range r.A {
		s.U32(&r.A[i])
	}
	s.U32(&r.PC)
	s.U16(&r.SR)
	s.U32(&r.SSP)
	s.U32(&r.USP)
	s.U16(&r.IR)
	s.U32(&r.VBR)
	s.U8(&r.SFC)
	s.U8(&r.DFC)
	s.U32(&r.MSP)
	s.U32(&r.CACR)
	s.U32(&r.CAAR)
}

// state lists the loop mode's fields; the times follow from the opcode.
func (l *loopState) state(s *state.Stream) {
	s.Bool(&l.active)
	s.U32(&l.pc)
	s.U16(&l.opcode)
	s.U16(&l.dbcc)
	if s.Loading() && l.active {
		var ok bool
		if l.times, ok = loopTimes(l.opcode); !ok {
			s.Fail("loop mode with an instruction that cannot loop")
		}
	}
}

func (cpu *CPU) saveState() ([]byte, error) {
	st := cpuState{
		model:           cpu.model,
		regs:            cpu.regs,
		cycles:          cpu.cycles,
		stopped:         cpu.stopped,
		halted:          cpu.halted,
		prefetchValid:   cpu.prefetchValid && !cpu.flowChanged,
		prefetchAddress: cpu.prefetchAddress,
		prefetchWord:    cpu.prefetchWord,
		loop:            cpu.loop,
		busy:            cpu.coprocessorBusy,
		devices:         make([][]byte, len(cpu.bus.devices)),
		busFreeAt:       cpu.busFreeAt,
		aheadValid:      cpu.aheadValid && cpu.prefetchValid && !cpu.flowChanged,
		aheadWord:       cpu.aheadWord,
	}
	ic := cpu.interrupts
	ic.mu.Lock()
	for level := range ic.requests {
		st.requests[level] = slices.Clone(ic.requests[level])
	}
	ic.mu.Unlock()

	var err error
	if st.mmu, err = marshalPart(cpu.mmu); err != nil {
		return nil, fmt.Errorf("MMU: %w", err)
	}
	for id, cp := range cpu.coprocessors {
		if st.coprocessors[id], err = marshalPart(cp); err != nil {
			return nil, fmt.Errorf("coprocessor %d: %w", id, err)
		}
	}
	for i, dev := range cpu.bus.devices {
		if st.devices[i], err = marshalPart(unwrapDevice(dev)); err != nil {
			return nil, fmt.Errorf("device %d: %w", i, err)
		}
	}
	if s := cpu.scheduler; s != nil {
		s.sync()
		st.hasScheduler, st.now, st.carry = true, s.now, s.carry
	}
	return state.Save("m68kemu.CPU", cpuStateVersion, st.state)
}

func (cpu *CPU) loadState(data []byte) error {
	st := cpuState{model: cpu.model, devices: make([][]byte, len(cpu.bus.devices))}
	if err := state.Load(data, "m68kemu.CPU", cpuStateVersion, st.state); err != nil {
		return err
	}
	if st.loop.active && !cpu.loopCapable {
		return fmt.Errorf("%w: loop mode on a CPU without it", state.ErrCorrupt)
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
	err := load(cpu.mmu, st.mmu, "MMU")
	for id := 0; id < len(cpu.coprocessors) && err == nil; id++ {
		err = load(cpu.coprocessors[id], st.coprocessors[id], fmt.Sprintf("coprocessor %d", id))
	}
	for i := 0; i < len(cpu.bus.devices) && err == nil; i++ {
		err = load(unwrapDevice(cpu.bus.devices[i]), st.devices[i], fmt.Sprintf("device %d", i))
	}
	if err != nil {
		for i := len(undos) - 1; i >= 0; i-- {
			_ = undos[i].part.UnmarshalBinary(undos[i].data)
		}
		return err
	}

	cpu.regs = st.regs
	cpu.regs.SR &= cpu.srMask
	cpu.restartRegs = cpu.regs
	cpu.cycles = st.cycles
	cpu.instructionStartCycles = st.cycles
	cpu.busFreeAt = st.busFreeAt
	cpu.holdPending = st.busFreeAt > st.cycles
	cpu.stopped = st.stopped
	cpu.halted = st.halted
	cpu.prefetchValid = st.prefetchValid && cpu.prefetch
	cpu.prefetchAddress, cpu.prefetchWord = st.prefetchAddress, st.prefetchWord
	cpu.aheadValid = st.aheadValid && cpu.prefetchValid
	cpu.aheadWord = st.aheadWord
	cpu.flowChanged = false
	cpu.loop = st.loop
	cpu.coprocessorBusy = st.busy
	cpu.code, cpu.data = fastPage{}, fastPage{}
	cpu.refreshTracing()
	cpu.refreshTranslation()

	ic := cpu.interrupts
	ic.mu.Lock()
	ic.requests = st.requests
	highest := uint32(0)
	for level := 7; level > 0; level-- {
		if len(st.requests[level]) > 0 {
			highest = uint32(level)
			break
		}
	}
	ic.maxLevel.Store(highest)
	ic.mu.Unlock()

	cpu.fault = faultInfo{}
	cpu.inException = false
	cpu.vpaInstruction = 0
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
		if st.hasScheduler {
			s.Reset(st.now)
			s.carry = st.carry
		} else {
			s.Reset(st.cycles)
		}
	}
	return nil
}
