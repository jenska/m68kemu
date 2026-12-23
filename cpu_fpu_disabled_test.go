package m68kemu

import (
	"testing"

	asm "github.com/jenska/m68kasm"
)

// runLC040 runs one instruction of source on an MC68040 without its FPU,
// with A0 = $3000, A1 = $3010, A2 = $3020 and D1 = $C0, and RTE at the
// line-F handler.
func runLC040(t *testing.T, source string, setup func(*CPU)) (*CPU, *RAM) {
	t.Helper()
	ram := NewRAM(0, 0x10000)
	ram.Write(Long, 0, 0x1000)
	ram.Write(Long, 4, 0x2000)
	cpu, err := newCPU(NewBus(ram), cpuConfig{model: M68040, noFPU: true})
	if err != nil {
		t.Fatal(err)
	}
	setTrapVectors(ram)
	ram.Write(Long, XLineF<<2, 0x6000)
	ram.Write(Word, 0x6000, 0x4e73) // RTE
	cpu.regs.A[0], cpu.regs.A[1], cpu.regs.A[2], cpu.regs.D[1] = 0x3000, 0x3010, 0x3020, 0xc0
	if setup != nil {
		setup(cpu)
	}
	code, err := asm.AssembleStringWithOptions(source,
		asm.ParseOptions{Target: asm.Target{CPU: asm.CPU68040, Features: asm.FeatFPU | asm.FeatFPUFull}})
	if err != nil {
		t.Fatalf("Assembler failed: %v", err)
	}
	for i, b := range code {
		ram.Write(Byte, cpu.regs.PC+uint32(i), uint32(b))
	}
	step(t, cpu)
	return cpu, ram
}

func TestMC68LC040Format4Frame(t *testing.T) {
	for _, tt := range []struct {
		source  string
		length  uint32 // bytes of the instruction
		address uint32 // effective address in the frame
	}{
		{"FADD.D (A0),FP1", 4, 0x3000},
		{"FMOVE.L #5,FP0", 8, 0},
		{"FMOVE.D #1.5,FP0", 12, 0},
		{"FADD.X FP1,FP2", 4, 0},
		{"FMOVECR #$32,FP0", 4, 0},
		{"FMOVE.S 8(A0),FP0", 6, 0x3008},
		{"FMOVE.L FP0,D3", 4, 0},
		{"FMOVE.D FP0,-(A1)", 4, 0x3008},
		{"FMOVE.X (A2)+,FP3", 4, 0x3020},
		{"FMOVE.P FP0,$4000.L{#3}", 8, 0x4000},
		{"FMOVEM.X FP0-FP2,-(A1)", 4, 0x3010 - 36},
		{"FMOVEM.X D1,(A0)", 4, 0x3000}, // dynamic list FP0/FP1
		{"FMOVE.L FPCR,(A0)", 4, 0x3000},
		{"FSEQ (A0)", 4, 0x3000},
		{"FSEQ -(A7)", 4, 0x1000 - 2},
		{"FDBEQ D0,*", 6, 0},
		{"FTRAPEQ.W #1", 6, 0},
		{"FTRAPEQ.L #1", 8, 0},
		{"FTRAPEQ", 4, 0},
		{"FBEQ.W *+$100", 4, 0},
		{"FBEQ.L *+$10000", 6, 0},
		{"FNOP", 4, 0},
		{"FSAVE (A0)", 2, 0x3000},
		{"FRESTORE (A2)+", 2, 0x3020},
		{"FSAVE -(A1)", 2, 0x3010},
	} {
		t.Run(tt.source, func(t *testing.T) {
			cpu, ram := runLC040(t, tt.source, nil)
			if cpu.regs.PC != 0x6000 {
				t.Fatalf("PC = %x, want the line-F handler", cpu.regs.PC)
			}
			sp := cpu.regs.A[7]
			if sp != 0x1000-16 {
				t.Fatalf("SP = %x, want a 16-byte frame below 1000", sp)
			}
			frame, err := ReadExceptionStackFrame(cpu.bus, sp, ExceptionStackFrameFormat4)
			if err != nil {
				t.Fatal(err)
			}
			if fw, _ := ram.Read(Word, sp+6); fw != 0x4000|XLineF<<2 {
				t.Errorf("format/vector word = %04x, want 402c", fw)
			}
			if frame.PC != 0x2000+tt.length {
				t.Errorf("stacked PC = %x, want the next instruction %x", frame.PC, 0x2000+tt.length)
			}
			if frame.EffectiveAddress != tt.address {
				t.Errorf("effective address = %x, want %x", frame.EffectiveAddress, tt.address)
			}
			if frame.InstructionAddress != 0x2000 {
				t.Errorf("faulted PC = %x, want 2000", frame.InstructionAddress)
			}
			if got, ok, _ := cpu.CurrentExceptionFrame(); !ok || got.EffectiveAddress != tt.address || got.InstructionAddress != 0x2000 {
				t.Errorf("CurrentExceptionFrame = %+v, %v", got, ok)
			}
			if cpu.regs.A[0] != 0x3000 || cpu.regs.A[1] != 0x3010 || cpu.regs.A[2] != 0x3020 {
				t.Errorf("A0-A2 = %x %x %x, want them unchanged", cpu.regs.A[0], cpu.regs.A[1], cpu.regs.A[2])
			}

			// RTE pops the eight words and goes on after the instruction.
			step(t, cpu)
			if cpu.regs.PC != 0x2000+tt.length || cpu.regs.A[7] != 0x1000 {
				t.Fatalf("after RTE PC = %x SP = %x, want %x and 1000", cpu.regs.PC, cpu.regs.A[7], 0x2000+tt.length)
			}
		})
	}
}

func TestMC68LC040LineFFormat0(t *testing.T) {
	// A command word the FPU does not define, and another coprocessor ID,
	// take the line-F exception with a format $0 frame.
	for _, source := range []string{"DC.W $F200,$0007", "DC.W $F400,$0000"} {
		cpu, ram := runLC040(t, source, nil)
		if cpu.regs.PC != 0x6000 || cpu.regs.A[7] != 0x1000-8 {
			t.Fatalf("%s: PC = %x SP = %x, want the line-F handler and an 8-byte frame", source, cpu.regs.PC, cpu.regs.A[7])
		}
		if fw, _ := ram.Read(Word, cpu.regs.A[7]+6); fw != XLineF<<2 {
			t.Fatalf("%s: format/vector word = %04x, want 002c", source, fw)
		}
		if pc, _ := ram.Read(Long, cpu.regs.A[7]+2); pc != 0x2000 {
			t.Fatalf("%s: stacked PC = %x, want the instruction", source, pc)
		}
	}
}

func TestMC68LC040PrivilegedFSave(t *testing.T) {
	// FSAVE and FRESTORE check privilege before the FPU is missed.
	for _, source := range []string{"FSAVE (A0)", "FRESTORE (A0)"} {
		cpu, _ := runLC040(t, source, enterUserMode)
		if cpu.regs.PC != privHandler {
			t.Fatalf("%s: PC = %x, want the privilege violation handler", source, cpu.regs.PC)
		}
	}
	// A user-mode floating-point instruction takes the exception too.
	cpu, _ := runLC040(t, "FADD.X FP1,FP2", enterUserMode)
	if cpu.regs.PC != 0x6000 {
		t.Fatalf("user FADD: PC = %x, want the line-F handler", cpu.regs.PC)
	}
}
