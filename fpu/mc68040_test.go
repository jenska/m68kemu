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
	ram.Write(m68kemu.Long, 55<<2, 0x6200)              // unsupported data type
	ram.Write(m68kemu.Long, fpu.VectorOPERR<<2, 0x6300) // operand error
	for i, b := range result.Bytes {
		ram.Write(m68kemu.Byte, result.Origin+uint32(i), uint32(b))
	}
	cpu, err := m68kemu.NewCPU(m68kemu.NewBus(ram), append([]m68kemu.Option{m68kemu.WithModel(m68kemu.M68040)}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	stops := []uint32{0x6000, 0x6100, 0x6200, 0x6300}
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
	FRESTORE busy			; hands its instruction back: FMOVE ETEMP (0),FP0
	FMOVE.L	FP0,D2
	FRESTORE bad
done:	NOP
	ALIGN	4
null:	DC.L	-1
idle:	DC.L	-1
again:	DC.L	-1
busy:	DC.L	$41600000
	DS.L	24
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
	if d2 := cpu.Registers().D[2]; d2 != 0 {
		t.Errorf("FP0 after FRESTORE of a busy frame with FMOVE and ETEMP 0 = %x, want 0", d2)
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

// frameAt reads the FPSP fields of an MC68040 state frame: the long at
// offset bytes before its end.
func frameAt(frame []byte, offset int) []byte { return frame[len(frame)-offset:] }

func TestReducedFPUUnimplemented(t *testing.T) {
	// FSIN is left to software: vector 11 with a format $2 frame (PC of the
	// next instruction, the effective address), and FSAVE then gives the
	// unimplemented-instruction frame with the source in ETEMP.
	cpu, ram, labels := run040(t, `
	ORG	$2000
	LEA	one,A0
	FMOVE.L	#5,FP2
	FSIN.D	(A0),FP2
next:	NOP
done:	NOP
	ALIGN	4
one:	DC.L	$3FF00000,0
`, m68kemu.WithReducedFPU())
	regs := cpu.Registers()
	if regs.PC != 0x6000 {
		t.Fatalf("PC = %x, want the vector 11 handler", regs.PC)
	}
	sp := regs.A[7]
	read := func(s m68kemu.Size, a uint32) uint32 { v, _ := ram.Read(s, a); return v }
	if f, pc, ea := read(m68kemu.Word, sp+6), read(m68kemu.Long, sp+2), read(m68kemu.Long, sp+8); f != 0x202c || pc != labels["next"] || ea != labels["one"] {
		t.Errorf("frame: format/vector %04x, PC %x, EA %x; want 202c, %x, %x", f, pc, ea, labels["next"], labels["one"])
	}
	f := cpu.FPU()
	if f.FP[2].ToFloat64() != 5 {
		t.Errorf("FP2 = %v, want 5 untouched", f.FP[2].ToFloat64())
	}
	frame := f.Save()
	if len(frame) != 52 || frame[0] != 0x41 || frame[1] != 0x30 {
		t.Fatalf("FSAVE = % x, want a 52-byte unimplemented-instruction frame", frame)
	}
	if cmd := uint16(frameAt(frame, 36)[0])<<8 | uint16(frameAt(frame, 36)[1]); cmd != 0x550e {
		t.Errorf("CMDREG1B = %04x, want 550e (FSIN.D <ea>,FP2)", cmd)
	}
	if etemp := frameAt(frame, 12)[:12]; etemp[0] != 0x3f || etemp[1] != 0xff || etemp[4] != 0x80 {
		t.Errorf("ETEMP = % x, want 1.0 in extended format", etemp)
	}
	if stag, e := frameAt(frame, 40)[0], frameAt(frame, 28)[0]; stag != 0x10 || e != 0 {
		t.Errorf("STAG %02x, E byte %02x; want 10 (normalized, exponent $3FFF) and 0", stag, e)
	}
	if again := f.Save(); len(again) != 4 || again[0] != 0x41 {
		t.Errorf("second FSAVE = % x, want the idle frame", again)
	}

	// A packed source is handed over raw, with E1: bits 95-64 in FPTEMP's
	// last long, bits 63-0 in ETEMP's mantissa.
	cpu, _, _ = run040(t, `
	ORG	$2000
	LEA	pk,A0
	FSIN.P	(A0),FP1
done:	NOP
	ALIGN	4
pk:	DC.L	$00010001,$22223333,$44445555
`, m68kemu.WithReducedFPU())
	frame = cpu.FPU().Save()
	if len(frame) != 52 || frameAt(frame, 28)[0] != 4 {
		t.Fatalf("FSAVE = % x, want an unimplemented-instruction frame with E1", frame)
	}
	if hi, mant := frameAt(frame, 24)[8:12], frameAt(frame, 12)[4:12]; hi[0] != 0 || hi[1] != 1 || hi[3] != 1 || mant[0] != 0x22 || mant[7] != 0x55 {
		t.Errorf("FPTEMP_LO % x, ETEMP mantissa % x; want the packed bits", hi, mant)
	}

	// FMOVECR is unimplemented too; the full FPU executes both.
	cpu, _, _ = run040(t, "\tORG\t$2000\n\tFMOVECR\t#0,FP0\ndone:\tNOP\n", m68kemu.WithReducedFPU())
	if cpu.Registers().PC != 0x6000 {
		t.Errorf("FMOVECR: PC = %x, want the vector 11 handler", cpu.Registers().PC)
	}
}

func TestReducedFPUUnsupportedData(t *testing.T) {
	// A denormalized single source traps before the instruction: vector 55,
	// format $0, and a busy frame with the raw fraction in ETEMP and E1.
	// Like the FPSP, the test normalizes the operand, clears E1 and
	// restores the frame, and the FPU completes the instruction.
	cpu, ram, labels := run040(t, `
	ORG	$2000
	LEA	tiny,A0
	FMOVE.L	#1,FP0
	FADD.S	(A0),FP0
next:	NOP
done:	NOP
	ALIGN	4
tiny:	DC.L	$00000001
`, m68kemu.WithReducedFPU())
	regs := cpu.Registers()
	if regs.PC != 0x6200 {
		t.Fatalf("PC = %x, want the vector 55 handler", regs.PC)
	}
	if f, _ := ram.Read(m68kemu.Word, regs.A[7]+6); f != 0x00dc {
		t.Errorf("format/vector %04x, want 00dc", f)
	}
	if pc, _ := ram.Read(m68kemu.Long, regs.A[7]+2); pc != labels["next"] {
		t.Errorf("stacked PC %x, want the next instruction %x", pc, labels["next"])
	}
	f := cpu.FPU()
	frame := f.Save()
	if len(frame) != 100 || frame[1] != 0x60 {
		t.Fatalf("FSAVE = % x, want a 100-byte busy frame", frame)
	}
	if stag, e := frameAt(frame, 40)[0], frameAt(frame, 28)[0]; stag != 0xa0 || e != 4 {
		t.Errorf("STAG %02x, E byte %02x; want a0 (single denormal) and E1", stag, e)
	}
	if mant := frameAt(frame, 12)[4:8]; mant[0] != 0 || mant[1] != 0 || mant[2] != 1 {
		t.Errorf("ETEMP mantissa % x, want the raw fraction shifted by 40", mant)
	}
	// Normalize: put 2.0 in ETEMP, clear E1, and hand the instruction back.
	copy(frameAt(frame, 12), []byte{0x40, 0x00, 0, 0, 0x80, 0, 0, 0, 0, 0, 0, 0})
	frameAt(frame, 28)[0] = 0
	if err := f.Restore(frame); err != nil {
		t.Fatal(err)
	}
	if got := f.FP[0].ToFloat64(); got != 3 {
		t.Errorf("FP0 after the restore = %v, want 1 + 2", got)
	}
}

func TestReducedFPUPostInstruction(t *testing.T) {
	// FMOVE to packed decimal is left to software after the instruction:
	// vector 55 with a format $3 frame carrying the effective address, and a
	// busy frame with T set.
	cpu, ram, labels := run040(t, `
	ORG	$2000
	LEA	out,A0
	FMOVE.L	#7,FP1
	FMOVE.P	FP1,(A0){#0}
next:	NOP
done:	NOP
	ALIGN	4
out:	DS.L	3
`, m68kemu.WithReducedFPU())
	regs := cpu.Registers()
	if regs.PC != 0x6200 {
		t.Fatalf("PC = %x, want the vector 55 handler", regs.PC)
	}
	read := func(s m68kemu.Size, a uint32) uint32 { v, _ := ram.Read(s, a); return v }
	if f, ea := read(m68kemu.Word, regs.A[7]+6), read(m68kemu.Long, regs.A[7]+8); f != 0x30dc || ea != labels["out"] {
		t.Errorf("format/vector %04x, EA %x; want 30dc and %x", f, ea, labels["out"])
	}
	frame := cpu.FPU().Save()
	if len(frame) != 100 || frameAt(frame, 27)[0]&0x10 == 0 {
		t.Errorf("FSAVE = % x, want a busy frame with T", frame)
	}
}

func TestReducedFPUReportsException(t *testing.T) {
	// A restored frame with E1 set reports the exception the FPSR records
	// and the FPCR enables, at the next floating-point instruction.
	cpu, _, _ := run040(t, `
	ORG	$2000
	FMOVE.L	#$2000,FPCR		; OPERR enabled
	FMOVE.L	#$2000,FPSR		; OPERR recorded
	FRESTORE frame
	FNOP
done:	NOP
	ALIGN	4
frame:	DC.L	$41300000
	DS.L	5
	DC.L	$04000000		; E1, 28 bytes before the end
	DS.L	6
`, m68kemu.WithReducedFPU())
	if pc := cpu.Registers().PC; pc != 0x6300 {
		t.Fatalf("PC = %x, want the operand error handler", pc)
	}
}

func TestReducedFPUImplemented(t *testing.T) {
	// What the MC68040 implements runs as before.
	cpu, _, _ := run040(t, `
	ORG	$2000
	FMOVE.D	#1.5,FP0
	FMUL.D	#4.0,FP0
	FSQRT.X	FP0
	FMOVE.L	FP0,D0
done:	NOP
`, m68kemu.WithReducedFPU())
	if d0 := cpu.Registers().D[0]; d0 != 2 {
		t.Fatalf("D0 = %d, want sqrt(6) rounded to 2", d0)
	}
}
