package cir_test

import (
	"math"
	"testing"

	"github.com/jenska/m68kemu"
	"github.com/jenska/m68kemu/fpu"
	"github.com/jenska/m68kemu/fpu/cir"
)

// TestCIRSaveStateMidCommand saves the interface while an operand is half
// transferred and finishes the command on another FPU.
func TestCIRSaveStateMidCommand(t *testing.T) {
	io := cirIO{t, cir.New(fpu.New(fpu.MC68881), cirBase)}
	io.write(m68kemu.Word, 0x0a, 0x5400) // FMOVE.D <ea>,FP0
	hi, lo := doubleWords(2.5)
	io.writeLong(0x10, hi)
	io.write(m68kemu.Word, 0x10, lo>>16)
	data, err := io.c.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}

	f := fpu.New(fpu.MC68881)
	io2 := cirIO{t, cir.New(f, cirBase)}
	if err := io2.c.UnmarshalBinary(data); err != nil {
		t.Fatal(err)
	}
	if io2.c.FPU != f {
		t.Fatal("UnmarshalBinary replaced the FPU")
	}
	io2.write(m68kemu.Word, 0x12, lo&0xffff)
	if got := f.FP[0].ToFloat64(); got != 2.5 {
		t.Fatalf("FP0 = %v, want 2.5", got)
	}

	// The original goes on the same way.
	io.write(m68kemu.Word, 0x12, lo&0xffff)
	if got := io.c.FPU.FP[0].ToFloat64(); got != 2.5 || math.IsNaN(got) {
		t.Fatalf("original FP0 = %v, want 2.5", got)
	}
}
