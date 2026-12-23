package cir

import (
	"encoding/binary"

	"github.com/jenska/m68kemu"
	"github.com/jenska/m68kemu/fpu"
)

// CIR offsets of the coprocessor interface registers.
const (
	cirResponse           = 0x00
	cirControl            = 0x02
	cirSave               = 0x04
	cirRestore            = 0x06
	cirOperationWord      = 0x08
	cirCommand            = 0x0a
	cirCondition          = 0x0e
	cirOperand            = 0x10
	cirRegisterSelect     = 0x14
	cirInstructionAddress = 0x18
	cirOperandAddress     = 0x1c
	cirSize               = 0x20
)

// Response primitives. $8900 (busy) and bit 15 (come again) are what real
// 68881 software checks; the other encodings are not verified against the
// MC68881/MC68882 User's Manual (see doc/fpu.md).
const (
	responseIdle       = 0x0802 // null primitive, processing finished
	responseBusy       = 0x8900 // null primitive, come again
	comeAgain          = 0x8000
	toCPU              = 0x2000 // DR: the coprocessor sends data
	transferData       = 0x1000 // evaluate effective address and transfer data
	transferRegister   = 0x0c00 // transfer single main processor register
	transferMultiple   = 0x0100 // transfer multiple coprocessor registers
	responseException  = 0x1c00 // take pre-instruction exception, + vector
	responseCondition  = 0x0800 // null primitive, condition result in bit 0
	fLineVector        = 11
	controlAcknowledge = 0x0002 // control CIR: exception acknowledge (XA)
	controlAbort       = 0x0001 // control CIR: abort (AB)
	restoreInvalid     = 0x0002 // restore CIR after an invalid frame format
)

const (
	phaseIdle = iota
	phaseRegister
	phaseInput
	phaseOutput
	phaseSave
	phaseRestore
)

// Command classes, bits 15-13 of a command word: FMOVEM of data registers
// to and from the FPU.
const (
	classLoadRegisters  = 6
	classStoreRegisters = 7
)

// CIR is the memory-mapped coprocessor interface of an MC68881 or MC68882,
// as 68000 machines use it: a bus device whose coprocessor interface
// registers sit at Base+$00 to Base+$1F. The Atari Mega ST (SFP004) and Mega
// STE use base $FFFA40.
//
// Software writes a command word to the command CIR, reads the response CIR
// and moves operands through the operand CIR. Without a Clock every command
// finishes at once, so the response is never busy.
type CIR struct {
	FPU  *fpu.FPU
	Base uint32
	// Clock, if set, returns the elapsed FPU clock cycles, for example the
	// Cycles method of the CPU when both run at the same clock. A command
	// then takes the time the FPU's Coprocessor.Cycles gives, and while it
	// runs the response CIR reads $8900, the busy primitive software polls
	// on. Commands queue behind each other; the CPU runs concurrently. A
	// clock that goes backwards, as a CPU's does at reset, makes the FPU
	// idle.
	Clock func() uint64

	busyUntil uint64 // clock at which the last command finishes
	lastClock uint64

	// cp is FPU's command interface, made again when FPU changes.
	cp *fpu.Coprocessor

	response uint16
	phase    int
	// The current command: its command word, the data register it needs or
	// -1, that register's value, and the bytes it reads and writes.
	cmd           uint16
	register      int
	dynamic       uint32
	inLen, outLen int
	data          []byte // operand bytes received or still to send
	// in backs data while operand bytes come in, so they need no
	// allocation: up to 96 for FMOVEM of all eight registers.
	in     [96]byte
	header uint32 // FRESTORE frame header

	restoreStatus  uint16
	registerSelect uint16
	operationWord  uint16
	operandAddress uint32
	instruction    uint32
}

// New returns the coprocessor interface of f at base.
func New(f *fpu.FPU, base uint32) *CIR {
	c := &CIR{FPU: f, Base: base & 0xffffff}
	c.idle()
	return c
}

// AddressRange implements m68kemu.AddressRangeDevice.
func (c *CIR) AddressRange() (uint32, uint32) { return c.Base, c.Base + cirSize - 1 }

// Reset resets the FPU, as the 68000 RESET line does.
func (c *CIR) Reset() {
	c.FPU.Reset()
	c.idle()
	c.busyUntil = 0
}

// coprocessor returns the command interface of FPU.
func (c *CIR) coprocessor() *fpu.Coprocessor {
	if c.cp == nil || c.cp.FPU != c.FPU {
		c.cp = c.FPU.Coprocessor()
	}
	return c.cp
}

