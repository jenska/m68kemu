package m68kemu

type (
	ea interface {
		init(cpu *CPU, o Size) (modifier, error)
		computedAddress() uint32
	}

	modifier interface {
		computedAddress() uint32
		read() (uint32, error)
		write(uint32) error
	}

	eaRegister struct {
		areg func(cpu *CPU) *uint32
		cpu  *CPU
		size Size
	}

	eaRegisterIndirect struct {
		eaRegister
		address uint32
	}

	eaPostIncrement struct {
		eaRegisterIndirect
	}

	eaPreDecrement struct {
		eaRegisterIndirect
	}

	eaDisplacement struct {
		eaRegisterIndirect
	}

	eaIndirectIndex struct {
		eaRegisterIndirect
		index func(cpu *CPU, a uint32) (uint32, error)
	}

	eaAbsolute struct {
		cpu     *CPU
		eaSize  Size
		size    Size
		address uint32
	}

	eaPCDisplacement struct {
		eaDisplacement
	}

	eaPCIndirectIndex struct {
		eaIndirectIndex
	}

	eaImmediate struct {
		value uint32
	}

	eaStatusRegister struct {
		size Size
		sr   *uint16
	}
)

var (
	// eaCycleTable is the effective address calculation time for a byte or
	// word operand (M68000 User's Manual table 8-1). A long operand takes 4
	// cycles more for every mode that accesses memory or an immediate.
	eaCycleTable = [8][8]uint32{
		{0, 0, 0, 0, 0, 0, 0, 0},         // Dn
		{0, 0, 0, 0, 0, 0, 0, 0},         // An
		{4, 4, 4, 4, 4, 4, 4, 4},         // (An)
		{4, 4, 4, 4, 4, 4, 4, 4},         // (An)+
		{6, 6, 6, 6, 6, 6, 6, 6},         // -(An)
		{8, 8, 8, 8, 8, 8, 8, 8},         // (d16,An)
		{10, 10, 10, 10, 10, 10, 10, 10}, // (d8,An,Xn)
		{8, 12, 8, 10, 4, 0, 0, 0},       // (xxx).W, (xxx).L, (d16,PC), (d8,PC,Xn), #<data>
	}

	opcodeMetaTable [0x10000]opcodeMeta
)

// eaTables holds, for the source, the alternative source (SR in place of
// immediate data) and the destination of an instruction, one operand object
// per addressing mode. An object keeps the state of the operand being
// resolved, so every CPU has its own tables; sharing them would let CPUs in
// different goroutines overwrite each other's operands. The objects are
// stored in the tables themselves, inside the cpu struct, so they sit next
// to each other in memory. init must run once the cpu is at its final
// address.
type eaTables struct {
	src, src2, dst eaTable
}

// eaModeCount is the number of operand indexes: modes 0-6 and the mode 7
// variants up to immediate data (srcIndex and dstIndex in opcodeMeta).
const eaModeCount = 12

type eaTable struct {
	modes   [eaModeCount]ea
	dn, an  eaRegister
	ind     eaRegisterIndirect
	postInc eaPostIncrement
	preDec  eaPreDecrement
	disp    eaDisplacement
	index   eaIndirectIndex
	absW    eaAbsolute
	absL    eaAbsolute
	pcDisp  eaPCDisplacement
	pcIndex eaPCIndirectIndex
	imm     eaImmediate
	sr      eaStatusRegister
}

func (t *eaTables) init(m Model) {
	index := ix68000
	if m >= M68020 {
		index = ix68020
	}
	t.src.init(dy, ay, false, index)
	t.src2.init(dy, ay, true, index)
	t.dst.init(dx, ax, true, index)
}

// init wires the table for operands whose register field selects dreg or
// areg; the last mode 7 slot is SR when statusRegister is set, immediate data
// otherwise.
func (t *eaTable) init(dreg, areg func(*CPU) *uint32, statusRegister bool, index func(*CPU, uint32) (uint32, error)) {
	t.dn.areg, t.an.areg = dreg, areg
	t.ind.areg, t.postInc.areg, t.preDec.areg, t.disp.areg, t.index.areg = areg, areg, areg, areg, areg
	t.index.index, t.pcIndex.index = index, index
	t.absW.eaSize, t.absL.eaSize = Word, Long
	var last ea = &t.imm
	if statusRegister {
		last = &t.sr
	}
	t.modes = [eaModeCount]ea{&t.dn, &t.an, &t.ind, &t.postInc, &t.preDec, &t.disp, &t.index,
		&t.absW, &t.absL, &t.pcDisp, &t.pcIndex, last}
}

