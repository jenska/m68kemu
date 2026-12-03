package m68kemu

import (
	"errors"
	"strings"
	"testing"
	"unicode"

	asm "github.com/jenska/m68kasm"
)

type assembledProgram struct {
	Bytes   []byte
	Listing []asm.ListingEntry
}

type stepTestHelper struct {
	tb  testing.TB
	cpu *CPU
	ram *RAM
}

type loadedProgram struct {
	base uint32
	assembledProgram
}

func newStepTestHelper(tb testing.TB) *stepTestHelper {
	tb.Helper()
	cpu, ram := newEnvironment(tb)
	return &stepTestHelper{tb: tb, cpu: cpu, ram: ram}
}

func (h *stepTestHelper) Load(address uint32, data []byte) {
	h.tb.Helper()
	for i, value := range data {
		if err := h.ram.Write(Byte, address+uint32(i), uint32(value)); err != nil {
			h.tb.Fatalf("failed to write byte to %08x: %v", address+uint32(i), err)
		}
	}
}

func (h *stepTestHelper) LoadProgram(data []byte) {
	h.tb.Helper()
	h.Load(h.cpu.regs.PC, data)
}

func (h *stepTestHelper) LoadAssembly(src string) loadedProgram {
	h.tb.Helper()
	program := assembleProgram(h.tb, src)
	h.LoadProgram(program.Bytes)
	return loadedProgram{base: h.cpu.regs.PC, assembledProgram: program}
}

func (h *stepTestHelper) SetRegisters(update func(*Registers)) {
	h.tb.Helper()
	update(&h.cpu.regs)
}

func (h *stepTestHelper) RunInstructions(count uint64) {
	h.tb.Helper()
	for range count {
		if err := h.cpu.Step(); err != nil {
			h.tb.Fatalf("run instructions failed: %v", err)
		}
	}
}

func (h *stepTestHelper) RunCycles(cycles uint64) {
	h.tb.Helper()
	if err := h.cpu.RunCycles(cycles); err != nil {
		h.tb.Fatalf("run cycles failed: %v", err)
	}
}

func (h *stepTestHelper) AssertState(check func(*testing.T, *CPU, *RAM)) {
	h.tb.Helper()
	tester, ok := h.tb.(*testing.T)
	if !ok {
		h.tb.Fatalf("AssertState requires *testing.T, got %T", h.tb)
	}
	check(tester, h.cpu, h.ram)
}

func (p assembledProgram) EntryForLine(tb testing.TB, line int) asm.ListingEntry {
	tb.Helper()
	for _, entry := range p.Listing {
		if entry.Line == line {
			return entry
		}
	}
	tb.Fatalf("no listing entry for line %d", line)
	return asm.ListingEntry{}
}

func (p assembledProgram) BytesForLine(tb testing.TB, line int) []byte {
	tb.Helper()
	entry := p.EntryForLine(tb, line)
	return append([]byte(nil), entry.Bytes...)
}

func (p loadedProgram) PCForLine(tb testing.TB, line int) uint32 {
	tb.Helper()
	entry := p.EntryForLine(tb, line)
	return p.base + entry.PC
}

func assembleProgram(tb testing.TB, source string) assembledProgram {
	tb.Helper()
	code, listing, err := asm.AssembleStringWithListing(source)
	if err != nil {
		tb.Fatalf("Assembler failed: %v", err)
	}
	return assembledProgram{Bytes: code, Listing: listing}
}

func expectBusError(t *testing.T, err error) {
	t.Helper()
	if _, ok := errors.AsType[BusError](err); !ok {
		t.Fatalf("expected BusError, got %v", err)
	}
}

func expectAddressError(t *testing.T, err error) {
	t.Helper()
	if _, ok := errors.AsType[AddressError](err); !ok {
		t.Fatalf("expected BusError, got %v", err)
	}
}

// ExecuteInstruction runs an instruction without fetching it from memory. This allows
// callers to execute single instructions directly through the API.
func (cpu *CPU) executeInstruction(opcode uint16) error {
	instructionPC := cpu.consumeOpcodePC()
	if cpu.currentOpcodeValid {
		return cpu.dispatchInstruction(opcode, instructionPC)
	}
	return cpu.executeInstructionWithContext(opcode, instructionPC)
}

// executeInstructionWithContext is the slow path for callers (tests, the public
// API) that invoke an opcode without an active instruction context.
func (cpu *CPU) executeInstructionWithContext(opcode uint16, instructionPC uint32) error {
	cpu.beginRestartableContext(instructionPC)
	defer cpu.endInstructionContext()
	return cpu.dispatchInstruction(opcode, instructionPC)
}

// instrCase is a program of one or more instructions that runs on a fresh
// CPU from newEnvironment, with the registers and memory it starts with and
// what they must hold after it.
type instrCase struct {
	name    string
	src     string // one instruction per line
	steps   int    // instructions to run, unless one per line
	d, a    regs   // registers before
	sr      uint16 // SR before, unless 0
	mem     []mem  // memory before
	wantD   regs
	wantA   regs
	ccr     string // XNZVC after: upper case set, lower case clear, - either
	wantSR  uint16 // the whole SR after, unless 0
	wantPC  uint32 // PC after, unless 0
	wantMem []mem
}

// srX is the reset SR with X set.
const srX = 0x2700 | srExtend

type regs map[int]uint32

type mem struct {
	addr  uint32
	size  Size
	value uint32
}

// runInstrCases runs each case in a subtest.
func runInstrCases(t *testing.T, cases []instrCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cpu, ram := newEnvironment(t)
			for r, v := range c.d {
				cpu.regs.D[r] = v
			}
			for r, v := range c.a {
				cpu.regs.A[r] = v
			}
			if c.sr != 0 {
				cpu.regs.SR = c.sr
			}
			for _, m := range c.mem {
				if err := ram.Write(m.size, m.addr, m.value); err != nil {
					t.Fatal(err)
				}
			}
			if err := ram.Load(cpu.regs.PC, assemble(t, c.src)); err != nil {
				t.Fatal(err)
			}
			steps := c.steps
			if steps == 0 {
				steps = strings.Count(strings.TrimSpace(c.src), "\n") + 1
			}
			for range steps {
				if err := cpu.Step(); err != nil {
					t.Fatalf("%s: %v", c.src, err)
				}
			}
			for r, want := range c.wantD {
				if got := cpu.regs.D[r]; got != want {
					t.Errorf("D%d = %08x, want %08x", r, got, want)
				}
			}
			for r, want := range c.wantA {
				if got := cpu.regs.A[r]; got != want {
					t.Errorf("A%d = %08x, want %08x", r, got, want)
				}
			}
			for i, f := range c.ccr {
				bit := uint16(0x10) >> i // X, N, Z, V, C
				if set := cpu.regs.SR&bit != 0; f != '-' && set != unicode.IsUpper(f) {
					t.Errorf("CCR %c is %v, SR = %04x", unicode.ToUpper(f), set, cpu.regs.SR)
				}
			}
			if c.wantSR != 0 && cpu.regs.SR != c.wantSR {
				t.Errorf("SR = %04x, want %04x", cpu.regs.SR, c.wantSR)
			}
			if c.wantPC != 0 && cpu.regs.PC != c.wantPC {
				t.Errorf("PC = %08x, want %08x", cpu.regs.PC, c.wantPC)
			}
			for _, m := range c.wantMem {
				if got, err := ram.Read(m.size, m.addr); err != nil || got != m.value {
					t.Errorf("memory at %04x = %x (%v), want %x", m.addr, got, err, m.value)
				}
			}
		})
	}
}
