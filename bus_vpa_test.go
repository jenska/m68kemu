package m68kemu

import "testing"

// aciaDevice is a 6800-type peripheral at 0xfffc00-0xfffc07 that answers
// with VPA, except at the addresses in noVPA.
type aciaDevice struct {
	noVPA map[uint32]bool
}

func (*aciaDevice) AddressRange() (uint32, uint32)    { return 0xfffc00, 0xfffc07 }
func (*aciaDevice) Read(Size, uint32) (uint32, error) { return 0x02, nil }
func (*aciaDevice) Write(Size, uint32, uint32) error  { return nil }
func (*aciaDevice) Reset()                            {}
func (d *aciaDevice) VPA(_ Size, address uint32) bool { return !d.noVPA[address] }

func TestVPAAccessWaitsForEClock(t *testing.T) {
	tests := []struct {
		name        string
		model       Model
		instruction string
		address     uint32
		mapped      bool
		// extra returns the cycles the access adds when the instruction
		// starts at start and its table time is table.
		extra func(start uint64, table uint32) uint32
	}{
		{"MOVE.B on the MC68000", M68000, "MOVE.B (A0),D0", 0xfffc00, false,
			func(start uint64, table uint32) uint32 { return 6 + eClockWait(start+uint64(table)) }},
		{"MOVE.L waits for E once", M68000, "MOVE.L (A0),D0", 0xfffc00, false,
			func(start uint64, table uint32) uint32 { return 6 + 6 + eClockWait(start+uint64(table)) }},
		{"no VPA at that address", M68000, "MOVE.B (A0),D0", 0xfffc04, false,
			func(uint64, uint32) uint32 { return 0 }},
		{"through MapDevice", M68000, "MOVE.B (A0),D0", 0xfffc00, true,
			func(start uint64, table uint32) uint32 { return 6 + eClockWait(start+uint64(table)) }},
		{"MC68010", M68010, "MOVE.B (A0),D0", 0xfffc00, false,
			func(start uint64, table uint32) uint32 { return 6 + eClockWait(start+uint64(table)) }},
		{"MC68020 has no E clock", M68020, "MOVE.B (A0),D0", 0xfffc00, false,
			func(uint64, uint32) uint32 { return 0 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var dev Device = &aciaDevice{noVPA: map[uint32]bool{0xfffc04: true}}
			if tt.mapped {
				dev = MapDevice(0xfffc00, 0xfffc07, dev)
			}
			cpu, ram := newEnvironmentFor(t, tt.model, dev)
			code := assemble(t, tt.instruction)
			for i, b := range code {
				ram.Write(Byte, 0x2000+uint32(i), uint32(b))
			}
			table := cpu.ops.cycles[uint16(code[0])<<8|uint16(code[1])]
			// Every phase of the E clock, and the next period again.
			for start := uint64(100); start < 120; start++ {
				cpu.regs.PC, cpu.regs.A[0] = 0x2000, tt.address
				cpu.cycles = start
				if err := cpu.Step(); err != nil {
					t.Fatalf("Step() = %v", err)
				}
				if got, want := cpu.cycles-start, uint64(table+tt.extra(start, table)); got != want {
					t.Errorf("start %d: %s took %d cycles, want %d", start, tt.instruction, got, want)
				}
			}
		})
	}
}

// TestVPAMeasuredSTTimes checks the times measured on an Atari STF for an
// access that starts in step with the E clock (n = 0).
func TestVPAMeasuredSTTimes(t *testing.T) {
	for _, tt := range []struct {
		instruction string
		want        uint64
	}{
		{"MOVE.B (A0),D2", 14},   // 8 + 6
		{"MOVE.W (A0),D2", 14},   // 8 + 6
		{"MOVE.L (A0),D2", 24},   // 12 + 6 + 6
		{"MOVEP.W 0(A0),D2", 28}, // 16 + 6 + 6
	} {
		cpu, ram := newEnvironmentFor(t, M68000, &aciaDevice{})
		code := assemble(t, tt.instruction)
		for i, b := range code {
			ram.Write(Byte, 0x2000+uint32(i), uint32(b))
		}
		table := cpu.ops.cycles[uint16(code[0])<<8|uint16(code[1])]
		// Start so that the access, at the end of the instruction, is on an
		// E clock edge.
		start := uint64(eClockPeriod*10) - uint64(table)
		cpu.regs.PC, cpu.regs.A[0], cpu.cycles = 0x2000, 0xfffc00, start
		if err := cpu.Step(); err != nil {
			t.Fatalf("%s: Step() = %v", tt.instruction, err)
		}
		if got := cpu.cycles - start; got != tt.want {
			t.Errorf("%s took %d cycles, want %d", tt.instruction, got, tt.want)
		}
	}
}

// levelSource asserts one interrupt level until it is acknowledged.
type levelSource struct{ level, vector uint8 }

func (s *levelSource) PendingIRQ() (uint8, uint8) { return s.level, s.vector }
func (s *levelSource) AckIRQ(uint8)               { s.level = 0 }

func TestAutovectorAcknowledgeWaitsForEClock(t *testing.T) {
	tests := []struct {
		name      string
		model     Model
		vector    uint8 // AutoVector, SpuriousInterrupt or a device vector
		irqSource bool
		// extra is what the acknowledge adds when the interrupted
		// instruction ends at end.
		extra func(end uint64) uint32
	}{
		{"autovector on the MC68000", M68000, AutoVector, false,
			func(end uint64) uint32 { return 6 + eClockWait(end+10) }},
		{"autovector from an IRQSource", M68000, AutoVector, true,
			func(end uint64) uint32 { return 6 + eClockWait(end+10) }},
		{"autovector on the MC68010", M68010, AutoVector, false,
			func(end uint64) uint32 { return 6 + eClockWait(end+10) }},
		{"device vector", M68000, 64, false,
			func(uint64) uint32 { return 0 }},
		{"spurious interrupt", M68000, SpuriousInterrupt, false,
			func(uint64) uint32 { return 0 }},
		{"MC68020 autovectors without E", M68020, AutoVector, false,
			func(uint64) uint32 { return 0 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cpu, ram := newEnvironmentFor(t, tt.model)
			for v := uint32(24); v < 256; v++ {
				ram.Write(Long, v<<2, 0x3000) // every vector to the handler
			}
			ram.Write(Word, 0x2000, 0x4e71) // NOP
			nop := uint64(cpu.ops.cycles[0x4e71])
			// Every phase of the E clock, and the next period again.
			for start := uint64(200); start < 220; start++ {
				cpu.regs.PC, cpu.regs.SR, cpu.regs.A[7] = 0x2000, 0x2000, 0x1000
				cpu.cycles = start
				if tt.irqSource {
					cpu.SetIRQSource(&levelSource{level: 4, vector: tt.vector})
				} else if err := cpu.RequestInterrupt(4, tt.vector); err != nil {
					t.Fatal(err)
				}
				if err := cpu.Step(); err != nil {
					t.Fatalf("Step() = %v", err)
				}
				if cpu.regs.PC != 0x3000 {
					t.Fatalf("start %d: PC = %08x, want the handler at 00003000", start, cpu.regs.PC)
				}
				want := nop + uint64(exceptionCyclesInterrupt+tt.extra(start+nop))
				if got := cpu.cycles - start; got != want {
					t.Errorf("start %d: NOP and interrupt took %d cycles, want %d", start, got, want)
				}
			}
		})
	}
}
