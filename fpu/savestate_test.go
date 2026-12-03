package fpu

import (
	"testing"

	"github.com/jenska/float"
)

func TestFPUSaveStateRoundTrip(t *testing.T) {
	f := New(MC68040)
	f.FP[3] = float.NewFromBits(0x4000, 0xc90fdaa22168c235)
	f.FPCR, f.FPSR, f.FPIAR = 0x30, 0x0800_0000, 0x2468
	f.instructionAddress, f.pending, f.null = 0x1234, VectorDZ, false
	f.frame = newFrame040(8)
	data, err := f.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}

	g := New(MC68040)
	if err := g.UnmarshalBinary(data); err != nil {
		t.Fatal(err)
	}
	if g.FP != f.FP || g.FPCR != f.FPCR || g.FPSR != f.FPSR || g.FPIAR != f.FPIAR ||
		g.instructionAddress != f.instructionAddress || g.pending != f.pending || g.null != f.null ||
		string(g.frame) != string(f.frame) {
		t.Fatalf("restored FPU = %+v, want %+v", g, f)
	}

	h := New(MC68881)
	before := *h
	if err := h.UnmarshalBinary(data); err == nil {
		t.Fatal("an MC68881 loaded the state of an MC68040")
	}
	if h.FP != before.FP || !h.null {
		t.Fatal("a failed load changed the FPU")
	}
}
