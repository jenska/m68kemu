package fpu

import (
	"encoding/binary"
	"fmt"

	"github.com/jenska/float"
)

// The MC68040's reduced mode (SetReduced): like the real chip, the FPU leaves
// some instructions and data types to the M68040FPSP software package. It
// stops the instruction with a Trap and keeps a state frame for the next
// FSAVE that has the fields the FPSP reads back. The offsets are those of the
// FPSP's fpsp.h, counted back from the end of the frame, since the last ten
// words of a busy frame are those of an unimplemented-instruction frame
// (MC68040 User's Manual 9.8).

// Trap reports an exception the MC68040's reduced FPU takes instead of
// executing an instruction, or right after it: Vector, and Format, the
// format of the stack frame the CPU pushes (0, 2 or 3). Formats 2 and 3
// carry the instruction's effective address.
type Trap struct {
	Vector int
	Format int
	// Out, if not nil, is the operand an FMOVE to memory or a data
	// register stores before the CPU takes the exception, a
	// post-instruction exception (format 3). It is valid until the FPU's
	// next instruction.
	Out []byte
}

func (t *Trap) Error() string {
	return fmt.Sprintf("fpu: MC68040 trap to vector %d (format $%x frame)", t.Vector, t.Format)
}

// Vectors of the MC68040's FPU traps.
const (
	VectorUnimplemented = 11 // unimplemented floating-point instruction
	VectorUnsupported   = 55 // unsupported data type
)

// SetReduced selects the reduced mode of an MC68040 FPU: the instructions
// and data types the real MC68040 does not implement trap to the
// M68040FPSP instead of executing. It has no effect on other models.
func (f *FPU) SetReduced(on bool) { f.reduced = on && f.model == MC68040 }

// Reduced reports whether the FPU is in the reduced mode.
func (f *FPU) Reduced() bool { return f.reduced }

// Frame sizes, and the fields of the unimplemented-instruction and busy
// frames, as offsets from the end of the frame.
const (
	unimpFrameSize = 52
	busyFrameSize  = 100

	fsaveSTAG     = 40
	fsaveCMDREG1B = 36
	fsaveDTAG     = 32
	fsaveEByte    = 28
	fsaveTByte    = 27
	fsaveFPTEMP   = 24
	fsaveETEMP    = 12

	fsaveE1 = 1 << 2 // in the E byte
	fsaveE3 = 1 << 1
	fsaveT  = 1 << 4 // in the T byte
)

// Operand tags of the STAG and DTAG fields, in bits 7-5.
const (
	tagNorm   = 0 << 5
	tagZero   = 1 << 5
	tagInf    = 2 << 5
	tagNaN    = 3 << 5
	tagDenorm = 4 << 5 // extended denormalized or unnormalized
	tagSglDbl = 5 << 5 // single or double denormalized input
	tagExp15  = 1 << 4 // a normalized operand's exponent is $3FFF or less
)

// tag returns the STAG or DTAG value of an extended operand.
func tag(x float.X80) uint8 {
	high, mant := x.Bits()
	exp := high & 0x7fff
	switch {
	case exp == 0x7fff && mant<<1 == 0:
		return tagInf
	case exp == 0x7fff:
		return tagNaN
	case exp == 0 && mant == 0:
		return tagZero
	case exp == 0 || mant>>63 == 0:
		return tagDenorm
	case exp <= 0x3fff:
		return tagNorm | tagExp15
	}
	return tagNorm
}

// unsupported reports whether the MC68040 cannot take x as an operand:
// extended denormalized and unnormalized numbers.
func unsupported(x float.X80) bool { return tag(x)&0xe0 == tagDenorm }

// unimplemented040 reports whether the MC68040 leaves an opmode to
// software: the transcendental functions, FINT, FINTRZ, FGETEXP, FGETMAN,
// FMOD, FREM, FSCALE and FSINCOS (MC68040 User's Manual Table 9-10).
func unimplemented040(opmode uint16) bool {
	switch {
	case opmode >= 0x30 && opmode <= 0x37:
		return true
	case opmode > 0x1f:
		return opmode == 0x21 || opmode == 0x25 || opmode == 0x26
	}
	switch opmode {
	case 0x00, 0x04, 0x18, 0x1a: // FMOVE, FSQRT, FABS, FNEG
		return false
	}
	return true
}

// dyadic040 reports whether an opmode takes a destination operand, as the
// FPSP's chk_dy_mo decides it.
func dyadic040(opmode uint16) bool {
	return opmode&0x20 != 0 && (opmode&0x10 == 0 || opmode&0x7f == 0x38)
}

// frame040 builds an unimplemented-instruction or busy frame of size bytes.
type frame040 []byte

func newFrame040(size int) frame040 {
	b := make(frame040, size)
	b[0], b[1] = version040, byte(size-4)
	return b
}

