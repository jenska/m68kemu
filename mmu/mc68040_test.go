package mmu_test

import (
	"testing"

	"github.com/jenska/m68kemu"
	"github.com/jenska/m68kemu/mmu"

	asm "github.com/jenska/m68kasm"
)

// The MC68040 tests use a three-level tree for 4 KB pages: the root table
// at $28000, one pointer table at $28200 and one page table at $28400,
// which map the first 256 KB one-to-one except for a few pages.
const (
	root040    = 0x28000
	pointer040 = 0x28200
	pages040   = 0x28400
	global040  = 0x14000 // page with the G bit
	super040   = 0x13000 // supervisor-only page
)

func page040(page uint32) uint32 { return pages040 + page*4 }

// setupTables040 writes the tree into ram.
func setupTables040(m *machine) {
	m.ram.Write(m68kemu.Long, root040, pointer040|3)
	m.ram.Write(m68kemu.Long, pointer040, pages040|3)
	for page := uint32(0); page < 64; page++ {
		m.ram.Write(m68kemu.Long, page040(page), page<<12|1)
	}
	m.ram.Write(m68kemu.Long, page040(remapped>>12), 0x30000|1)
	m.ram.Write(m68kemu.Long, page040(missing>>12), 0)
	m.ram.Write(m68kemu.Long, page040(protected>>12), protected|4|1)
	m.ram.Write(m68kemu.Long, page040(super040>>12), super040|0x80|1)
	m.ram.Write(m68kemu.Long, page040(global040>>12), global040|0x400|1)
	m.ram.Write(m68kemu.Long, 0x30000, 3)
	m.ram.Write(m68kemu.Long, 0x10000, 1)
}

// prologue040 loads both root pointers, flushes the ATCs and enables
// translation with 4 KB pages.
const prologue040 = `
	ORG	$2000
	MOVE.L	#$28000,D0
	MOVEC	D0,URP
	MOVEC	D0,SRP
	PFLUSHA
	MOVE.L	#$8000,D0
	MOVEC	D0,TC
`

// run040 is run for an MC68040, with the tree of setupTables040.
func run040(t *testing.T, source string, setup func(*machine)) *machine {
	t.Helper()
	return runOn(t, asm.CPU68040, []m68kemu.Option{m68kemu.WithModel(m68kemu.M68040)}, source, func(m *machine) {
		setupTables040(m)
		if setup != nil {
			setup(m)
		}
	})
}

func TestMC68040Translation(t *testing.T) {
	m := run040(t, prologue040+`
	MOVE.L	$10000,D1		; physical $30000
	MOVE.L	#$12345678,$10004
	JSR	$15000			; code at physical $31000
`+epilogue, func(m *machine) {
		m.ram.Write(m68kemu.Long, page040(0x15), 0x31000|1)
		for i, b := range []byte{0x70, 0x2a, 0x4e, 0x75} { // MOVEQ #42,D0; RTS
			m.ram.Write(m68kemu.Byte, 0x31000+uint32(i), uint32(b))
		}
	})
	m.expectPC(t, "done")
	regs := m.cpu.Registers()
	if regs.D[1] != 3 || regs.D[0] != 42 || m.read(m68kemu.Long, 0x30004) != 0x12345678 {
		t.Errorf("D1=%d D0=%d, physical $30004 = %x; want 3, 42 and 12345678", regs.D[1], regs.D[0], m.read(m68kemu.Long, 0x30004))
	}
	if d := m.read(m68kemu.Long, page040(0x10)); d != 0x30000|0x18|1 {
		t.Errorf("page descriptor = %x, want U and M set", d)
	}
	if d := m.read(m68kemu.Long, root040); d != pointer040|0x08|3 {
		t.Errorf("root descriptor = %x, want U set", d)
	}
}

