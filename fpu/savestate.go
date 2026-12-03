package fpu

import (
	"fmt"

	"github.com/jenska/float"
	"github.com/jenska/m68kemu/internal/state"
)

const stateVersion = 1

// MarshalBinary implements encoding.BinaryMarshaler: it saves the
// registers, the exception that is pending, the instruction address for
// FPIAR, whether FSAVE would save a null frame and, in the MC68040's reduced
// mode, the frame of the last trap. Whether the reduced mode is selected is
// configuration and not part of the state.
func (f *FPU) MarshalBinary() ([]byte, error) {
	e := state.NewEncoder("fpu.FPU", stateVersion)
	e.U8(uint8(f.model))
	for _, x := range f.FP {
		high, low := x.Bits()
		e.U16(high)
		e.U64(low)
	}
	e.U32(f.FPCR)
	e.U32(f.FPSR)
	e.U32(f.FPIAR)
	e.U32(f.instructionAddress)
	e.U8(f.pending)
	e.Bool(f.null)
	e.Bytes(f.frame)
	return e.Data(), nil
}

// UnmarshalBinary implements encoding.BinaryUnmarshaler. The state must come
// from an FPU of the same model. On an error f is unchanged.
func (f *FPU) UnmarshalBinary(data []byte) error {
	d, _, err := state.NewDecoder(data, "fpu.FPU", stateVersion)
	if err != nil {
		return err
	}
	if m := Model(d.U8()); d.Err() == nil && m != f.model {
		return fmt.Errorf("fpu: save state of model %d, not %d", m, f.model)
	}
	n := *f
	for i := range n.FP {
		high := d.U16()
		n.FP[i] = float.NewFromBits(high, d.U64())
	}
	n.FPCR = d.U32()
	n.FPSR = d.U32()
	n.FPIAR = d.U32()
	n.instructionAddress = d.U32()
	n.pending = d.U8()
	n.null = d.Bool()
	n.frame = d.Bytes()
	if err := d.Finish(); err != nil {
		return err
	}
	*f = n
	return nil
}
