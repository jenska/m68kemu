package fpu

import (
	"fmt"

	"github.com/jenska/float"
	"github.com/jenska/m68kemu/internal/state"
)

const stateVersion = 1

var fpuState = state.Part[FPU]{Tag: "fpu.FPU", Version: stateVersion, Fields: (*FPU).state}

func (f *FPU) state(s *state.Stream) {
	model := f.model
	if state.Uint8(s, &model); model != f.model && s.Err() == nil {
		s.Error(fmt.Errorf("fpu: save state of model %d, not %d", model, f.model))
		return
	}
	for i := range f.FP {
		high, low := f.FP[i].Bits()
		s.U16(&high)
		if s.U64(&low); s.Loading() {
			f.FP[i] = float.NewFromBits(high, low)
		}
	}
	s.U32(&f.FPCR)
	s.U32(&f.FPSR)
	s.U32(&f.FPIAR)
	s.U32(&f.instructionAddress)
	s.U8(&f.pending)
	s.Bool(&f.null)
	s.Bytes((*[]byte)(&f.frame))
}

// MarshalBinary implements encoding.BinaryMarshaler: it saves the
// registers, the exception that is pending, the instruction address for
// FPIAR, whether FSAVE would save a null frame and, in the MC68040's reduced
// mode, the frame of the last trap. Whether the reduced mode is selected is
// configuration and not part of the state.
func (f *FPU) MarshalBinary() ([]byte, error) { return fpuState.Save(f) }

// UnmarshalBinary implements encoding.BinaryUnmarshaler. The state must come
// from an FPU of the same model. On an error f is unchanged.
func (f *FPU) UnmarshalBinary(data []byte) error { return fpuState.Load(f, data) }