func TestMC68040AccessErrorFrame(t *testing.T) {
	// A read of an invalid page takes an access error with a format $7
	// frame; the handler maps the page, flushes it and returns, and RTE
	// runs the instruction again.
	m := run040(t, prologue040+`
	MOVE.L	$11008,D1
	BRA	done
berr:	MOVE.W	6(A7),format
	MOVE.W	12(A7),ssw
	MOVE.L	20(A7),A0		; fault address
	MOVE.L	#$11001,$28444		; map the page
	PFLUSH	(A0)
	RTE
	ALIGN	2
format:	DC.W	0
ssw:	DC.W	0
`+epilogue, func(m *machine) {
		m.ram.Write(m68kemu.Long, 0x11008, 0xbeef)
		r := m.cpu.Registers()
		r.DFC = 5
		m.cpu.SetRegisters(r)
	})
	m.expectPC(t, "done")
	if d1 := m.cpu.Registers().D[1]; d1 != 0xbeef {
		t.Errorf("D1 = %x, want beef after the restart", d1)
	}
	if f := m.read(m68kemu.Word, m.labels["format"]); f != 0x7008 {
		t.Errorf("format/vector word = %04x, want 7008", f)
	}
	// ATC fault, read, long, supervisor data.
	if ssw := m.read(m68kemu.Word, m.labels["ssw"]); ssw != 1<<10|1<<8|5 {
		t.Errorf("SSW = %04x, want %04x", ssw, 1<<10|1<<8|5)
	}
}

func TestMC68040Protection(t *testing.T) {
	// A write to a write-protected page and a user access to a
	// supervisor-only page fault; PTEST reports why.
	m := run040(t, prologue040+`
	MOVE.L	$12000,D0		; reading is allowed
	LEA	$12000,A0
	PTESTW	(A0)
	MOVEC	MMUSR,D2
	LEA	$13000,A0
	MOVEQ	#1,D3
	MOVEC	D3,DFC
	PTESTR	(A0)
	MOVEC	MMUSR,D3
	LEA	$11000,A0
	PTESTR	(A0)
	MOVEC	MMUSR,D4
	MOVE.L	D0,$12000
`+epilogue, nil)
	m.expectPC(t, "berr")
	regs := m.cpu.Registers()
	if regs.D[2] != protected|uint32(mmu.SR040WriteProtect|mmu.SR040Resident) {
		t.Errorf("PTESTW of the protected page: MMUSR %08x", regs.D[2])
	}
	if regs.D[3] != super040|uint32(mmu.SR040Supervisor|mmu.SR040Resident) {
		t.Errorf("PTESTR of the supervisor page: MMUSR %08x", regs.D[3])
	}
	if regs.D[4] != 0 {
		t.Errorf("PTESTR of an invalid page: MMUSR %08x, want 0", regs.D[4])
	}
	if ssw := m.read(m68kemu.Word, regs.A[7]+12); ssw != 1<<10|5 {
		t.Errorf("SSW of the write fault = %04x, want %04x", ssw, 1<<10|5)
	}

	m = run040(t, prologue040+`
	MOVE.L	#$7000,A0
	MOVE	A0,USP
	MOVE	#0,SR
	MOVE.L	$13000,D0
`+epilogue, nil)
	m.expectPC(t, "berr")
}

func TestMC68040TransparentTranslation(t *testing.T) {
	// DTT0 maps $01xxxxxx write-protected, also with translation off; the
	// instruction MMU's ITT0 does not affect data accesses.
	m := run040(t, `
	ORG	$2000
	MOVE.L	#$0100C004,D0		; $01xxxxxx, E, any mode, W
	MOVEC	D0,DTT0
	MOVE.L	D1,$1003000
done:	BRA	done
`, nil)
	m.expectPC(t, "berr")
	if ssw := m.read(m68kemu.Word, m.cpu.Registers().A[7]+12); ssw&(1<<10) == 0 {
		t.Errorf("SSW = %04x, want the ATC bit", ssw)
	}

	// A read there reaches the bus, where nothing answers: a physical bus
	// error, without the ATC bit.
	m = run040(t, `
	ORG	$2000
	MOVE.L	#$0100C004,D0
	MOVEC	D0,DTT0
	MOVE.L	$1003000,D1
done:	BRA	done
`, nil)
	m.expectPC(t, "berr")
	if ssw := m.read(m68kemu.Word, m.cpu.Registers().A[7]+12); ssw != 1<<8|5 {
		t.Errorf("SSW of a bus error = %04x, want %04x", ssw, 1<<8|5)
	}

	m = run040(t, prologue040+`
	MOVE.L	#$0000C000,D0		; E, any mode
	MOVEC	D0,ITT0
	MOVE.L	$10000,D1		; still through the tables: $30000
	MOVEC	D0,DTT1
	PFLUSHA
	MOVE.L	$10000,D2		; transparent: $10000
	LEA	$10000,A0
	PTESTR	(A0)
	MOVEC	MMUSR,D3
`+epilogue, nil)
	m.expectPC(t, "done")
	if regs := m.cpu.Registers(); regs.D[1] != 3 || regs.D[2] != 1 || regs.D[3] != uint32(mmu.SR040Transparent|mmu.SR040Resident) {
		t.Errorf("D1=%d D2=%d MMUSR=%x, want 3, 1 and T|R", regs.D[1], regs.D[2], regs.D[3])
	}
}

