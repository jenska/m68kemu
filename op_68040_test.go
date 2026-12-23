package m68kemu

import (
	"testing"

	asm "github.com/jenska/m68kasm"
)

// load040 assembles source for the MC68040 and stores it at the current PC.
func load040(tb testing.TB, cpu *CPU, ram *RAM, source string) {
	tb.Helper()
	code, err := asm.AssembleStringWithOptions(source, asm.ParseOptions{Target: asm.Target{CPU: asm.CPU68040}})
	if err != nil {
		tb.Fatalf("Assembler failed: %v", err)
	}
	for i, b := range code {
		ram.Write(Byte, cpu.regs.PC+uint32(i), uint32(b))
	}
}

// run040 assembles source for the MC68040 and runs n instructions.
func run040(t *testing.T, source string, n int, setup func(*CPU, *RAM)) (*CPU, *RAM) {
	t.Helper()
	cpu, ram := newEnvironmentFor(t, M68040)
	setTrapVectors(ram)
	ram.Write(Long, XLineF<<2, 0x6000)
	load040(t, cpu, ram, source)
	if setup != nil {
		setup(cpu, ram)
	}
	for range n {
		step(t, cpu)
	}
	return cpu, ram
}

// line16 writes the 16-byte line at address with 1, 2, 3, 4 plus base.
func line16(ram *RAM, address, base uint32) {
	for i := range uint32(4) {
		ram.Write(Long, address+i*4, base+i+1)
	}
}

func expectLine(t *testing.T, ram *RAM, address, base uint32) {
	t.Helper()
	for i := range uint32(4) {
		if v, _ := ram.Read(Long, address+i*4); v != base+i+1 {
			t.Fatalf("long %d of the line at %x = %x, want %x", i, address, v, base+i+1)
		}
	}
}

func TestMove16PostincrementBoth(t *testing.T) {
	// Both addresses are rounded down to the line: $3004 copies the line
	// at $3000 to $4000, and both registers step by 16.
	cpu, ram := run040(t, "MOVE16 (A0)+,(A1)+", 1, func(c *CPU, ram *RAM) {
		c.regs.A[0], c.regs.A[1] = 0x3004, 0x4008
		line16(ram, 0x3000, 0x100)
	})
	expectLine(t, ram, 0x4000, 0x100)
	if cpu.regs.A[0] != 0x3014 || cpu.regs.A[1] != 0x4018 {
		t.Fatalf("A0=%x A1=%x, want 3014 and 4018", cpu.regs.A[0], cpu.regs.A[1])
	}

	// With Ax = Ay the line is copied onto itself and the register steps
	// once.
	cpu, _ = run040(t, "MOVE16 (A2)+,(A2)+", 1, func(c *CPU, ram *RAM) { c.regs.A[2] = 0x3000 })
	if cpu.regs.A[2] != 0x3010 {
		t.Fatalf("A2 = %x, want 3010", cpu.regs.A[2])
	}
}

func TestMove16Absolute(t *testing.T) {
	for _, tt := range []struct {
		source   string
		from, to uint32
		a3       uint32 // A3 afterwards
	}{
		{"MOVE16 (A3)+,$5000", 0x3000, 0x5000, 0x3010},
		{"MOVE16 (A3),$5000", 0x3000, 0x5000, 0x3000},
		{"MOVE16 $5000,(A3)+", 0x5000, 0x3000, 0x3010},
		{"MOVE16 $5000,(A3)", 0x5000, 0x3000, 0x3000},
	} {
		cpu, ram := run040(t, tt.source, 1, func(c *CPU, ram *RAM) {
			c.regs.A[3] = 0x3000
			line16(ram, tt.from, 0x200)
		})
		expectLine(t, ram, tt.to, 0x200)
		if cpu.regs.A[3] != tt.a3 {
			t.Errorf("%s: A3 = %x, want %x", tt.source, cpu.regs.A[3], tt.a3)
		}
	}
}

func TestMove16InUserMode(t *testing.T) {
	_, ram := run040(t, "MOVE16 (A0)+,(A1)+", 1, func(c *CPU, ram *RAM) {
		enterUserMode(c)
		c.regs.A[0], c.regs.A[1] = 0x3000, 0x4000
		line16(ram, 0x3000, 0x300)
	})
	expectLine(t, ram, 0x4000, 0x300)
}

func TestCacheInstructions(t *testing.T) {
	// Without caches, CINV and CPUSH do nothing but check privilege.
	cpu, _ := run040(t, "CINVA BC\nCPUSHL DC,(A1)\nCPUSHP IC,(A2)\nCINVL BC,(A0)", 4, nil)
	if cpu.regs.PC != 0x2008 {
		t.Fatalf("PC = %x, want 2008 after four instructions", cpu.regs.PC)
	}
	cpu, _ = run040(t, "CPUSHA BC", 1, func(c *CPU, _ *RAM) { enterUserMode(c) })
	if cpu.regs.PC != privHandler {
		t.Fatalf("CPUSHA in user mode: PC = %x, want the privilege violation handler", cpu.regs.PC)
	}
	// Scope 00 is not an instruction.
	cpu, _ = run040(t, "DC.W $F400", 1, nil)
	if cpu.regs.PC != 0x6000 {
		t.Fatalf("CINV with scope 00: PC = %x, want the line-F handler", cpu.regs.PC)
	}
}

func TestMove16NotOnMC68030(t *testing.T) {
	cpu, ram := newEnvironmentFor(t, M68030)
	ram.Write(Long, XLineF<<2, 0x6000)
	load040(t, cpu, ram, "MOVE16 (A0)+,(A1)+")
	step(t, cpu)
	if cpu.regs.PC != 0x6000 {
		t.Fatalf("MOVE16 on an MC68030: PC = %x, want the line-F handler", cpu.regs.PC)
	}
}

func TestMove16AccessErrorSSW(t *testing.T) {
	// A MOVE16 fault shows the MOVE16 transfer type (TT 01) and the line
	// size (11) in the SSW of the format $7 frame; other accesses show a
	// normal transfer.
	for _, tt := range []struct {
		source string
		a0, a1 uint32
		ssw    uint16
	}{
		{"MOVE16 (A0)+,(A1)+", 0x20000, 0x4000, 0x0100 | 3<<5 | 1<<3 | 5}, // read
		{"MOVE16 (A0)+,(A1)+", 0x3000, 0x20000, 3<<5 | 1<<3 | 5},          // write
		{"MOVE.L (A0),D0", 0x20000, 0, 0x0100 | 5},                        // a normal long read
	} {
		cpu, ram := run040(t, tt.source, 1, func(c *CPU, ram *RAM) {
			c.regs.A[0], c.regs.A[1] = tt.a0, tt.a1
			ram.Write(Long, XBusError<<2, 0x6000)
		})
		if cpu.regs.PC != 0x6000 {
			t.Fatalf("%s: PC = %x, want the access error handler", tt.source, cpu.regs.PC)
		}
		sp := cpu.regs.A[7]
		if fw, _ := ram.Read(Word, sp+6); fw>>12 != 7 {
			t.Fatalf("%s: format/vector word %04x, want format $7", tt.source, fw)
		}
		if ssw, _ := ram.Read(Word, sp+0xc); uint16(ssw) != tt.ssw {
			t.Errorf("%s: SSW = %04x, want %04x", tt.source, ssw, tt.ssw)
		}
	}
}
