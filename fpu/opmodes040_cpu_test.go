package fpu_test

import (
	"math"
	"testing"

	"github.com/jenska/m68kemu"
)

// readDouble reads the double stored at addr.
func readDouble(ram *m68kemu.RAM, addr uint32) float64 {
	hi, _ := ram.Read(m68kemu.Long, addr)
	lo, _ := ram.Read(m68kemu.Long, addr+4)
	return math.Float64frombits(uint64(hi)<<32 | uint64(lo))
}

// The FSxxx and FDxxx instructions run through the CPU: they round to
// single or double precision whatever the FPCR selects (extended here), and
// the assembler's encodings reach the engine's opmode table.
func TestMC68040RoundingInstructions(t *testing.T) {
	// Each case computes from FP1 = 1/3 (extended) and FP0 = 1.
	third := 1.0 / 3.0
	for _, tt := range []struct {
		name string
		op   string
		want float64
	}{
		{"FSMOVE", "FSMOVE FP1,FP0", float64(float32(third))},
		{"FDMOVE", "FDMOVE FP1,FP0", third},
		{"FSADD", "FSADD FP1,FP0", float64(float32(1 + third))},
		{"FDADD", "FDADD FP1,FP0", 1 + third},
		{"FSSUB", "FSSUB FP1,FP0", float64(float32(1 - third))},
		{"FDSUB", "FDSUB FP1,FP0", 1 - third},
		{"FSMUL", "FSMUL FP1,FP0", float64(float32(third))},
		{"FDMUL", "FDMUL FP1,FP0", third},
		{"FSDIV", "FSDIV FP1,FP0", float64(float32(1 / third))},
		{"FDDIV", "FDDIV FP1,FP0", 1 / third},
		{"FSNEG", "FSNEG FP1,FP0", float64(float32(-third))},
		{"FDNEG", "FDNEG FP1,FP0", -third},
		{"FSABS", "FSABS FP1,FP0", float64(float32(third))},
		{"FDABS", "FDABS FP1,FP0", third},
		{"FSSQRT", "FSSQRT FP1,FP0", float64(float32(math.Sqrt(third)))},
		{"FDSQRT", "FDSQRT FP1,FP0", math.Sqrt(third)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, ram, _ := run040(t, `
	ORG	$2000
	FMOVE.D	#1.0,FP0
	FMOVE.D	#1.0,FP1
	FDIV.D	#3.0,FP1		; 1/3 in extended precision
	`+tt.op+`
	LEA	$3000,A0
	FMOVE.D	FP0,(A0)
done:	NOP
`)
			got := readDouble(ram, 0x3000)
			// The FPU works in extended precision, the expected value in
			// double: allow the one-ulp difference of the double rounding.
			if got != tt.want && got != math.Nextafter(tt.want, math.Inf(1)) && got != math.Nextafter(tt.want, math.Inf(-1)) {
				t.Errorf("%s = %v, want %v", tt.op, got, tt.want)
			}
		})
	}
}

// The immediate-source form rounds too.
func TestMC68040RoundingFromImmediate(t *testing.T) {
	_, ram, _ := run040(t, `
	ORG	$2000
	FSMOVE.D #0.1,FP0
	LEA	$3000,A0
	FMOVE.D	FP0,(A0)
done:	NOP
`)
	got := readDouble(ram, 0x3000)
	if want := float64(float32(0.1)); got != want {
		t.Errorf("FSMOVE.D #0.1 = %v, want %v", got, want)
	}
}
