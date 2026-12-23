package m68kemu

// Size is the size of an access or operand in bytes.
type Size uint32

// The operand sizes of the 68000 family.
const (
	Byte Size = 1
	Word Size = 2
	Long Size = 4
)

func (s Size) mask() uint32 {
	switch s {
	case Byte:
		return 0xff
	case Word:
		return 0xffff
	default:
		return 0xffffffff
	}
}

func (s Size) signBit() uint32 {
	switch s {
	case Byte:
		return 0x80
	case Word:
		return 0x8000
	default:
		return 0x80000000
	}
}

func (s Size) isZero(value uint32) bool {
	return value&s.mask() == 0
}

func (s Size) isNegative(value uint32) bool {
	return value&s.signBit() != 0
}

var opSizes = []Size{Byte, Word, Long, Byte, Byte, Word, Long}

func operandSizeFromOpmode(opmode uint16) Size {
	return opSizes[opmode&0x7]
}

func operandSizeFromOpcode(ir uint16) Size {
	return opcodeMetaTable[ir].opSize
}

func addressRegisterStep(reg uint16, size Size) uint32 {
	if size == Byte && reg == 7 {
		return 2
	}
	return uint32(size)
}