type opcodeMeta struct {
	x        uint8
	y        uint8
	srcMode  uint8
	srcIndex uint8
	dstMode  uint8
	dstIndex uint8
	opSize   Size
	// prefetchOrder is when the MC68000 prefetches, for this opcode, the
	// word two ahead of the next instruction relative to its operand writes.
	prefetchOrder prefetchOrder
}

func init() {
	for opcode := range len(opcodeMetaTable) {
		ir := uint16(opcode)
		srcMode := (ir >> 3) & 0x7
		srcIndex := srcMode
		if srcMode == 7 {
			srcIndex += ir & 0x7
		}

		dstMode := (ir >> 6) & 0x7
		dstIndex := dstMode
		if dstMode == 7 {
			dstIndex += (ir >> 9) & 0x7
		}

		opcodeMetaTable[opcode] = opcodeMeta{
			x:        uint8((ir >> 9) & 0x7),
			y:        uint8(ir & 0x7),
			srcMode:  uint8(srcMode),
			srcIndex: uint8(srcIndex),
			dstMode:  uint8(dstMode),
			dstIndex: uint8(dstIndex),
			opSize:   opSizes[(ir>>6)&0x3],

			prefetchOrder: prefetchOrderOf(ir),
		}
	}
}

func (cpu *CPU) resolveSrcEA(o Size) (modifier, error) {
	meta := opcodeMetaTable[cpu.regs.IR]
	return cpu.operands.src.modes[meta.srcIndex].init(cpu, o)
}

func (cpu *CPU) resolveSrcEA2(o Size) (modifier, error) {
	meta := opcodeMetaTable[cpu.regs.IR]
	return cpu.operands.src2.modes[meta.srcIndex].init(cpu, o)
}

func (cpu *CPU) resolveDstEA(o Size) (modifier, error) {
	meta := opcodeMetaTable[cpu.regs.IR]
	return cpu.operands.dst.modes[meta.dstIndex].init(cpu, o)
}

func x(ir uint16) uint16 { return uint16(opcodeMetaTable[ir].x) }
func y(ir uint16) uint16 { return uint16(opcodeMetaTable[ir].y) }

func dx(cpu *CPU) *uint32 { return &cpu.regs.D[x(cpu.regs.IR)] }
func dy(cpu *CPU) *uint32 { return &cpu.regs.D[y(cpu.regs.IR)] }

func ax(cpu *CPU) *uint32 { return &cpu.regs.A[x(cpu.regs.IR)] }
func ay(cpu *CPU) *uint32 { return &cpu.regs.A[y(cpu.regs.IR)] }

// -------------------------------------------------------------------
// register direct

func (ea *eaRegister) init(cpu *CPU, o Size) (modifier, error) {
	ea.cpu, ea.size = cpu, o
	return ea, nil
}

func (ea *eaRegister) read() (uint32, error) {
	return *ea.areg(ea.cpu) & ea.size.mask(), nil
}

func (ea *eaRegister) write(v uint32) error {
	reg := ea.areg(ea.cpu)
	mask := ea.size.mask()
	*reg = (*reg & ^mask) | (v & mask)
	return nil
}

func (ea *eaRegister) computedAddress() uint32 {
	panic("m68kemu: no address in register addressing mode")
}

// -------------------------------------------------------------------
// Address register indirect

func (ea *eaRegisterIndirect) init(cpu *CPU, o Size) (modifier, error) {
	ea.cpu, ea.size, ea.address = cpu, o, *ea.areg(cpu)
	return ea, nil
}

func (ea *eaRegisterIndirect) read() (uint32, error) {
	return ea.cpu.read(ea.size, ea.address)
}

func (ea *eaRegisterIndirect) write(v uint32) error {
	return ea.cpu.writeOperand(ea.size, ea.address, v)
}

func (ea *eaRegisterIndirect) computedAddress() uint32 {
	return ea.address
}

// -------------------------------------------------------------------
// Post increment

func (ea *eaPostIncrement) init(cpu *CPU, o Size) (modifier, error) {
	ea.cpu, ea.size, ea.address = cpu, o, *ea.areg(cpu)
	incr := uint32(o)
	if o == Byte && ea.areg(cpu) == &cpu.regs.A[7] {
		incr = 2
	}
	*ea.areg(cpu) += incr
	return ea, nil
}

// -------------------------------------------------------------------
// Pre decrement

func (ea *eaPreDecrement) init(cpu *CPU, o Size) (modifier, error) {
	decr := uint32(o)
	if o == Byte && ea.areg(cpu) == &cpu.regs.A[7] {
		decr = 2
	}
	*ea.areg(cpu) -= decr
	ea.cpu, ea.size, ea.address = cpu, o, *ea.areg(cpu)
	return ea, nil
}