// now returns the clock, or 0 without one.
func (c *CIR) now() uint64 {
	if c.Clock == nil {
		return 0
	}
	now := c.Clock()
	if now < c.lastClock {
		c.busyUntil = 0
	}
	c.lastClock = now
	return now
}

// busy reports whether the FPU is still executing a command.
func (c *CIR) busy() bool {
	return c.now() < c.busyUntil
}

// occupy makes the FPU busy for the time the current command takes, after
// the commands before it.
func (c *CIR) occupy() {
	if c.Clock == nil {
		return
	}
	c.busyUntil = max(c.now(), c.busyUntil) + uint64(c.coprocessor().Cycles(c.cmd, c.dynamic))
}

func (c *CIR) idle() {
	c.phase, c.data, c.response = phaseIdle, nil, responseIdle
}

// exception ends the current command and asks the CPU to take vector.
func (c *CIR) exception(vector uint16) {
	c.phase, c.data, c.response = phaseIdle, nil, responseException|vector
}

// isOperand reports whether an access of size s at offset hits the operand
// CIR: a word or long at either of its words, or any of its bytes.
func isOperand(s m68kemu.Size, offset uint32) bool {
	return offset == cirOperand || offset == cirOperand+2 || (s == m68kemu.Byte && offset >= cirOperand && offset < cirOperand+4)
}

// multiple reports whether the current command is an FMOVEM of data
// registers, which transfers 12 bytes per register.
func (c *CIR) multiple() bool {
	return c.cmd>>13 >= classLoadRegisters
}

// registerList returns the register list of an FMOVEM: from the command
// word, or with bit 11 set from the data register.
func (c *CIR) registerList() uint8 {
	if c.cmd&0x0800 != 0 {
		return uint8(c.dynamic)
	}
	return uint8(c.cmd)
}

// Read implements m68kemu.Device.
func (c *CIR) Read(s m68kemu.Size, address uint32) (uint32, error) {
	offset := (address & 0xffffff) - c.Base
	switch {
	case isOperand(s, offset):
		return c.readOperand(int(s)), nil
	case offset == cirResponse:
		if c.busy() {
			return responseBusy, nil
		}
		return uint32(c.response), nil
	case offset == cirSave:
		return uint32(c.save()), nil
	case offset == cirRestore:
		return uint32(c.restoreStatus), nil
	case offset == cirRegisterSelect:
		return uint32(c.registerSelect), nil
	case offset == cirOperandAddress:
		return c.operandAddress >> 16, nil
	case offset == cirOperandAddress+2:
		return c.operandAddress & 0xffff, nil
	}
	return 0, nil
}

// Write implements m68kemu.Device.
func (c *CIR) Write(s m68kemu.Size, address uint32, value uint32) error {
	offset := (address & 0xffffff) - c.Base
	v := uint16(value)
	switch {
	case isOperand(s, offset):
		c.writeOperand(int(s), value)
	case offset == cirCommand:
		c.command(v)
	case offset == cirCondition:
		c.condition(v)
	case offset == cirControl:
		if v&controlAcknowledge != 0 {
			c.FPU.AcknowledgeException()
		}
		if v&controlAbort != 0 {
			c.idle()
		}
	case offset == cirRestore:
		c.restore(v)
	case offset == cirOperationWord:
		c.operationWord = v
	case offset == cirInstructionAddress:
		c.instruction = c.instruction&0xffff | uint32(v)<<16
	case offset == cirInstructionAddress+2:
		c.instruction = c.instruction&0xffff0000 | uint32(v)
		c.FPU.SetInstructionAddress(c.instruction)
	case offset == cirOperandAddress:
		c.operandAddress = c.operandAddress&0xffff | uint32(v)<<16
	case offset == cirOperandAddress+2:
		c.operandAddress = c.operandAddress&0xffff0000 | uint32(v)
	}
	return nil
}

// command starts the general instruction cmd. An enabled exception from an
// earlier instruction is reported first, and the command is not executed.
func (c *CIR) command(cmd uint16) {
	if vector, ok := c.FPU.PendingException(); ok {
		c.exception(uint16(vector))
		return
	}
	register, err := c.coprocessor().Decode(cmd)
	if err != nil {
		c.exception(fLineVector)
		return
	}
	c.cmd, c.register, c.dynamic, c.data = cmd, register, 0, nil
	if register >= 0 {
		c.phase = phaseRegister
		c.response = comeAgain | transferRegister | uint16(register)
		return
	}
	c.start()
}