// at returns the frame from the field that lies offset bytes before its end.
func (b frame040) at(offset int) []byte { return b[len(b)-offset:] }

func (b frame040) putExtended(offset int, x float.X80) {
	copy(b.at(offset), x.Bytes96(binary.BigEndian))
}

// reducedTrap returns the Trap of a general instruction the reduced MC68040
// FPU does not execute, after preparing the frame FSAVE then saves, or nil.
func (f *FPU) reducedTrap(op operation, in []byte) error {
	cmd := op.Command
	class := cmd >> 13
	src := Format((cmd >> 10) & 7)
	if class == classStore {
		x := f.FP[(cmd>>7)&7]
		if src != FormatPacked && src != FormatPackedDynamic && !unsupported(x) {
			return nil
		}
		// A post-instruction exception: the FPSP stores the operand.
		b := f.stateFrame(busyFrameSize, cmd)
		b.putExtended(fsaveETEMP, x)
		b.at(fsaveSTAG)[0] = tag(x)
		b.at(fsaveEByte)[0] = fsaveE1
		b.at(fsaveTByte)[0] = fsaveT
		return &Trap{Vector: VectorUnsupported, Format: 3}
	}
	if class != classRegister && class != classMemory {
		return nil
	}
	opmode := cmd & 0x7f
	if base, _, ok := rounded040(opmode); ok {
		opmode = base
	}
	fmovecr := class == classMemory && src == 7
	unimplemented := fmovecr || unimplemented040(opmode)

	// The source operand in extended format with its tag; the raw bits of a
	// packed or single or double denormalized source.
	var etemp float.X80
	var stag uint8
	packed := class == classMemory && src == FormatPacked
	switch {
	case fmovecr:
	case packed:
	case class == classRegister:
		etemp = f.FP[src]
		stag = tag(etemp)
	case src == FormatSingle && singleDenormal(in):
		frac := uint64(binary.BigEndian.Uint32(in) & 0x7fffff)
		etemp = float.NewFromBits(uint16(in[0]&0x80)<<8, frac<<40)
		stag = tagSglDbl
	case src == FormatDouble && doubleDenormal(in):
		frac := binary.BigEndian.Uint64(in) & (1<<52 - 1)
		etemp = float.NewFromBits(uint16(in[0]&0x80)<<8, frac<<11)
		stag = tagSglDbl
	default:
		etemp, _ = f.load(src, in)
		if src == FormatExtended {
			etemp = float.NewFromBytes96(in, binary.BigEndian) // unchanged
		}
		stag = tag(etemp)
	}
	dyadic := !fmovecr && dyadic040(opmode)
	dst := f.FP[(cmd>>7)&7]
	unsupportedOperand := packed || stag == tagSglDbl || stag&0xe0 == tagDenorm ||
		dyadic && unsupported(dst)
	if !unimplemented && !unsupportedOperand {
		return nil
	}

	size, trap := unimpFrameSize, &Trap{Vector: VectorUnimplemented, Format: 2}
	if !unimplemented {
		size, trap = busyFrameSize, &Trap{Vector: VectorUnsupported, Format: 0}
		if cmd&0x7f == 0x04 { // FSQRT shows as $5 in CMDREG1B
			cmd++
		}
	}
	b := f.stateFrame(size, cmd)
	switch {
	case packed:
		copy(b.at(fsaveETEMP)[4:], in[4:12]) // bits 63-0
		copy(b.at(fsaveFPTEMP)[8:], in[0:4]) // bits 95-64
		b.at(fsaveEByte)[0] = fsaveE1
	case !fmovecr:
		b.putExtended(fsaveETEMP, etemp)
		b.at(fsaveSTAG)[0] = stag
	}
	if dyadic {
		if !packed {
			b.putExtended(fsaveFPTEMP, dst)
		}
		b.at(fsaveDTAG)[0] = tag(dst)
	}
	if !unimplemented {
		b.at(fsaveEByte)[0] = fsaveE1 // an E1 exception: the conversion unit
	}
	return trap
}

// stateFrame starts the frame the next FSAVE returns, with the command word
// in CMDREG1B, and records the instruction's address in FPIAR.
func (f *FPU) stateFrame(size int, cmd uint16) frame040 {
	b := newFrame040(size)
	binary.BigEndian.PutUint16(b.at(fsaveCMDREG1B), cmd)
	f.frame = b
	f.FPIAR = f.instructionAddress
	f.null = false
	return b
}

func singleDenormal(in []byte) bool {
	v := binary.BigEndian.Uint32(in)
	return v&0x7f800000 == 0 && v&0x7fffff != 0
}

func doubleDenormal(in []byte) bool {
	v := binary.BigEndian.Uint64(in)
	return v&0x7ff0000000000000 == 0 && v&(1<<52-1) != 0
}

