package m68kemu

import (
	"errors"
	"fmt"
)

// Model selects the member of the 68000 family a CPU emulates. Pass it to
// NewCPU with WithModel.
type Model int

const (
	M68000 Model = iota
	M68010
	M68020
	M68030
	M68040
	modelCount
)

// ErrModelUnsupported is returned by NewCPU for a model it does not know.
var ErrModelUnsupported = errors.New("m68kemu: CPU model not supported")

// ErrBusInUse is returned by NewCPU for a bus that already serves another
// CPU. Every CPU needs its own Bus: the bus charges its wait states to the
// CPU and tells it when its memory map changes.
var ErrBusInUse = errors.New("m68kemu: bus already serves a CPU")

var modelNames = [modelCount]string{"MC68000", "MC68010", "MC68020", "MC68030", "MC68040"}

func (m Model) String() string {
	if m < 0 || m >= modelCount {
		return fmt.Sprintf("Model(%d)", int(m))
	}
	return modelNames[m]
}

// addressMask returns the address bits model m drives: 24 on the MC68000
// and MC68010, 32 from the MC68020 on.
func (m Model) addressMask() uint32 {
	if m >= M68020 {
		return 0xffffffff
	}
	return 0xffffff
}

// srMask returns the SR bits model m implements: T1, S, the interrupt mask
// and the CCR, and from the MC68020 on also T0 and M. The others read as
// zero.
func (m Model) srMask() uint16 {
	if m >= M68020 {
		return 0xf71f
	}
	return 0xa71f
}

// implemented reports whether NewCPU accepts model m.
func (m Model) implemented() bool {
	return m >= M68000 && m <= M68040
}

// WithModel selects the CPU model; the default is M68000. NewCPU returns
// ErrModelUnsupported for a model that is not implemented yet.
func WithModel(m Model) Option {
	return func(c *cpuConfig) { c.model = m }
}

// Model returns the model the CPU emulates.
func (cpu *CPU) Model() Model {
	return cpu.model
}