// start runs the command once the dynamic register value, if any, is known.
func (c *CIR) start() {
	c.inLen, c.outLen = c.coprocessor().Operands(c.cmd, c.dynamic)
	if c.multiple() {
		c.registerSelect = uint16(c.registerList()) << 8
	}
	if c.inLen > 0 {
		c.phase, c.data = phaseInput, nil
		c.response = comeAgain | transferPrimitive(c.multiple(), c.inLen)
		return
	}
	c.execute(nil)
}

func transferPrimitive(multiple bool, length int) uint16 {
	if multiple {
		return transferMultiple | 12
	}
	return transferData | uint16(length)
}

func (c *CIR) execute(in []byte) {
	out, err := c.coprocessor().Execute(c.cmd, c.dynamic, in)
	if err != nil {
		c.exception(fLineVector)
		return
	}
	if c.cmd>>13 == classStoreRegisters && c.cmd&0x1000 == 0 {
		// Execute puts the registers of a predecrement FMOVEM in memory
		// order, FP0 lowest, for the 68020's coprocessor interface. The
		// CIR sends them in transfer order, FP7 first, and the 68000
		// software stores them downwards.
		reverseRegisters(out)
	}
	c.occupy()
	if len(out) == 0 {
		c.idle()
		return
	}
	c.phase, c.data = phaseOutput, out
	c.response = comeAgain | toCPU | transferPrimitive(c.multiple(), len(out))
}

// reverseRegisters reverses the order of the 12-byte registers in out.
func reverseRegisters(out []byte) {
	for i, j := 0, len(out)-12; i < j; i, j = i+12, j-12 {
		var tmp [12]byte
		copy(tmp[:], out[i:i+12])
		copy(out[i:i+12], out[j:j+12])
		copy(out[j:j+12], tmp[:])
	}
}

func (c *CIR) condition(pred uint16) {
	if vector, ok := c.FPU.PendingException(); ok {
		c.response = responseException | uint16(vector)
		return
	}
	result, err := c.FPU.Condition(pred & 0x3f)
	if err != nil {
		c.response = responseException | fLineVector
		return
	}
	c.response = responseCondition
	if result {
		c.response |= 1
	}
}

// writeOperand takes size bytes of value for the current transfer. The
// operand CIR is a byte stream: the 68000 bus splits a long access into two
// word accesses.
func (c *CIR) writeOperand(size int, value uint32) {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], value<<(32-8*size))
	if c.data == nil {
		c.data = c.in[:0]
	}
	c.data = append(c.data, b[:size]...)
	switch c.phase {
	case phaseRegister:
		if len(c.data) >= 4 {
			c.dynamic = binary.BigEndian.Uint32(c.data)
			c.data = nil
			c.start()
		}
	case phaseInput:
		if len(c.data) >= c.inLen {
			c.execute(c.data)
		}
	case phaseRestore:
		if size := int(c.header >> 16 & 0xff); len(c.data) >= size {
			c.finishRestore(append(binary.BigEndian.AppendUint32(nil, c.header), c.data[:size]...))
		}
	default:
		c.data = nil
	}
}

// readOperand returns the next size bytes of the current transfer.
func (c *CIR) readOperand(size int) uint32 {
	if c.phase != phaseOutput && c.phase != phaseSave {
		return 0
	}
	var b [4]byte
	n := copy(b[:size], c.data)
	c.data = c.data[n:]
	if len(c.data) == 0 {
		c.idle()
	}
	return binary.BigEndian.Uint32(b[:]) >> (32 - 8*size)
}

// save starts an FSAVE: it returns the frame's format word (version and
// size) and queues the rest of the frame for the operand CIR.
func (c *CIR) save() uint16 {
	frame := c.FPU.Save()
	header := binary.BigEndian.Uint32(frame)
	if len(frame) > 4 {
		c.phase, c.data = phaseSave, frame[4:]
	} else {
		c.idle()
	}
	return uint16(header >> 16)
}

// restore starts an FRESTORE with the frame's format word. The rest of the
// frame follows through the operand CIR.
func (c *CIR) restore(format uint16) {
	c.header = uint32(format) << 16
	if format>>8 == 0 || format&0xff == 0 {
		c.finishRestore(binary.BigEndian.AppendUint32(nil, c.header))
		return
	}
	c.phase, c.data = phaseRestore, nil
}

func (c *CIR) finishRestore(frame []byte) {
	c.restoreStatus = uint16(c.header >> 16)
	if err := c.FPU.Restore(frame); err != nil {
		c.restoreStatus = restoreInvalid
	}
	c.idle()
}
