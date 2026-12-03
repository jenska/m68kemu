package cir

import (
	"fmt"

	"github.com/jenska/m68kemu/internal/state"
)

const stateVersion = 1

// state lists the interface's protocol state, after the FPU's own state in
// fpuState.
func (c *CIR) state(s *state.Stream, fpuState *[]byte) {
	s.Bytes(fpuState)
	s.U64(&c.busyUntil)
	s.U64(&c.lastClock)
	s.U16(&c.response)
	state.Uint8(s, &c.phase)
	s.U16(&c.op.Command)
	state.Int32(s, &c.op.Register)
	state.Int32(s, &c.op.In)
	state.Int32(s, &c.op.Out)
	s.U32(&c.dynamic)
	s.Bytes(&c.data)
	s.U32(&c.header)
	s.U16(&c.restoreStatus)
	s.U16(&c.registerSelect)
	s.U16(&c.operationWord)
	s.U32(&c.operandAddress)
	s.U32(&c.instruction)
	if s.Loading() && c.phase > phaseRestore {
		s.Fail("an unknown CIR phase")
	}
}

// MarshalBinary implements encoding.BinaryMarshaler: it saves the FPU and
// the interface's protocol state, so a command that is in progress (its
// operands half transferred, an FSAVE half read) goes on after a restore.
// Base and Clock are configuration and not part of the state.
func (c *CIR) MarshalBinary() ([]byte, error) {
	fpuState, err := c.FPU.MarshalBinary()
	if err != nil {
		return nil, err
	}
	return state.Save("cir.CIR", stateVersion, func(s *state.Stream) { c.state(s, &fpuState) })
}

// UnmarshalBinary implements encoding.BinaryUnmarshaler. On an error c and
// its FPU are unchanged.
func (c *CIR) UnmarshalBinary(data []byte) error {
	n := *c
	var fpuState []byte
	if err := state.Load(data, "cir.CIR", stateVersion, func(s *state.Stream) { n.state(s, &fpuState) }); err != nil {
		return err
	}
	incoming := n.data != nil && n.phase != phaseOutput && n.phase != phaseSave
	if incoming && len(n.data) > len(n.in) {
		return fmt.Errorf("%w: more operand bytes than the CIR buffers", state.ErrCorrupt)
	}
	if err := c.FPU.UnmarshalBinary(fpuState); err != nil {
		return err
	}
	pending := n.data
	n.FPU = c.FPU
	*c = n
	if incoming {
		// Operands coming in collect in the in buffer, as write does.
		c.data = append(c.in[:0], pending...)
	}
	return nil
}
