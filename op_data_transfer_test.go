package m68kemu

import "testing"

// newEnvironment starts at PC $2000 with SSP $1000 and SR $2700.
func TestDataTransfer(t *testing.T) {
	runInstrCases(t, []instrCase{
		{name: "PEA (d16,PC)", src: "PEA 4(PC)", wantA: regs{7: 0xffc}, wantMem: []mem{{0xffc, Long, 0x2006}}},
		{name: "LEA (d16,PC)", src: "DC.W $41fa,4", steps: 1, wantA: regs{0: 0x2006}},
		{name: "MOVEQ", src: "MOVEQ #-1,D1\nMOVEQ #1,D2", wantD: regs{1: 0xffffffff, 2: 1}},
		{name: "MOVE.B zero", src: "MOVE.B #0,D0", d: regs{0: 0x1234}, wantD: regs{0: 0x1200}, ccr: "-nZvc"},
		{name: "MOVE.W negative", src: "MOVE.W #$ffff,D1", wantD: regs{1: 0xffff}, ccr: "-Nz--"},
		{name: "MOVE.L Dn,(An)+", src: "MOVE.L D0,(A1)+", d: regs{0: 0x12345678}, a: regs{1: 0x2100},
			wantA: regs{1: 0x2104}, wantMem: []mem{{0x2100, Long, 0x12345678}}},
		{name: "MOVE.W (An)+,-(An)", src: "MOVE.W (A0)+,-(A1)", a: regs{0: 0x3000, 1: 0x3102},
			mem: []mem{{0x3100, Word, 0xffff}}, wantA: regs{0: 0x3002, 1: 0x3100},
			wantMem: []mem{{0x3100, Word, 0}}, ccr: "--Z--"},
		// MOVEP leaves the flags alone.
		{name: "MOVEP.W to memory", src: "MOVEP.W D0,(16,A1)", d: regs{0: 0x1234}, a: regs{1: 0x2000},
			sr: 0x2715, wantMem: []mem{{0x2010, Byte, 0x12}, {0x2012, Byte, 0x34}}, wantSR: 0x2715},
		{name: "MOVEP.W to register", src: "MOVEP.W (16,A2),D2", d: regs{2: 0x11110000}, a: regs{2: 0x2100},
			mem: []mem{{0x2110, Byte, 0xab}, {0x2112, Byte, 0xcd}}, sr: 0x2715, wantD: regs{2: 0x1111abcd}, wantSR: 0x2715},
		{name: "MOVEP.L to memory", src: "MOVEP.L D3,(4,A0)", d: regs{3: 0x89abcdef}, a: regs{0: 0x3000},
			wantMem: []mem{{0x3004, Byte, 0x89}, {0x3006, Byte, 0xab}, {0x3008, Byte, 0xcd}, {0x300a, Byte, 0xef}}, sr: 0x2715, wantSR: 0x2715},
		{name: "MOVEP.L to register", src: "MOVEP.L (8,A4),D4", a: regs{4: 0x4000},
			mem:   []mem{{0x4008, Byte, 0xfe}, {0x400a, Byte, 0xdc}, {0x400c, Byte, 0xba}, {0x400e, Byte, 0x98}},
			wantD: regs{4: 0xfedcba98}, sr: 0x2715, wantSR: 0x2715},
		// Hand-encoded to pin the Motorola opmodes: $0188 is MOVEP.W D0,(d16,A0)
		// and $0148 is MOVEP.L (d16,A0),D0.
		{name: "MOVEP opmode store", src: "DC.W $0188,0", steps: 1, d: regs{0: 0x1234}, a: regs{0: 0x3000},
			wantMem: []mem{{0x3000, Byte, 0x12}, {0x3002, Byte, 0x34}}},
		{name: "MOVEP opmode load", src: "DC.W $0148,0", steps: 1, a: regs{0: 0x3000},
			mem:   []mem{{0x3000, Byte, 0xaa}, {0x3002, Byte, 0xbb}, {0x3004, Byte, 0xcc}, {0x3006, Byte, 0xdd}},
			wantD: regs{0: 0xaabbccdd}},
		{name: "MOVEM store and load", src: "MOVEM.L D0-D1/A1,-(A2)\nMOVEM.L (A2)+,D2-D3/A3",
			d: regs{0: 0x11111111, 1: 0x22222222}, a: regs{1: 0x33333333, 2: 0x3000},
			wantD: regs{2: 0x11111111, 3: 0x22222222}, wantA: regs{2: 0x3000, 3: 0x33333333}},
		{name: "MOVEM.W sign-extends", src: "MOVEM.W (A2)+,D0/A1", a: regs{2: 0x3000},
			mem:   []mem{{0x3000, Word, 0x8001}, {0x3002, Word, 0xfffe}},
			wantD: regs{0: 0xffff8001}, wantA: regs{1: 0xfffffffe, 2: 0x3004}},
		// The incremented address replaces what MOVEM loads into its base.
		{name: "MOVEM.L (An)+ loading An", src: "MOVEM.L (A1)+,D0/A1", a: regs{1: 0x3000},
			mem:   []mem{{0x3000, Long, 0x11111111}, {0x3004, Long, 0x22222222}},
			wantD: regs{0: 0x11111111}, wantA: regs{1: 0x3008}},
		{name: "MOVEM.W (A7)+ loading A7", src: "MOVEM.W (A7)+,A7", a: regs{7: 0x3000},
			mem: []mem{{0x3000, Word, 0x8000}}, wantA: regs{7: 0x3002}},
		// MOVEM.W (d16,PC),D0: the base is the displacement word at $2004.
		{name: "MOVEM (d16,PC)", src: "DC.W $4cba,$0001,$0010", steps: 1,
			mem: []mem{{0x2014, Word, 0x1234}, {0x2016, Word, 0x5678}}, wantD: regs{0: 0x1234}},
		{name: "MOVEM.L control modes", src: "MOVEM.L (A0)+,D2-D7/A4-A5\nMOVEM.L D2-D7/A4-A5,(A1)",
			a: regs{0: 0x3000, 1: 0x4000}, mem: []mem{{0x3000, Long, 0x000000ff}, {0x3004, Long, 0x000d000b}, {0x3008, Long, 0x00080002}, {0x300c, Long, 0x00020007}, {0x3010, Long, 0x00080001}, {0x3014, Long, 0x00070001}, {0x3018, Long, 0x00015555}, {0x301c, Long, 0x5555000d}},
			wantA: regs{0: 0x3020, 1: 0x4000}, wantMem: []mem{{0x4000, Long, 0x000000ff}, {0x4004, Long, 0x000d000b}, {0x4008, Long, 0x00080002}, {0x400c, Long, 0x00020007}, {0x4010, Long, 0x00080001}, {0x4014, Long, 0x00070001}, {0x4018, Long, 0x00015555}, {0x401c, Long, 0x5555000d}}},
		{name: "MOVEM.L (d16,An)", src: "MOVEM.L -56(A6),D2/D3/A2/A3", a: regs{6: 0x3050},
			mem:   []mem{{0x3018, Long, 0x11111111}, {0x301c, Long, 0x22222222}, {0x3020, Long, 0x33333333}, {0x3024, Long, 0x44444444}},
			wantD: regs{2: 0x11111111, 3: 0x22222222}, wantA: regs{2: 0x33333333, 3: 0x44444444, 6: 0x3050}},
	})
}