// -------------------------------------------------------------------
// Displacement

func (ea *eaDisplacement) init(cpu *CPU, o Size) (modifier, error) {
	ea.cpu, ea.size = cpu, o
	offset, err := cpu.popPc(Word)
	if err != nil {
		return nil, err
	}
	ea.address = uint32(int32(*ea.areg(cpu)) + int32(int16(offset)))
	return ea, nil
}

func (ea *eaPCDisplacement) init(cpu *CPU, o Size) (modifier, error) {
	ea.cpu, ea.size = cpu, o
	basePC := cpu.regs.PC
	offset, err := cpu.popPc(Word)
	if err != nil {
		return nil, err
	}
	ea.address = uint32(int32(basePC) + int32(int16(offset)))
	return ea, nil
}

// -------------------------------------------------------------------
// Indirect + index

func (ea *eaIndirectIndex) init(cpu *CPU, o Size) (modifier, error) {
	ea.cpu, ea.size = cpu, o
	address, err := ea.index(cpu, *ea.areg(cpu))
	if err != nil {
		return nil, err
	}
	ea.address = address
	return ea, nil
}

func (ea *eaPCIndirectIndex) init(cpu *CPU, o Size) (modifier, error) {
	ea.cpu, ea.size = cpu, o
	address, err := ea.index(cpu, cpu.regs.PC)
	if err != nil {
		return nil, err
	}
	ea.address = address
	return ea, nil
}

// -------------------------------------------------------------------
// absolute word and long

func (ea *eaAbsolute) init(cpu *CPU, o Size) (modifier, error) {
	ea.cpu, ea.size = cpu, o
	address, err := cpu.popPc(ea.eaSize)
	if err != nil {
		return nil, err
	}
	if ea.eaSize == Word {
		address = uint32(int32(int16(address)))
	}
	ea.address = address
	return ea, nil
}

func (ea *eaAbsolute) read() (uint32, error) {
	return ea.cpu.read(ea.size, ea.address)
}

func (ea *eaAbsolute) write(v uint32) error {
	return ea.cpu.writeOperand(ea.size, ea.address, v)
}

func (ea *eaAbsolute) computedAddress() uint32 {
	return ea.address
}

// -------------------------------------------------------------------
// immediate

func (ea *eaImmediate) init(cpu *CPU, o Size) (modifier, error) {
	// Inlined popImmediate: immediate operands are on the hot path.
	readSize := o
	if o == Byte {
		readSize = Word
	}
	value, err := cpu.popPc(readSize)
	if err != nil {
		return nil, err
	}
	ea.value = value & o.mask()
	return ea, nil
}

func (ea *eaImmediate) read() (uint32, error) {
	return ea.value, nil
}

func (ea *eaImmediate) write(v uint32) error {
	panic("m68kemu: write in immediate addressing mode")
}

func (ea *eaImmediate) computedAddress() uint32 {
	panic("m68kemu: no address in immediate addressing mode")
}

// -------------------------------------------------------------------
// sr

func (ea *eaStatusRegister) init(cpu *CPU, o Size) (modifier, error) {
	ea.sr = &cpu.regs.SR
	return ea, nil
}

func (ea *eaStatusRegister) read() (uint32, error) {
	return uint32(*ea.sr) & ea.size.mask(), nil
}

func (ea *eaStatusRegister) write(v uint32) error {
	mask := uint16(ea.size.mask())
	*ea.sr = (*ea.sr & ^mask) | (uint16(v) & mask)
	return nil
}

func (ea *eaStatusRegister) computedAddress() uint32 {
	panic("m68kemu: no address in status register addressing mode")
}

