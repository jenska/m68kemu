package m68kemu

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The SingleStepTests 68000 suite (github.com/SingleStepTests/680x0, folder
// 68000/v1) records the state before and after one instruction of a real
// MC68000, with its bus cycles. TestSingleStepTests runs them when
// M68K_SST_DIR names a folder with the suite's .json.gz files;
// M68K_SST_FILES limits it to files whose names contain one of a
// comma-separated list of words, M68K_SST_ONLY to "address" (the tests
// that take an address error) or "normal" (the others), and
// M68K_SST_NOCYCLES, when set, leaves out the comparison of the cycles.

type sstState struct {
	D0, D1, D2, D3, D4, D5, D6, D7 uint32
	A0, A1, A2, A3, A4, A5, A6     uint32
	USP, SSP                       uint32
	SR                             uint16
	PC                             uint32
	Prefetch                       []uint16
	RAM                            [][2]uint32
}

type sstTest struct {
	Name         string
	Initial      sstState `json:"initial"`
	Final        sstState `json:"final"`
	Length       uint64   `json:"length"`
	Transactions [][]any  `json:"transactions"`
}

func (s *sstState) d() [8]uint32 {
	return [8]uint32{s.D0, s.D1, s.D2, s.D3, s.D4, s.D5, s.D6, s.D7}
}

func (s *sstState) a() [7]uint32 {
	return [7]uint32{s.A0, s.A1, s.A2, s.A3, s.A4, s.A5, s.A6}
}

// addressError reports whether the test takes an address error: it reads
// vector 3.
func (t *sstTest) addressError() bool {
	for _, tr := range t.Transactions {
		if len(tr) >= 4 && tr[0] == "r" {
			if a, ok := tr[3].(float64); ok && (a == 0x0c || a == 0x0e) {
				return true
			}
		}
	}
	return false
}

// sstRunner runs tests on one CPU with 16 MB of RAM.
type sstRunner struct {
	cpu     *CPU
	ram     *RAM
	touched []uint32
}

func newSSTRunner(tb testing.TB) *sstRunner {
	ram := NewRAM(0, 1<<24)
	cpu, err := newCPU(NewBus(ram), cpuConfig{model: M68000})
	if err != nil {
		tb.Fatal(err)
	}
	return &sstRunner{cpu: cpu, ram: ram}
}

// run runs test t and returns its differences from the recorded final
// state, empty if there are none.
func (r *sstRunner) run(t *sstTest) []string {
	mem := r.ram.Bytes()
	for _, a := range r.touched {
		mem[a] = 0
	}
	r.touched = r.touched[:0]
	for _, b := range t.Initial.RAM {
		mem[b[0]&0xffffff] = byte(b[1])
		r.touched = append(r.touched, b[0]&0xffffff)
	}
	for _, b := range t.Final.RAM {
		r.touched = append(r.touched, b[0]&0xffffff)
	}

	cpu := r.cpu
	in := &t.Initial
	cpu.regs = Registers{D: in.d(), PC: in.PC, SR: in.SR, SSP: in.SSP, USP: in.USP}
	a := in.a()
	copy(cpu.regs.A[:7], a[:])
	if in.SR&srSupervisor != 0 {
		cpu.regs.A[7] = in.SSP
	} else {
		cpu.regs.A[7] = in.USP
	}
	cpu.cycles = 0
	cpu.stopped, cpu.halted = false, false
	cpu.flowChanged = false
	cpu.prefetchValid, cpu.prefetchAddress, cpu.prefetchWord = true, in.PC, in.Prefetch[0]
	cpu.aheadValid, cpu.aheadWord = true, in.Prefetch[1]
	cpu.code, cpu.data = fastPage{}, fastPage{}
	cpu.refreshTracing()

	var diffs []string
	if err := cpu.Step(); err != nil {
		diffs = append(diffs, fmt.Sprintf("Step: %v", err))
	}

	out := &t.Final
	diff := func(name string, got, want uint32) {
		if got != want {
			diffs = append(diffs, fmt.Sprintf("%s %08x, want %08x", name, got, want))
		}
	}
	for i, want := range out.d() {
		diff(fmt.Sprintf("D%d", i), cpu.regs.D[i], want)
	}
	for i, want := range out.a() {
		diff(fmt.Sprintf("A%d", i), cpu.regs.A[i], want)
	}
	usp, ssp := cpu.regs.USP, cpu.regs.SSP
	if cpu.regs.SR&srSupervisor != 0 {
		ssp = cpu.regs.A[7]
	} else {
		usp = cpu.regs.A[7]
	}
	diff("USP", usp, out.USP)
	diff("SSP", ssp, out.SSP)
	diff("SR", uint32(cpu.regs.SR), uint32(out.SR))
	diff("PC", cpu.regs.PC, out.PC)
	for _, b := range out.RAM {
		name := fmt.Sprintf("RAM %06x", b[0])
		if off := b[0] - out.SSP; off < 14 && out.SSP != t.Initial.SSP {
			name = fmt.Sprintf("frame+%d", off)
		}
		diff(name, uint32(mem[b[0]&0xffffff]), b[1])
	}
	if len(diffs) == 0 && cpu.cycles != t.Length && os.Getenv("M68K_SST_NOCYCLES") == "" {
		diffs = append(diffs, fmt.Sprintf("cycles %d, want %d", cpu.cycles, t.Length))
	}
	return diffs
}

func loadSSTFile(tb testing.TB, path string) []sstTest {
	f, err := os.Open(path)
	if err != nil {
		tb.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		tb.Fatal(err)
	}
	var tests []sstTest
	if err := json.NewDecoder(z).Decode(&tests); err != nil {
		tb.Fatalf("%s: %v", path, err)
	}
	return tests
}

func TestSingleStepTests(t *testing.T) {
	dir := os.Getenv("M68K_SST_DIR")
	if dir == "" {
		t.Skip("M68K_SST_DIR is not set")
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.json.gz"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no .json.gz files in %s", dir)
	}
	var only []string
	if s := os.Getenv("M68K_SST_FILES"); s != "" {
		only = strings.Split(s, ",")
	}
	which := os.Getenv("M68K_SST_ONLY")

	r := newSSTRunner(t)
	total, failed := 0, 0
	fields := map[string]int{}
	for _, path := range files {
		name := strings.TrimSuffix(filepath.Base(path), ".json.gz")
		if only != nil && !slices.ContainsFunc(only, func(s string) bool { return strings.Contains(name, s) }) {
			continue
		}
		tests := loadSSTFile(t, path)
		n, bad := 0, 0
		var first []string
		for i := range tests {
			tc := &tests[i]
			if ae := tc.addressError(); which == "address" && !ae || which == "normal" && ae {
				continue
			}
			n++
			if diffs := r.run(tc); len(diffs) != 0 {
				bad++
				seen := map[string]bool{}
				for _, d := range diffs {
					f, _, _ := strings.Cut(d, " ")
					if !seen[f] {
						seen[f] = true
						fields[f]++
					}
				}
				if len(first) < 3 {
					first = append(first, tc.Name+": "+strings.Join(diffs, "; "))
				}
			}
		}
		total += n
		failed += bad
		if bad != 0 {
			t.Logf("%-12s %5d of %5d differ, e.g.\n\t%s", name, bad, n, strings.Join(first, "\n\t"))
		}
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int { return fields[b] - fields[a] })
	var summary []string
	for _, k := range keys {
		summary = append(summary, fmt.Sprintf("%s %d", k, fields[k]))
	}
	t.Logf("tests differing per field: %s", strings.Join(summary, ", "))
	t.Logf("%d of %d tests differ", failed, total)
	if failed != 0 {
		t.Fail()
	}
}