// restoreState040 loads an unimplemented-instruction or busy frame for
// FRESTORE. With E1 or E3 set the FPSP reports an exception through it:
// the highest-priority exception that the FPSR records and the FPCR enables
// becomes pending for the next floating-point instruction. A busy frame of
// a register-to-register or memory-to-register instruction with both clear
// hands the instruction back: the FPU executes CMDREG1B with ETEMP as the
// source and FPTEMP as the destination operand. A post-instruction frame
// (T set) needs nothing more.
func (f *FPU) restoreState040(frame frame040) {
	f.null, f.pending, f.frame = false, 0, nil
	e := frame.at(fsaveEByte)[0]
	if e&(fsaveE1|fsaveE3) != 0 {
		enabled := uint8(f.FPCR>>8) & uint8(f.FPSR>>8)
		for bit, vector := range []int{VectorBSUN, VectorSNAN, VectorOPERR, VectorOVFL, VectorUNFL, VectorDZ, VectorINEX, VectorINEX} {
			if enabled&(0x80>>bit) != 0 {
				f.pending = uint8(vector)
				return
			}
		}
		return
	}
	if len(frame) != busyFrameSize || frame.at(fsaveTByte)[0]&fsaveT != 0 {
		return
	}
	cmd := binary.BigEndian.Uint16(frame.at(fsaveCMDREG1B))
	if class := cmd >> 13; class != classRegister && class != classMemory {
		return
	}
	opmode := cmd & 0x7f
	if opmode == 0x05 {
		opmode = 0x04 // FSQRT
	}
	src := float.NewFromBytes96(frame.at(fsaveETEMP), binary.BigEndian)
	dst := int(cmd>>7) & 7
	if dyadic040(opmode) {
		f.FP[dst] = float.NewFromBytes96(frame.at(fsaveFPTEMP), binary.BigEndian)
	}
	f.arithmetic(opmode, dst, src, 0)
}

// e1Exceptions are the arithmetic exceptions the MC68040 detects in its
// conversion unit (E1): a signaling NaN, an operand error and a division
// by zero. The others (overflow, underflow and inexact, E3) keep the
// MC68881's model.
const e1Exceptions = SNAN | OPERR | DZ

// reducedArithmeticException completes a register-to-register or
// memory-to-register instruction that raised an enabled E1 exception, as
// the real MC68040 does: the destination register keeps its value dst, and
// the exception is pending for the next floating-point instruction, a
// pre-instruction exception. The next FSAVE saves the 52-byte frame the
// FPSP's handlers read: E1, CMDREG1B, the source in ETEMP and, for a dyadic
// operation, the destination in FPTEMP, with their tags.
func (f *FPU) reducedArithmeticException(cmd uint16, src, dst float.X80) {
	if uint8(f.FPSR>>8)&uint8(f.FPCR>>8)&e1Exceptions == 0 {
		return
	}
	opmode := cmd & 0x7f
	if base, _, ok := rounded040(opmode); ok {
		opmode = base
	}
	f.FP[(cmd>>7)&7] = dst
	if cmd&0x7f == 0x04 { // FSQRT shows as $5 in CMDREG1B
		cmd++
	}
	b := f.stateFrame(unimpFrameSize, cmd)
	b.putExtended(fsaveETEMP, src)
	b.at(fsaveSTAG)[0] = tag(src)
	if dyadic040(opmode) {
		b.putExtended(fsaveFPTEMP, dst)
		b.at(fsaveDTAG)[0] = tag(dst)
	}
	b.at(fsaveEByte)[0] = fsaveE1
}

// reducedStoreException returns the Trap of an FMOVE of x to memory or a
// data register in format that raised exc, or nil. A signaling NaN or an
// operand error takes a post-instruction exception, format $3, after the
// operand out is stored: when enabled, and for a conversion to an integer
// always, so the FPSP can correct the integer the MC68040 stores. The next
// FSAVE saves the 52-byte frame with E1 and T, CMDREG1B, and x in ETEMP and
// FPTEMP.
func (f *FPU) reducedStoreException(cmd uint16, format Format, x float.X80, exc uint8, out []byte) error {
	exc &= SNAN | OPERR
	integer := format == FormatLong || format == FormatWord || format == FormatByte
	if exc == 0 || !integer && exc&uint8(f.FPCR>>8) == 0 {
		return nil
	}
	b := f.stateFrame(unimpFrameSize, cmd)
	b.putExtended(fsaveETEMP, x)
	b.at(fsaveSTAG)[0] = tag(x)
	b.putExtended(fsaveFPTEMP, x)
	b.at(fsaveEByte)[0] = fsaveE1
	b.at(fsaveTByte)[0] = fsaveT
	f.pending = 0 // taken now, not before the next instruction
	vector := VectorOPERR
	if exc&SNAN != 0 {
		vector = VectorSNAN
	}
	return &Trap{Vector: vector, Format: 3, Out: out}
}
