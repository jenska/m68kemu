package fpu_test

import (
	"encoding/binary"
	"testing"

	"github.com/jenska/m68kemu"
	"github.com/jenska/m68kemu/fpu"
)

// e1Handler is a handler like the FPSP's real_dz and real_snan: it saves
// the FPU state, copies the 52-byte frame to frame, counts its entries in
// D6, notes the stacked PC in D5, clears E1 and restores the state.
const e1Handler = `
handler:
	FSAVE	-(A7)
	MOVE.L	A7,A1
	LEA	frame,A2
	MOVEQ	#12,D7
copy:	MOVE.L	(A1)+,(A2)+
	DBRA	D7,copy
	ADDQ.L	#1,D6
	BCLR	#2,24(A7)		; E1 in the E byte, 28 bytes before the end
	FRESTORE (A7)+
	MOVE.L	2(A7),D5
	RTE
	ALIGN	4
frame:	DS.L	13
`

// field returns n bytes of a 52-byte frame at offset bytes before its end.
func field(ram *m68kemu.RAM, frame uint32, offset, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		v, _ := ram.Read(m68kemu.Byte, frame+52-uint32(offset)+uint32(i))
		b[i] = byte(v)
	}
	return b
}

func TestReducedFPUDivideByZero(t *testing.T) {
	// An enabled division by zero leaves FP0 unchanged and is taken before
	// the next floating-point instruction; FSAVE then gives the 52-byte
	// frame with E1, the command, the source in ETEMP and the destination
	// in FPTEMP.
	cpu, ram, labels := run040(t, `
	ORG	$2000
	MOVE.L	#handler,$C8		; vector 50, divide by zero
	FMOVE.L	#1,FP0
	FMOVE.L	#0,FP1
	FMOVE.L	#$0400,FPCR		; enable DZ
	FDIV.X	FP1,FP0
next:	FNOP
	FMOVE.L	FPSR,D1
	FMOVE.L	#0,FPCR
	FMOVE.L	FP0,D0
done:	NOP
`+e1Handler, m68kemu.WithReducedFPU())
	regs := cpu.Registers()
	if regs.PC != labels["done"] {
		t.Fatalf("PC = %x, want done", regs.PC)
	}
	if regs.D[6] != 1 || regs.D[5] != labels["next"] {
		t.Fatalf("handler ran %d times from %x, want once from FNOP at %x", regs.D[6], regs.D[5], labels["next"])
	}
	if regs.D[0] != 1 {
		t.Errorf("FP0 = %d, want the destination unchanged (1)", regs.D[0])
	}
	if regs.D[1]&(uint32(fpu.DZ)<<8) == 0 {
		t.Errorf("FPSR = %08x, want DZ", regs.D[1])
	}
	frame := labels["frame"]
	if h, _ := ram.Read(m68kemu.Long, frame); h != 0x41300000 {
		t.Errorf("frame header %08x, want 41300000", h)
	}
	for _, tt := range []struct {
		name   string
		offset int
		want   []byte
	}{
		{"CMDREG1B", 36, []byte{0x04, 0x20}}, // FDIV.X FP1,FP0
		{"STAG", 40, []byte{0x20}},           // zero
		{"DTAG", 32, []byte{0x10}},           // normalized, exponent $3FFF
		{"E byte", 28, []byte{0x04}},         // E1
		{"ETEMP", 12, make([]byte, 12)},      // 0
		{"FPTEMP", 24, []byte{0x3f, 0xff, 0, 0, 0x80, 0, 0, 0, 0, 0, 0, 0}},
	} {
		if got := field(ram, frame, tt.offset, len(tt.want)); string(got) != string(tt.want) {
			t.Errorf("%s = % x, want % x", tt.name, got, tt.want)
		}
	}
}

func TestReducedFPUSignalingNaN(t *testing.T) {
	// An enabled signaling NaN source of FADD: FP0 keeps 2, ETEMP holds
	// the NaN with the NaN tag.
	cpu, ram, labels := run040(t, `
	ORG	$2000
	MOVE.L	#handler,$D8		; vector 54, signaling NaN
	FMOVEM.X snan,FP1		; FMOVEM does not convert
	FMOVE.L	#2,FP0
	FMOVE.L	#$4000,FPCR		; enable SNAN
	FADD.X	FP1,FP0
next:	FNOP
	FMOVE.L	#0,FPCR
	FMOVE.L	FP0,D0
done:	NOP
	ALIGN	4
snan:	DC.L	$7FFF0000,$A0000000,0
`+e1Handler, m68kemu.WithReducedFPU())
	regs := cpu.Registers()
	if regs.PC != labels["done"] || regs.D[6] != 1 || regs.D[5] != labels["next"] {
		t.Fatalf("PC = %x, handler ran %d times from %x", regs.PC, regs.D[6], regs.D[5])
	}
	if regs.D[0] != 2 {
		t.Errorf("FP0 = %d, want 2", regs.D[0])
	}
	frame := labels["frame"]
	if got := field(ram, frame, 12, 8); binary.BigEndian.Uint64(got) != 0x7fff0000a0000000 {
		t.Errorf("ETEMP = % x, want the signaling NaN", got)
	}
	if got := field(ram, frame, 40, 1)[0]; got != 0x60 {
		t.Errorf("STAG = %02x, want the NaN tag 60", got)
	}
	if got := field(ram, frame, 36, 2); binary.BigEndian.Uint16(got) != 0x0422 {
		t.Errorf("CMDREG1B = % x, want 04 22", got)
	}
}

