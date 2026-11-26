package fpu_test

import (
	"strings"
	"testing"

	"github.com/jenska/m68kemu"
	"github.com/jenska/m68kemu/fpu"

	asm "github.com/jenska/m68kasm"
)

// run040 assembles source for an MC68040 and runs it on one created with
// opts until the label done or the line-F (11) or format error (14)
// handlers.
func run040(t *testing.T, source string, opts ...m68kemu.Option) (*m68kemu.CPU, *m68kemu.RAM, map[string]uint32) {
	t.Helper()
	result, err := asm.AssembleDetailedWithOptions(strings.NewReader(source),
		asm.ParseOptions{Target: asm.Target{CPU: asm.CPU68040, Features: asm.FeatFPU | asm.FeatFPUFull}})
	if err != nil {
		t.Fatalf("assembler: %v", err)
	}
	ram := m68kemu.NewRAM(0, 0x10000)
	ram.Write(m68kemu.Long, 0, 0x1000)
	ram.Write(m68kemu.Long, 4, 0x2000)
	ram.Write(m68kemu.Long, m68kemu.XLineF<<2, 0x6000)
	ram.Write(m68kemu.Long, m68kemu.XFormatError<<2, 0x6100)
	for i, b := range result.Bytes {
		ram.Write(m68kemu.Byte, result.Origin+uint32(i), uint32(b))
	}
	cpu, err := m68kemu.NewCPU(m68kemu.NewBus(ram), append([]m68kemu.Option{m68kemu.WithModel(m68kemu.M68040)}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	stops := []uint32{0x6000, 0x6100}
	if done, ok := result.Labels["done"]; ok {
		stops = append(stops, done)
	}
	if _, err := cpu.RunUntil(m68kemu.RunUntilOptions{MaxInstructions: 1000, StopAtPC: stops}); err != nil {
		t.Fatal(err)
	}
	return cpu, ram, result.Labels
}

func TestMC68040FPUArithmetic(t *testing.T) {
	// The whole MC68881 set runs, also what the real MC68040 leaves to
	// software (FSIN, FMOVECR).
	cpu, _, _ := run040(t, `
	ORG	$2000
	FMOVE.D	#1.5,FP0
	FADD.D	#2.25,FP0
	FMOVE.L	FP0,D0			; 3.75 rounds to 4
	FMOVECR	#0,FP1			; pi
	FSIN.X	FP1,FP2
	FCMP.D	#1.0E-10,FP2		; sin(pi) is tiny
	FSLT	D1
done:	NOP
`)
	regs := cpu.Registers()
	if regs.D[0] != 4 || regs.D[1]&0xff != 0xff {
		t.Fatalf("D0=%d D1=%x, want 4 and ff", regs.D[0], regs.D[1]&0xff)
	}
	if f := cpu.FPU(); f == nil || f.Model() != fpu.MC68040 {
		t.Fatalf("FPU() = %v, want the MC68040's FPU", f)
	}
	var f *fpu.FPU = cpu.FPU() // the same type
	if f.FP[0].ToFloat64() != 3.75 {
		t.Errorf("FP0 = %v, want 3.75", f.FP[0].ToFloat64())
	}
}

func TestMC68040FSaveFrames(t *testing.T) {
	// FSAVE gives a null frame until the first instruction that is not a
	// conditional, then the four-byte idle frame $41000000.
	cpu, ram, labels := run040(t, `
	ORG	$2000
	FNOP
	FSAVE	null
	FMOVE.L	#1,FP0
	FSAVE	idle
	FRESTORE null			; back to the reset state
	FSAVE	again
	FRESTORE busy			; accepted as idle
	FMOVE.L	FP0,D2			; FP0 after the null frame: a NaN
	FRESTORE bad
done:	NOP
	ALIGN	4
null:	DC.L	-1
idle:	DC.L	-1
again:	DC.L	-1
busy:	DC.L	$41600000
	DC.L	0,0,0,0,0,0,0,0
	DC.L	0,0,0,0,0,0,0,0
	DC.L	0,0,0,0,0,0,0,0
bad:	DC.L	$41100000
`)
	if pc := cpu.Registers().PC; pc != 0x6100 {
		t.Fatalf("PC = %x, want the format error for the frame of length $10", pc)
	}
	for _, tt := range []struct {
		label string
		want  uint32
	}{{"null", 0}, {"idle", 0x41000000}, {"again", 0}} {
		if got, _ := ram.Read(m68kemu.Long, labels[tt.label]); got != tt.want {
			t.Errorf("frame at %s = %08x, want %08x", tt.label, got, tt.want)
		}
	}
	if d2 := cpu.Registers().D[2]; d2 != 0x7fffffff && d2 != 0x80000000 {
		t.Errorf("FMOVE.L of FP0 after FRESTORE of a null frame = %x, want the NaN's integer", d2)
	}
}

func TestMC68040FPUReset(t *testing.T) {
	cpu, _, _ := run040(t, "\tORG\t$2000\n\tFMOVE.L\t#7,FP0\ndone:\tNOP\n")
	if err := cpu.Reset(); err != nil {
		t.Fatal(err)
	}
	if frame := cpu.FPU().Save(); len(frame) != 4 || frame[0] != 0 {
		t.Errorf("FSAVE after reset = % x, want a null frame", frame)
	}
}

func TestMC68LC040(t *testing.T) {
	cpu, _, _ := run040(t, "\tORG\t$2000\n\tFMOVE.L\t#1,FP0\ndone:\tNOP\n", m68kemu.WithoutFPU())
	if pc := cpu.Registers().PC; pc != 0x6000 {
		t.Fatalf("PC = %x, want the line-F handler", pc)
	}
	if cpu.FPU() != nil {
		t.Errorf("FPU() = %v, want nil", cpu.FPU())
	}
}
