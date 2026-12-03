package m68kemu

import "testing"

const spuriousHandler = 0x3000

// spuriousIRQ is an IRQSource whose line no device acknowledges.
type spuriousIRQ struct{ level, acked uint8 }

func (s *spuriousIRQ) PendingIRQ() (uint8, uint8) { return s.level, SpuriousInterrupt }
func (s *spuriousIRQ) AckIRQ(level uint8)         { s.acked, s.level = level, 0 }

// expectSpurious steps the CPU into the spurious interrupt handler and checks
// the frame, the new SR and the reported interrupt.
func expectSpurious(t *testing.T, cpu *CPU, ram *RAM, level uint8) {
	t.Helper()
	var infos []InterruptInfo
	cpu.SetHooks(Hooks{Interrupt: func(info InterruptInfo) { infos = append(infos, info) }})
	step(t, cpu)

	regs := cpu.Registers()
	if regs.PC != spuriousHandler {
		t.Fatalf("PC = %#x, want the spurious interrupt handler", regs.PC)
	}
	if want := 0x2000 | uint16(level)<<8; regs.SR != want {
		t.Errorf("SR = %#04x, want %#04x", regs.SR, want)
	}
	if pc, _ := ram.Read(Long, regs.A[7]+2); pc != 0x2002 {
		t.Errorf("stacked PC = %#x, want $2002", pc)
	}
	if cpu.model >= M68010 {
		if fv, _ := ram.Read(Word, regs.A[7]+6); fv != 0x0060 {
			t.Errorf("format/vector = %#04x, want $0060", fv)
		}
	}
	if len(infos) != 1 {
		t.Fatalf("interrupts = %+v, want one", infos)
	}
	if info := infos[0]; !info.Spurious || info.AutoVector || info.Vector != XSpuriousInterrupt || info.Level != level {
		t.Errorf("interrupt = %+v, want a spurious level %d interrupt", info, level)
	}
}

func newSpuriousEnvironment(t *testing.T, m Model) (*CPU, *RAM) {
	t.Helper()
	cpu, ram := newEnvironmentFor(t, m)
	ram.Write(Long, XSpuriousInterrupt<<2, spuriousHandler)
	ram.Write(Word, spuriousHandler, 0x4e73) // RTE
	load020(t, cpu, ram, "NOP\nNOP\n")
	regs := cpu.Registers()
	regs.SR = 0x2000
	cpu.SetRegisters(regs)
	return cpu, ram
}

func TestSpuriousInterrupt(t *testing.T) {
	for _, m := range []Model{M68000, M68010, M68020, M68030, M68040} {
		t.Run(m.String()+"/RequestInterrupt", func(t *testing.T) {
			cpu, ram := newSpuriousEnvironment(t, m)
			if err := cpu.RequestInterrupt(3, SpuriousInterrupt); err != nil {
				t.Fatal(err)
			}
			expectSpurious(t, cpu, ram, 3)

			// RTE returns to the interrupted program.
			step(t, cpu)
			if regs := cpu.Registers(); regs.PC != 0x2002 || regs.SR != 0x2000 {
				t.Fatalf("after RTE PC = %#x, SR = %#04x; want $2002, $2000", regs.PC, regs.SR)
			}
		})
		t.Run(m.String()+"/IRQSource", func(t *testing.T) {
			cpu, ram := newSpuriousEnvironment(t, m)
			src := &spuriousIRQ{level: 6}
			cpu.SetIRQSource(src)
			expectSpurious(t, cpu, ram, 6)
			if src.acked != 6 {
				t.Errorf("acknowledged level = %d, want 6", src.acked)
			}
		})
	}
}

func TestSpuriousInterruptRespectsMask(t *testing.T) {
	cpu, _ := newSpuriousEnvironment(t, M68000)
	regs := cpu.Registers()
	regs.SR = 0x2500
	cpu.SetRegisters(regs)
	if err := cpu.RequestInterrupt(5, SpuriousInterrupt); err != nil {
		t.Fatal(err)
	}
	step(t, cpu)
	if pc := cpu.Registers().PC; pc != 0x2002 {
		t.Fatalf("PC = %#x, want $2002: a masked spurious interrupt is not taken", pc)
	}
}

func TestAutoVectorIsNotSpurious(t *testing.T) {
	cpu, ram := newSpuriousEnvironment(t, M68000)
	ram.Write(Long, (autoVectorBase+1)<<2, spuriousHandler)
	var info InterruptInfo
	cpu.SetHooks(Hooks{Interrupt: func(i InterruptInfo) { info = i }})
	if err := cpu.RequestInterrupt(1, AutoVector); err != nil {
		t.Fatal(err)
	}
	step(t, cpu)
	if info.Spurious || !info.AutoVector || info.Vector != autoVectorBase+1 {
		t.Fatalf("interrupt = %+v, want the level 1 autovector", info)
	}
}

func TestUninitializedInterruptVector(t *testing.T) {
	// A peripheral whose vector register still holds its reset value
	// supplies vector 15.
	cpu, ram := newSpuriousEnvironment(t, M68000)
	ram.Write(Long, XUninitializedInt<<2, spuriousHandler)
	if err := cpu.RequestInterrupt(4, XUninitializedInt); err != nil {
		t.Fatal(err)
	}
	step(t, cpu)
	if pc := cpu.Registers().PC; pc != spuriousHandler {
		t.Fatalf("PC = %#x, want the uninitialized interrupt handler", pc)
	}
}

func TestZeroVectorJumpsToZero(t *testing.T) {
	// An empty vector table entry is a jump to address 0, also when the
	// uninitialized interrupt vector is set.
	cpu, ram := newSpuriousEnvironment(t, M68000)
	ram.Write(Long, XUninitializedInt<<2, spuriousHandler)
	ram.Write(Long, XTrap<<2, 0)
	load020(t, cpu, ram, "TRAP #0\n")
	step(t, cpu)
	if pc := cpu.Registers().PC; pc != 0 {
		t.Fatalf("PC = %#x, want 0", pc)
	}
}