func TestReducedFPUOperandErrorOnIntegerStore(t *testing.T) {
	// An FMOVE to an integer that overflows takes the operand error
	// exception even while it is disabled: post-instruction, format $3,
	// with the effective address (0 for a data register), after storing
	// the integer the FPU converted.
	cpu, ram, labels := run040(t, `
	ORG	$2000
	MOVE.L	#operr,$D0		; vector 52, operand error
	LEA	log,A3
	FMOVE.D	#1.0E10,FP0
	LEA	buf,A0
	FMOVE.L	FP0,(A0)+
next1:	NOP
	FMOVE.L	FP0,D1
next2:	NOP
	FSQRT.D	#-1.0,FP2		; disabled and not a store: no exception
done:	NOP
operr:	MOVE.W	6(A7),(A3)+		; format/vector word
	MOVE.L	2(A7),(A3)+		; PC
	MOVE.L	8(A7),(A3)+		; effective address
	FSAVE	-(A7)
	MOVE.L	(A7),(A3)+		; frame header
	MOVE.W	24(A7),(A3)+		; E and T bytes
	MOVE.W	16(A7),(A3)+		; CMDREG1B
	FRESTORE (A7)+
	RTE
	ALIGN	4
buf:	DC.L	0
log:	DS.L	12
`, m68kemu.WithReducedFPU())
	regs := cpu.Registers()
	if regs.PC != labels["done"] {
		t.Fatalf("PC = %x, want done", regs.PC)
	}
	if v, _ := ram.Read(m68kemu.Long, labels["buf"]); v != 0x7fffffff || regs.A[0] != labels["buf"]+4 {
		t.Errorf("buf = %x, A0 = %x, want 7fffffff stored and A0 past it", v, regs.A[0])
	}
	if regs.D[1] != 0x7fffffff {
		t.Errorf("D1 = %x, want 7fffffff", regs.D[1])
	}
	log := labels["log"]
	for i, want := range []struct{ pc, ea uint32 }{{labels["next1"], labels["buf"]}, {labels["next2"], 0}} {
		entry := log + uint32(i)*18
		fw, _ := ram.Read(m68kemu.Word, entry)
		pc, _ := ram.Read(m68kemu.Long, entry+2)
		ea, _ := ram.Read(m68kemu.Long, entry+6)
		header, _ := ram.Read(m68kemu.Long, entry+10)
		et, _ := ram.Read(m68kemu.Word, entry+14)
		cmd, _ := ram.Read(m68kemu.Word, entry+16)
		if fw != 0x3000|fpu.VectorOPERR<<2 || pc != want.pc || ea != want.ea {
			t.Errorf("trap %d: format/vector %04x PC %x EA %x, want %04x %x %x", i, fw, pc, ea, 0x3000|fpu.VectorOPERR<<2, want.pc, want.ea)
		}
		if header != 0x41300000 || et != 0x0410 || cmd != 0x6000 {
			t.Errorf("trap %d: frame %08x, E and T %04x, CMDREG1B %04x, want 41300000, 0410, 6000", i, header, et, cmd)
		}
	}
	if entry, _ := ram.Read(m68kemu.Word, log+36); entry != 0 {
		t.Errorf("a third trap was taken (%04x): FSQRT of -1 must not trap while OPERR is disabled", entry)
	}
}

func TestReducedFPUSignalingNaNStore(t *testing.T) {
	// FMOVE of a signaling NaN to a double stores the non-signaling NaN
	// and, with SNAN enabled, takes the exception after it.
	cpu, ram, labels := run040(t, `
	ORG	$2000
	MOVE.L	#snanh,$D8
	FMOVEM.X snan,FP1
	FMOVE.D	FP1,buf			; SNAN disabled: no exception
	FMOVE.L	#$4000,FPCR
	FMOVE.D	FP1,buf2
next:	NOP
done:	NOP
snanh:	ADDQ.L	#1,D6
	MOVE.L	2(A7),D5
	MOVE.L	8(A7),D4
	RTE
	ALIGN	4
snan:	DC.L	$7FFF0000,$A0000000,0
buf:	DC.L	0,0
buf2:	DC.L	0,0
`, m68kemu.WithReducedFPU())
	regs := cpu.Registers()
	if regs.PC != labels["done"] || regs.D[6] != 1 || regs.D[5] != labels["next"] || regs.D[4] != labels["buf2"] {
		t.Fatalf("PC = %x, handler ran %d times, PC %x EA %x; want once after the second FMOVE with EA %x",
			regs.PC, regs.D[6], regs.D[5], regs.D[4], labels["buf2"])
	}
	for _, label := range []string{"buf", "buf2"} {
		if hi, _ := ram.Read(m68kemu.Long, labels[label]); hi&0x7ff80000 != 0x7ff80000 {
			t.Errorf("%s = %08x..., want a non-signaling NaN", label, hi)
		}
	}
}

func TestFullFPUDivideByZeroUnchanged(t *testing.T) {
	// Without the reduced mode the FPU keeps the MC68881's model: the
	// result is stored and FSAVE gives the idle frame.
	cpu, _, labels := run040(t, `
	ORG	$2000
	MOVE.L	#dzh,$C8
	FMOVE.L	#1,FP0
	FMOVE.L	#$0400,FPCR
	FDIV.L	#0,FP0
	FNOP
	FMOVE.L	#0,FPCR
	FCMP.X	FP0,FP0
	FSUN	D0			; not a NaN
done:	NOP
dzh:	FSAVE	-(A7)
	MOVE.L	(A7),D1
	FRESTORE (A7)+
	RTE
`)
	regs := cpu.Registers()
	if regs.PC != labels["done"] || regs.D[1] != 0x41000000 {
		t.Fatalf("PC = %x, frame %08x, want done and the idle frame", regs.PC, regs.D[1])
	}
	if f := cpu.FPU().FP[0]; !f.IsInf() {
		t.Errorf("FP0 = %v, want infinity", f)
	}
}
