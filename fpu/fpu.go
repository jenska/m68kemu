// Package fpu emulates the MC68881 and MC68882 floating-point coprocessors.
//
// The FPU core executes the coprocessor's general instructions from their
// command words and moves operands as bytes in memory format, so it does not
// depend on the CPU. CIR wraps it in the memory-mapped coprocessor interface
// that 68000 machines such as the Atari Mega ST and Mega STE use;
// FPU.Coprocessor attaches it to an MC68020 or MC68030. The MC68040's
// on-chip FPU is the same engine, built into the CPU.
//
// An FPU must not be used from several goroutines at once.
package fpu

import "github.com/jenska/m68kemu/internal/fpcore"

// FPU is the state of one MC68881, MC68882 or MC68040 FPU.
type FPU = fpcore.FPU

// Model selects the FPU. The models differ in the FSAVE frames.
type Model = fpcore.Model

const (
	MC68881 = fpcore.MC68881
	MC68882 = fpcore.MC68882
	// MC68040 is the MC68040's on-chip FPU, which the MC68040 CPU model
	// creates itself.
	MC68040 = fpcore.MC68040
)

// New returns an FPU of model m in its reset state.
func New(m Model) *FPU { return fpcore.New(m) }

// Coprocessor is an FPU attached through the MC68020 coprocessor interface,
// as FPU.Coprocessor returns it; it implements m68kemu.Coprocessor and
// m68kemu.CoprocessorTiming.
type Coprocessor = fpcore.Coprocessor

// Operation is a decoded command word: what the FPU reads from and writes to
// the CPU when it executes the command.
type Operation = fpcore.Operation

// Decode decodes the command word of a general instruction.
func Decode(cmd uint16) (Operation, error) { return fpcore.Decode(cmd) }

// Format is an operand format, bits 12-10 of a command word.
type Format = fpcore.Format

const (
	FormatLong          = fpcore.FormatLong
	FormatSingle        = fpcore.FormatSingle
	FormatExtended      = fpcore.FormatExtended
	FormatPacked        = fpcore.FormatPacked
	FormatWord          = fpcore.FormatWord
	FormatDouble        = fpcore.FormatDouble
	FormatByte          = fpcore.FormatByte
	FormatPackedDynamic = fpcore.FormatPackedDynamic
)

// Exception bits, as they appear in the FPCR exception enable byte and the
// FPSR exception status byte.
const (
	BSUN  = fpcore.BSUN
	SNAN  = fpcore.SNAN
	OPERR = fpcore.OPERR
	OVFL  = fpcore.OVFL
	UNFL  = fpcore.UNFL
	DZ    = fpcore.DZ
	INEX2 = fpcore.INEX2
	INEX1 = fpcore.INEX1
)

// FPSR condition code bits.
const (
	CCN   = fpcore.CCN
	CCZ   = fpcore.CCZ
	CCI   = fpcore.CCI
	CCNaN = fpcore.CCNaN
)

// Exception vectors.
const (
	VectorBSUN  = fpcore.VectorBSUN
	VectorINEX  = fpcore.VectorINEX
	VectorDZ    = fpcore.VectorDZ
	VectorUNFL  = fpcore.VectorUNFL
	VectorOPERR = fpcore.VectorOPERR
	VectorOVFL  = fpcore.VectorOVFL
	VectorSNAN  = fpcore.VectorSNAN
)

var (
	// ErrUnimplemented is returned for a command word the FPU does not
	// implement.
	ErrUnimplemented = fpcore.ErrUnimplemented
	// ErrFrameFormat is returned by FPU.Restore for a frame it does not
	// accept.
	ErrFrameFormat = fpcore.ErrFrameFormat
)