// -------------------------------------------------------------------
// Indexed addressing modes are encoded as follows:
//
// Base instruction format:
// F E D C B A 9 8 7 6 | 5 4 3 | 2 1 0
// x x x x x x x x x x | 1 1 0 | BASE REGISTER      (An)
//
// Base instruction format for destination EA in move instructions:
// F E D C | B A 9    | 8 7 6 | 5 4 3 2 1 0
// x x x x | BASE REG | 1 1 0 | X X X X X X       (An)
//
// Brief extension format:
//
//	F  |  E D C   |  B  |  A 9  | 8 | 7 6 5 4 3 2 1 0
//
// D/A | REGISTER | W/L | SCALE | 0 |  DISPLACEMENT
//
// Full extension format:
//
//	F     E D C      B     A 9    8   7    6    5 4       3   2 1 0
//
// D/A | REGISTER | W/L | SCALE | 1 | BS | IS | BD SIZE | 0 | I/IS
// BASE DISPLACEMENT (0, 16, 32 bit)                (bd)
// OUTER DISPLACEMENT (0, 16, 32 bit)               (od)
//
// D/A:     0 = Dn, 1 = An                          (Xn)
// W/L:     0 = W (sign extend), 1 = L              (.SIZE)
// SCALE:   00=1, 01=2, 10=4, 11=8                  (*SCALE)
// BS:      0=add base reg, 1=suppress base reg     (An suppressed)
// IS:      0=add index, 1=suppress index           (Xn suppressed)
// BD SIZE: 00=reserved, 01=NULL, 10=Word, 11=Long  (size of bd)
//
// IS I/IS Operation
// 0  000  No Memory Indirect
// 0  001  indir prex with null outer
// 0  010  indir prex with word outer
// 0  011  indir prex with long outer
// 0  100  reserved
// 0  101  indir postx with null outer
// 0  110  indir postx with word outer
// 0  111  indir postx with long outer
// 1  000  no memory indirect
// 1  001  mem indir with null outer
// 1  010  mem indir with word outer
// 1  011  mem indir with long outer
// 1  100-111  reserved
func ix68000(c *CPU, a uint32) (uint32, error) {
	ext, err := c.popPc(Word)
	if err != nil {
		return 0, err
	}

	indexReg := (ext >> 12) & 0x7
	useAddressReg := (ext & 0x8000) != 0
	useLong := (ext & 0x0800) != 0
	displacement := int32(int8(ext))

	var index int32
	if useAddressReg {
		index = int32(c.regs.A[indexReg])
	} else {
		index = int32(c.regs.D[indexReg])
	}
	if !useLong {
		index = int32(int16(index))
	}

	return uint32(int32(a) + index + displacement), nil
}

// indexedAddress returns the address of an indexed operand, (d8,An,Xn) or
// (d8,PC,Xn) and on the MC68020 also the full extension word modes, with
// base the value of An or the address of the extension word.
func (c *CPU) indexedAddress(base uint32) (uint32, error) {
	if c.model >= M68020 {
		return ix68020(c, base)
	}
	return ix68000(c, base)
}

// ix68020 decodes an MC68020 index extension word. In the brief format the
// index is scaled by 1, 2, 4 or 8 (bits 10-9). The full format (bit 8 set)
// can suppress the base (BS, bit 7) and the index (IS, bit 6), adds a null,
// word or long base displacement (BD SIZE, bits 5-4) and, selected by I/IS
// (bits 2-0), reads the address from memory before (preindexed) or after
// (postindexed) adding the index, then adds a null, word or long outer
// displacement. Reserved encodings raise the illegal-instruction exception.
func ix68020(c *CPU, base uint32) (uint32, error) {
	ext, err := c.popPc(Word)
	if err != nil {
		return 0, err
	}
	reg := (ext >> 12) & 7
	var index uint32
	if ext&0x8000 != 0 {
		index = c.regs.A[reg]
	} else {
		index = c.regs.D[reg]
	}
	if ext&0x0800 == 0 {
		index = uint32(int32(int16(index)))
	}
	index <<= (ext >> 9) & 3

	if ext&0x0100 == 0 { // brief format
		return base + index + uint32(int32(int8(ext))), nil
	}

	iis := ext & 7
	if ext&0x0008 != 0 || ext&0x0030 == 0 || (ext&0x0040 != 0 && iis >= 4) || iis == 4 {
		if err := c.exception(XIllegal); err != nil {
			return 0, err
		}
		return 0, errExceptionTaken
	}
	if ext&0x0080 != 0 { // base suppressed
		base = 0
	}
	if ext&0x0040 != 0 { // index suppressed
		index = 0
	}
	bd, err := c.displacement((ext >> 4) & 3)
	if err != nil {
		return 0, err
	}
	if iis == 0 {
		return base + bd + index, nil
	}

	address := base + bd
	if iis < 4 { // preindexed
		address += index
	}
	address, err = c.read(Long, address)
	if err != nil {
		return 0, err
	}
	if iis >= 4 { // postindexed
		address += index
	}
	od, err := c.displacement(iis & 3)
	if err != nil {
		return 0, err
	}
	return address + od, nil
}

// displacement reads a base or outer displacement of a full extension word:
// size 1 is null, 2 a sign-extended word, 3 a long.
func (c *CPU) displacement(size uint32) (uint32, error) {
	switch size {
	case 2:
		d, err := c.popPc(Word)
		return uint32(int32(int16(d))), err
	case 3:
		return c.popPc(Long)
	}
	return 0, nil
}

func eaAccessCycles(mode, reg uint16, size Size) uint32 {
	cycles := eaCycleTable[mode][reg]
	if size == Long && cycles != 0 {
		cycles += 4
	}
	return cycles
}
