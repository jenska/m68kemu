package m68kemu

import (
	"fmt"
	"testing"
)

func TestMoveUspAllRegisterForms(t *testing.T) {
	for reg := range uint16(8) {
		t.Run(fmt.Sprintf("A%d", reg), func(t *testing.T) {
			cpu, _ := newEnvironment(t)
			cpu.regs.SR = srSupervisor

			source := uint32(0x1000 + reg*0x100)
			cpu.regs.A[reg] = source
			if reg == 7 {
				cpu.regs.SSP = source
				cpu.regs.A[7] = source
			}

			toUSP := uint16(0x4e60) | reg
			if opcodesFor(M68000).handlers[toUSP] == nil {
				t.Fatalf("MOVE A%d,USP opcode %04x not registered", reg, toUSP)
			}
			if opcodesFor(M68000).cycles[toUSP] != 4 {
				t.Fatalf("MOVE A%d,USP cycles=%d, want 4", reg, opcodesFor(M68000).cycles[toUSP])
			}
			if err := cpu.executeInstruction(toUSP); err != nil {
				t.Fatalf("MOVE A%d,USP failed: %v", reg, err)
			}
			if cpu.regs.USP != source {
				t.Fatalf("USP=%08x, want %08x after MOVE A%d,USP", cpu.regs.USP, source, reg)
			}

			destination := uint32(0x8000 + reg*0x100)
			cpu.regs.USP = destination

			fromUSP := uint16(0x4e68) | reg
			if opcodesFor(M68000).handlers[fromUSP] == nil {
				t.Fatalf("MOVE USP,A%d opcode %04x not registered", reg, fromUSP)
			}
			if opcodesFor(M68000).cycles[fromUSP] != 4 {
				t.Fatalf("MOVE USP,A%d cycles=%d, want 4", reg, opcodesFor(M68000).cycles[fromUSP])
			}
			if err := cpu.executeInstruction(fromUSP); err != nil {
				t.Fatalf("MOVE USP,A%d failed: %v", reg, err)
			}
			if cpu.regs.A[reg] != destination {
				t.Fatalf("A%d=%08x, want %08x after MOVE USP,A%d", reg, cpu.regs.A[reg], destination, reg)
			}

			if cpu.Cycles() != 8 {
				t.Fatalf("cycles=%d, want 8 after both MOVE USP forms", cpu.Cycles())
			}
		})
	}
}

func TestMoveUspPrivilegeViolationAllRegisterForms(t *testing.T) {
	tests := make([]struct {
		name   string
		opcode uint16
		reg    uint16
	}, 0, 16)

	for reg := range uint16(8) {
		tests = append(tests,
			struct {
				name   string
				opcode uint16
				reg    uint16
			}{name: fmt.Sprintf("MoveA%dToUSP", reg), opcode: 0x4e60 | reg, reg: reg},
			struct {
				name   string
				opcode uint16
				reg    uint16
			}{name: fmt.Sprintf("MoveUSPToA%d", reg), opcode: 0x4e68 | reg, reg: reg},
		)
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cpu, ram := newEnvironment(t)
			startPC := cpu.regs.PC
			supervisorSP := cpu.regs.A[7]
			userSP := uint32(0x4000)
			handler := uint32(0x5000)

			cpu.regs.SSP = supervisorSP
			cpu.regs.USP = userSP
			cpu.regs.A[7] = userSP
			cpu.regs.SR &^= srSupervisor
			cpu.regs.A[tt.reg] = 0x12345678
			expectedUSP := cpu.regs.A[7]

			if err := ram.Write(Long, uint32(XPrivViolation<<2), handler); err != nil {
				t.Fatalf("failed to seed privilege vector: %v", err)
			}
			if err := ram.Write(Word, startPC, uint32(tt.opcode)); err != nil {
				t.Fatalf("failed to write opcode %04x: %v", tt.opcode, err)
			}

			if err := cpu.Step(); err != nil {
				t.Fatalf("step failed: %v", err)
			}

			if cpu.regs.PC != handler {
				t.Fatalf("PC=%08x, want %08x", cpu.regs.PC, handler)
			}
			if cpu.regs.USP != expectedUSP {
				t.Fatalf("USP=%08x, want %08x after privilege violation", cpu.regs.USP, expectedUSP)
			}
			if tt.reg != 7 && cpu.regs.A[tt.reg] != 0x12345678 {
				t.Fatalf("A%d changed on privilege violation: got %08x want %08x", tt.reg, cpu.regs.A[tt.reg], uint32(0x12345678))
			}
			expectedSP := supervisorSP - exceptionFrameSize
			if cpu.regs.A[7] != expectedSP {
				t.Fatalf("SP=%08x, want %08x after privilege violation", cpu.regs.A[7], expectedSP)
			}
			stackedPC, err := ram.Read(Long, expectedSP+uint32(Word))
			if err != nil {
				t.Fatalf("failed to read stacked PC: %v", err)
			}
			if stackedPC != startPC+uint32(Word) {
				t.Fatalf("stacked PC=%08x, want %08x", stackedPC, startPC+uint32(Word))
			}
			if cpu.Cycles() != uint64(exceptionCyclesPrivilege) {
				t.Fatalf("cycles=%d, want %d", cpu.Cycles(), exceptionCyclesPrivilege)
			}
		})
	}
}

