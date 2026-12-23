package m68kemu

import (
	"fmt"
	"sync"
)

// opcodeSet is the immutable dispatch table for one model, shared by every
// CPU of that model.
type opcodeSet struct {
	handlers [0x10000]instruction
	cycles   [0x10000]uint32
}

// tableBuilder fills an opcodeSet; registrars can branch on model.
type tableBuilder struct {
	model Model
	set   *opcodeSet
}

// registrars fill an opcodeSet in this order. add panics on a slot that is
// already taken; only replace overwrites one, from a later registrar.
var registrars = []func(*tableBuilder){
	registerArithmetic,
	registerCompare,
	registerAddxSubxNegx,
	registerBCD,
	registerClrTst,
	registerLogical,
	registerBitOps,
	registerShiftRotate,
	registerBranches,
	registerJumpLink,
	registerSubroutine,
	registerMoves,
	registerMovem,
	registerMovep,
	registerLeaPea,
	registerSystem,
	registerTrap,
	register68010,
	register68020,
	register68040,
}

var opcodeSets [modelCount]struct {
	once sync.Once
	set  *opcodeSet
}

// opcodesFor returns the dispatch table of model m, building it on first use
// from every registrar. A word without a handler raises the
// illegal-instruction exception (or line A/F) like on the real CPU.
func opcodesFor(m Model) *opcodeSet {
	entry := &opcodeSets[m]
	entry.once.Do(func() {
		b := tableBuilder{model: m, set: new(opcodeSet)}
		for _, register := range registrars {
			register(&b)
		}
		entry.set = b.set
	})
	return entry.set
}

// add registers ins for each opcode value that matches the mask and whose
// effective address is allowed by eaMask, and records the precomputed cycle
// count from calc. It panics on a slot that is already taken.
func (b *tableBuilder) add(ins instruction, match, mask uint16, eaMask uint16, calc cycleCalculator) {
	b.fill(ins, match, mask, eaMask, calc, false)
}

// replace is add for slots that an earlier registrar filled for every model
// and a later model uses differently: Bcc with the displacement $FF, which
// is Bcc.L from the MC68020 on, and F-line words of the MC68040. It
// overwrites them.
func (b *tableBuilder) replace(ins instruction, match, mask uint16, eaMask uint16, calc cycleCalculator) {
	b.fill(ins, match, mask, eaMask, calc, true)
}

func (b *tableBuilder) fill(ins instruction, match, mask uint16, eaMask uint16, calc cycleCalculator, overwrite bool) {
	for value := uint16(0); ; {
		index := match | value
		if validEA(index, eaMask) {
			if b.set.handlers[index] != nil && !overwrite {
				panic(fmt.Errorf("m68kemu: instruction 0x%04x already registered (existing %p new %p)", index, b.set.handlers[index], ins))
			}
			b.set.handlers[index] = ins
			if calc != nil {
				b.set.cycles[index] = calc(index)
			}
		}

		value = ((value | mask) + 1) & ^mask
		if value == 0 {
			break
		}
	}
}