func TestMC68040FlushGlobal(t *testing.T) {
	// PFLUSHN and PFLUSHAN keep global entries; PFLUSH (An) drops them.
	m := run040(t, prologue040+`
	LEA	$14000,A0
	MOVEQ	#5,D0
	MOVEC	D0,DFC
	MOVE.L	(A0),D1
	MOVE.L	#$30001|$400,$28450	; remap the global page, no flush
	PFLUSHN	(A0)
	PFLUSHAN
	MOVE.L	(A0),D2			; still cached
	PFLUSH	(A0)
	MOVE.L	(A0),D3
`+epilogue, func(m *machine) { m.ram.Write(m68kemu.Long, global040, 7) })
	m.expectPC(t, "done")
	if regs := m.cpu.Registers(); regs.D[1] != 7 || regs.D[2] != 7 || regs.D[3] != 3 {
		t.Errorf("D1-D3 = %d %d %d, want 7 7 3", regs.D[1], regs.D[2], regs.D[3])
	}
}

func TestMC68040EightKPages(t *testing.T) {
	// With 8 KB pages the page table has 32 entries: logical $12000 is page
	// 9, which maps to physical $30000.
	m := run040(t, `
	ORG	$2000
	MOVE.L	#$28000,D0
	MOVEC	D0,SRP
	PFLUSHA
	MOVE.L	#$C000,D0		; E, 8 KB pages
	MOVEC	D0,TC
	MOVE.L	$12004,D1
done:	BRA	done
`, func(m *machine) {
		for page := uint32(0); page < 32; page++ {
			m.ram.Write(m68kemu.Long, page040(page), page<<13|1)
		}
		m.ram.Write(m68kemu.Long, page040(9), 0x30000|1)
		m.ram.Write(m68kemu.Long, 0x30004, 9)
	})
	m.expectPC(t, "done")
	if d1 := m.cpu.Registers().D[1]; d1 != 9 {
		t.Errorf("D1 = %d, want 9 from physical $30004", d1)
	}
}

func TestMC68040Registers(t *testing.T) {
	// The MC68030's MMU instructions are line F on the MC68040, and the
	// MMU registers hold only their defined bits.
	m := run040(t, `
	ORG	$2000
	MOVE.L	#$7FFF,D5		; all but E, which would turn translation on
	MOVEC	D5,TC
	MOVE.L	#-1,D0
	MOVEC	D0,URP
	MOVEC	D0,DTT1
	MOVEC	D0,CACR
	MOVEC	TC,D1
	MOVEC	URP,D2
	MOVEC	DTT1,D3
	MOVEC	CACR,D4
	MOVEQ	#0,D0
	MOVEC	D0,TC
	MOVEC	D0,DTT1			; it write-protected everything, the stack too
	PMOVE	(A0),TC
done:	BRA	done
`, nil)
	m.expectPC(t, "linef")
	regs := m.cpu.Registers()
	if regs.D[1] != 0x4000 || regs.D[2] != 0xfffffe00 || regs.D[3] != 0xffffe364 || regs.D[4] != 0x80008000 {
		t.Errorf("TC=%x URP=%x DTT1=%x CACR=%x", regs.D[1], regs.D[2], regs.D[3], regs.D[4])
	}
}

func TestMC68040AddressError(t *testing.T) {
	// An instruction fetch from an odd address pushes a format $2 frame
	// with the address; misaligned operands are allowed.
	m := run040(t, `
	ORG	$2000
	LEA	$3001,A0
	JMP	(A0)
done:	BRA	done
`, nil)
	m.expectPC(t, "address")
	sp := m.cpu.Registers().A[7]
	if f, a := m.read(m68kemu.Word, sp+6), m.read(m68kemu.Long, sp+8); f != 0x200c || a != 0x3000 {
		t.Errorf("format/vector %04x, address %x; want 200c and 3000", f, a)
	}
}
