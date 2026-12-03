package mmu_test

import (
	"bytes"
	"testing"

	"github.com/jenska/m68kemu"
)

// TestSaveStateKeepsATC saves a CPU whose MMU has cached a translation that
// no longer matches the tables, loads the state into another CPU, and checks
// that it still translates with the cached entry until a flush.
func TestSaveStateKeepsATC(t *testing.T) {
	const source = `
	MOVE.L	$10000,D0		; physical $30000, now in the ATC
` + epilogue + `
probe:	MOVE.L	$10000,D1
	BRA	probe
flush:	PFLUSHA
	MOVE.L	$10000,D1
	BRA	flush
`
	setup := func(m *machine) {
		setupTask2(m) // $10000 holds 1, $30000 holds 3
	}
	tests := []struct {
		name       string
		run        func(*testing.T, string, func(*machine)) *machine
		prologue   string
		descriptor uint32
	}{
		{"MC68030", run, prologue, pageDescriptor(remapped >> 12)},
		{"MC68851", run851, prologue, pageDescriptor(remapped >> 12)},
		{"MC68040", run040, prologue040, page040(remapped >> 12)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := tt.run(t, tt.prologue+source, setup)
			m.expectPC(t, "done")
			if d0 := m.cpu.Registers().D[0]; d0 != 3 {
				t.Fatalf("D0 = %d, want 3 from physical $30000", d0)
			}
			// Map the page one-to-one without a flush.
			m.ram.Write(m68kemu.Long, tt.descriptor, remapped|1)
			var saved bytes.Buffer
			if err := m.cpu.SaveState(&saved); err != nil {
				t.Fatal(err)
			}

			m2 := tt.run(t, tt.prologue+source, setup)
			probe := func(label string, steps int) uint32 {
				m2.cpu.SetPC(m2.labels[label])
				for range steps {
					if err := m2.cpu.Step(); err != nil {
						t.Fatal(err)
					}
				}
				return m2.cpu.Registers().D[1]
			}
			// Give the second CPU the one-to-one translation in its ATC, so
			// only the loaded state can bring the stale one back.
			m2.ram.Write(m68kemu.Long, tt.descriptor, remapped|1)
			if d1 := probe("flush", 2); d1 != 1 {
				t.Fatalf("D1 = %d before loading, want 1", d1)
			}
			if err := m2.cpu.LoadState(&saved); err != nil {
				t.Fatal(err)
			}
			if d1 := probe("probe", 1); d1 != 3 {
				t.Fatalf("D1 = %d, want 3 through the restored ATC entry", d1)
			}
			if d1 := probe("flush", 2); d1 != 1 {
				t.Fatalf("D1 = %d after a flush, want 1 through the tables", d1)
			}
		})
	}
}
