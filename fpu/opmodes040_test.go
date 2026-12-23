package fpu

import (
	"errors"
	"testing"
)

// run040 decodes and executes cmd on an MC68040 FPU.
func run040(t *testing.T, f *FPU, cmd uint16, in []byte) {
	t.Helper()
	op, err := decodeFor(MC68040, cmd)
	if err != nil {
		t.Fatalf("DecodeFor(MC68040, %04x): %v", cmd, err)
	}
	if _, err := f.execute(op, 0, in); err != nil {
		t.Fatalf("Execute(%04x): %v", cmd, err)
	}
}

func TestRoundingOpmodes040(t *testing.T) {
	// FSxxx and FDxxx round to single or double precision, whatever the
	// FPCR selects (here extended).
	third := 1.0 / 3.0
	for _, tt := range []struct {
		name   string
		opmode uint16
		want   float64
	}{
		{"FSMOVE", 0x40, float64(float32(third))},
		{"FDMOVE", 0x44, third},
		{"FSADD", 0x62, float64(float32(third + 1))},
		{"FDADD", 0x66, third + 1},
		{"FSMUL", 0x63, float64(float32(third * 1))},
		{"FSDIV", 0x60, float64(float32(1 / third))},
		{"FSSUB", 0x68, float64(float32(1 - third))},
		{"FSNEG", 0x5a, float64(float32(-third))},
		{"FDABS", 0x5c, third},
		{"FSSQRT", 0x41, float64(float32(0.5773502691896257))},
	} {
		f := New(MC68040)
		loadDouble(t, f, 0, 1)
		loadDouble(t, f, 1, 1)
		loadDouble(t, f, 2, 3)
		run(t, f, command(0, 2, 1, 0x20), 0, nil) // FDIV FP2,FP1: 1/3 in extended
		// Monadic: FP0 = op(FP1); dyadic: FP0 = FP0 (1) op FP1 (1/3).
		run040(t, f, command(0, 1, 0, tt.opmode), nil)
		if got := f.FP[0].ToFloat64(); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
	if _, err := decodeFor(MC68882, command(0, 1, 0, 0x62)); !errors.Is(err, ErrUnimplemented) {
		t.Errorf("FSADD on an MC68882 decodes: %v", err)
	}
}