// newEnvironment starts at PC $2000 with SSP $1000 and SR $2700.
func TestControlFlow(t *testing.T) {
	runInstrCases(t, []instrCase{
		{name: "SEQ true", src: "SEQ D0", sr: srZero, wantD: regs{0: 0xff}},
		{name: "SEQ false", src: "SEQ D0", sr: srNegative, d: regs{0: 0x55}, wantD: regs{0: 0}},
		{name: "DBRA loop", src: "MOVEQ #1,D0\nloop: DBRA D0,loop\nNOP", wantPC: 0x2006, wantD: regs{0: 0xffff}},
		// The displacement is based on the extension word's address.
		{name: "DBRA branches", src: "loop: DBRA D0,loop", d: regs{0: 1}, wantPC: 0x2000, wantD: regs{0: 0}},
		{name: "BSR and RTS", src: "BRA.S main\ninc: ADD.L D1,D0\nRTS\nmain: MOVEQ #1,D0\nMOVEQ #1,D1\nBSR.S inc\nNOP",
			wantD: regs{0: 2}},
		{name: "JSR", src: "JSR $2008\nNOP\nRTS", steps: 1, wantPC: 0x2008, wantA: regs{7: 0xffc},
			wantMem: []mem{{0xffc, Long, 0x2006}}},
		{name: "BSR.W", src: "BSR.W sub\nNOP\nNOP\nsub: RTS", steps: 1, wantPC: 0x2008, wantA: regs{7: 0xffc},
			wantMem: []mem{{0xffc, Long, 0x2004}}},
		{name: "JMP", src: "JMP $3000", steps: 2, mem: []mem{{0x3000, Word, 0x7002}}, wantD: regs{0: 2}}, // MOVEQ #2,D0
		{name: "MOVE USP", src: "MOVE.L #$4000,A0\nMOVE.L #0,A1\nMOVE A0,USP\nMOVE USP,A1", wantA: regs{1: 0x4000}},
		{name: "LINK and UNLK", src: "LINK A6,#-4\nUNLK A6", a: regs{6: 0x11112222, 7: 0x3000},
			wantA: regs{6: 0x11112222, 7: 0x3000}, wantMem: []mem{{0x2ffc, Long, 0x11112222}}},
		// LINK A7 pushes A7 after decrementing it for the push.
		{name: "LINK A7", src: "LINK A7,#-8", a: regs{7: 0x3000},
			wantA: regs{7: 0x2ff4}, wantMem: []mem{{0x2ffc, Long, 0x2ffc}}},
		{name: "CHK in bounds", src: "CHK D1,D0", d: regs{0: 5, 1: 10}, ccr: "-nzvc"},
		{name: "CHK negative", src: "CHK D1,D0", d: regs{0: 0xffffffff, 1: 10},
			mem: []mem{{6 << 2, Long, 0x4000}}, wantPC: 0x4000, wantSR: 0x2708},
		// The flags the manual leaves undefined, as the MC68000 sets them:
		// Z from Dn, V and C clear, N changed only by a trap.
		{name: "CHK above the bound clears N", src: "CHK D1,D0", sr: 0x270b, d: regs{0: 20, 1: 10},
			mem: []mem{{6 << 2, Long, 0x4000}}, wantPC: 0x4000, wantSR: 0x2700},
		{name: "CHK negative above a negative bound", src: "CHK D1,D0", d: regs{0: 0xffffffff, 1: 0xfffffffb},
			mem: []mem{{6 << 2, Long, 0x4000}}, wantPC: 0x4000, wantSR: 0x2708},
		{name: "CHK in bounds keeps N", src: "CHK D1,D0", sr: 0x2708, d: regs{0: 5, 1: 10}, ccr: "-Nzvc"},
		{name: "CHK zero sets Z", src: "CHK D1,D0", sr: 0x2703, d: regs{0: 0, 1: 10}, ccr: "-nZvc"},
	})
}
