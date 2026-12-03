package cir

import (
	"fmt"

	"github.com/jenska/m68kemu/fpu"
	"github.com/jenska/m68kemu/internal/state"
)

const stateVersion = 1

// MarshalBinary implements encoding.BinaryMarshaler: it saves the FPU and
// the interface's protocol state, so a command that is in progress (its
// operands half transferred, an FSAVE half read) goes on after a restore.
// Base and Clock are configuration and not part of the state.
func (c *CIR) MarshalBinary() ([]byte, error) {
	fpuState, err := c.FPU.MarshalBinary()
	if err != nil {
		return nil, err
	}
	e := state.NewEncoder("cir.CIR", stateVersion)
	e.Bytes(fpuState)
	e.U64(c.busyUntil)
	e.U64(c.lastClock)
	e.U16(c.response)
	e.U8(uint8(c.phase))
	e.U16(c.op.Command)
	e.U32(uint32(int32(c.op.Register)))
	e.U32(uint32(c.op.In))
	e.U32(uint32(c.op.Out))
	e.U32(c.dynamic)
	e.Bytes(c.data)
	e.U32(c.header)
	e.U16(c.restoreStatus)
	e.U16(c.registerSelect)
	e.U16(c.operationWord)
	e.U32(c.operandAddress)
	e.U32(c.instruction)
	return e.Data(), nil
}

// UnmarshalBinary implements encoding.BinaryUnmarshaler. On an error c and
// its FPU are unchanged.
func (c *CIR) UnmarshalBinary(data []byte) error {
	d, _, err := state.NewDecoder(data, "cir.CIR", stateVersion)
	if err != nil {
		return err
	}
	fpuState := d.Bytes()
	n := *c
	n.busyUntil = d.U64()
	n.lastClock = d.U64()
	n.response = d.U16()
	n.phase = int(d.U8())
	n.op = fpu.Operation{Command: d.U16(), Register: int(int32(d.U32())), In: int(d.U32()), Out: int(d.U32())}
	n.dynamic = d.U32()
	pending := d.Bytes()
	n.header = d.U32()
	n.restoreStatus = d.U16()
	n.registerSelect = d.U16()
	n.operationWord = d.U16()
	n.operandAddress = d.U32()
	n.instruction = d.U32()
	if n.phase > phaseRestore {
		d.Fail("an unknown CIR phase")
	}
	if err := d.Finish(); err != nil {
		return err
	}
	switch {
	case pending == nil, n.phase == phaseOutput || n.phase == phaseSave:
	case len(pending) > len(c.in):
		return fmt.Errorf("%w: more operand bytes than the CIR buffers", state.ErrCorrupt)
	}
	if err := c.FPU.UnmarshalBinary(fpuState); err != nil {
		return err
	}
	n.FPU = c.FPU
	*c = n
	c.data = pending
	if pending != nil && c.phase != phaseOutput && c.phase != phaseSave {
		// Operands coming in collect in the in buffer, as write does.
		c.data = append(c.in[:0], pending...)
	}
	return nil
}
