package m68kemu

import "testing"

// fcAccess is one access a fcRecorder saw.
type fcAccess struct {
	fc     FunctionCode
	withFC bool
	write  bool
	size   Size
	addr   uint32
}

// fcRecorder is a FunctionCodeDevice backed by memory that records every
// access. With supervisorOnly set it answers user accesses with a bus error,
// as the Atari ST's GLUE does for its I/O area.
type fcRecorder struct {
	start, end     uint32
	mem            []byte
	supervisorOnly bool
	accesses       []fcAccess
}

func newFCRecorder(start, end uint32) *fcRecorder {
	return &fcRecorder{start: start, end: end, mem: make([]byte, end-start+1)}
}

func (d *fcRecorder) AddressRange() (uint32, uint32) { return d.start, d.end }
func (d *fcRecorder) Reset()                         {}

func (d *fcRecorder) Read(s Size, a uint32) (uint32, error) {
	d.accesses = append(d.accesses, fcAccess{size: s, addr: a})
	return d.get(s, a), nil
}

func (d *fcRecorder) Write(s Size, a, v uint32) error {
	d.accesses = append(d.accesses, fcAccess{write: true, size: s, addr: a})
	d.put(s, a, v)
	return nil
}

func (d *fcRecorder) ReadFC(fc FunctionCode, s Size, a uint32) (uint32, error) {
	d.accesses = append(d.accesses, fcAccess{fc: fc, withFC: true, size: s, addr: a})
	if d.supervisorOnly && !fc.Supervisor() {
		return 0, BusError(a)
	}
	return d.get(s, a), nil
}

func (d *fcRecorder) WriteFC(fc FunctionCode, s Size, a, v uint32) error {
	d.accesses = append(d.accesses, fcAccess{fc: fc, withFC: true, write: true, size: s, addr: a})
	if d.supervisorOnly && !fc.Supervisor() {
		return BusError(a)
	}
	d.put(s, a, v)
	return nil
}

func (d *fcRecorder) get(s Size, a uint32) uint32 {
	var v uint32
	for i := range uint32(s) {
		v = v<<8 | uint32(d.mem[a-d.start+i])
	}
	return v
}

func (d *fcRecorder) put(s Size, a, v uint32) {
	for i := uint32(s); i > 0; i-- {
		d.mem[a-d.start+i-1] = byte(v)
		v >>= 8
	}
}

// codes returns the function codes of the recorded accesses.
func (d *fcRecorder) codes() []FunctionCode {
	var fcs []FunctionCode
	for _, a := range d.accesses {
		fcs = append(fcs, a.fc)
	}
	return fcs
}

func expectCodes(t *testing.T, d *fcRecorder, want ...FunctionCode) {
	t.Helper()
	got := d.codes()
	if len(got) != len(want) {
		t.Fatalf("function codes = %v, want %v", got, want)
	}
	for i := range got {
		if got[i] != want[i] || !d.accesses[i].withFC {
			t.Fatalf("function codes = %v, want %v (all through ReadFC/WriteFC)", got, want)
		}
	}
}

func TestDeviceSeesDataFunctionCode(t *testing.T) {
	for _, tt := range []struct {
		name string
		sr   uint16
		want FunctionCode
	}{
		{"supervisor", 0x2700, FCSupervisorData},
		{"user", 0x0000, FCUserData},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dev := newFCRecorder(0x20000, 0x200ff)
			cpu, _ := newEnvironmentFor(t, M68000, dev)
			load020(t, cpu, cpu.bus.devices[0].(*RAM), "MOVE.W $20000,D0\nMOVE.L D0,$20010\n")
			regs := cpu.Registers()
			regs.SR = tt.sr
			cpu.SetRegisters(regs)
			step(t, cpu)
			step(t, cpu)
			// The long write is two word cycles.
			expectCodes(t, dev, tt.want, tt.want, tt.want)
		})
	}
}

func TestDeviceSeesProgramFunctionCode(t *testing.T) {
	dev := newFCRecorder(0x20000, 0x200ff)
	cpu, _ := newEnvironmentFor(t, M68000, dev)
	dev.put(Word, 0x20000, 0x4e71) // NOP
	cpu.SetPC(0x20000)
	step(t, cpu)
	// The NOP and the word after it, which the MC68000 prefetches.
	expectCodes(t, dev, FCSupervisorProgram, FCSupervisorProgram)
}

func TestSupervisorOnlyDeviceBusErrorsUserAccess(t *testing.T) {
	dev := newFCRecorder(0xff8000, 0xff80ff)
	dev.supervisorOnly = true
	cpu, ram := newEnvironmentFor(t, M68000, dev)
	ram.Write(Long, XBusError<<2, 0x3000)
	load020(t, cpu, ram, "MOVE.W $FF8000,D0\n")

	regs := cpu.Registers()
	regs.SR = 0x0000
	regs.A[7] = 0x1800 // the user stack; SSP stays at $1000
	cpu.SetRegisters(regs)
	step(t, cpu)
	if pc := cpu.Registers().PC; pc != 0x3000 {
		t.Fatalf("PC = %#x, want the bus error handler", pc)
	}
	if fc := cpu.DebugState().LastFault.FunctionCode; fc != uint16(FCUserData) {
		t.Errorf("fault function code = %d, want %d", fc, FCUserData)
	}
}

func TestExceptionStackingUsesSupervisorData(t *testing.T) {
	dev := newFCRecorder(0x20000, 0x200ff)
	cpu, ram := newEnvironmentFor(t, M68000, dev)
	ram.Write(Long, XTrap<<2, 0x3000)
	load020(t, cpu, ram, "TRAP #0\n")
	regs := cpu.Registers()
	regs.SR = 0x0000
	regs.SSP = 0x20100 // the frame goes into the device
	cpu.SetRegisters(regs)
	step(t, cpu)
	// PC low, PC high, SR: three word writes.
	expectCodes(t, dev, FCSupervisorData, FCSupervisorData, FCSupervisorData)
}

func TestMovesUsesSFCAndDFC(t *testing.T) {
	dev := newFCRecorder(0x20000, 0x200ff)
	cpu, ram := newEnvironmentFor(t, M68010, dev)
	load020(t, cpu, ram, "MOVEQ #3,D0\nMOVEC D0,SFC\nMOVEQ #7,D0\nMOVEC D0,DFC\nMOVES.W $20000,D1\nMOVES.B D1,$20002\n")
	for range 6 {
		step(t, cpu)
	}
	expectCodes(t, dev, 3, FCCPUSpace)
}

func TestTranslatedAccessKeepsFunctionCode(t *testing.T) {
	dev := newFCRecorder(0x20000, 0x200ff)
	cpu, ram := newEnvironmentFor(t, M68040, dev)
	// MOVEC D0,ITT0 and MOVEC D0,DTT0 with a transparent window over all
	// addresses for both spaces, then a user read of the device.
	load020(t, cpu, ram, "MOVE.L #$00FFC000,D0\nDC.W $4E7B,$0004\nDC.W $4E7B,$0006\nMOVE #$0000,SR\nMOVE.W $20000,D1\n")
	for range 5 {
		step(t, cpu)
	}
	if !cpu.translating {
		t.Fatal("the MMU does not translate")
	}
	expectCodes(t, dev, FCUserData)
}

func TestBusReadWithoutFunctionCode(t *testing.T) {
	dev := newFCRecorder(0x20000, 0x200ff)
	bus := NewBus(MapDevice(0x20000, 0x200ff, dev))
	if _, err := bus.Read(Word, 0x20000); err != nil {
		t.Fatal(err)
	}
	if _, err := bus.ReadFC(FCUserProgram, Word, 0x20000); err != nil {
		t.Fatal(err)
	}
	if err := bus.WriteFC(FCSupervisorData, Long, 0x20004, 1); err != nil {
		t.Fatal(err)
	}
	want := []fcAccess{
		{size: Word, addr: 0x20000},
		{fc: FCUserProgram, withFC: true, size: Word, addr: 0x20000},
		{fc: FCSupervisorData, withFC: true, write: true, size: Word, addr: 0x20004},
		{fc: FCSupervisorData, withFC: true, write: true, size: Word, addr: 0x20006},
	}
	if len(dev.accesses) != len(want) {
		t.Fatalf("accesses = %+v, want %+v", dev.accesses, want)
	}
	for i := range want {
		if dev.accesses[i] != want[i] {
			t.Fatalf("access %d = %+v, want %+v", i, dev.accesses[i], want[i])
		}
	}
}

// fcRAM is a RAM that also wants to see function codes.
type fcRAM struct {
	*RAM
	seen int
}

func (r *fcRAM) ReadFC(_ FunctionCode, s Size, a uint32) (uint32, error) {
	r.seen++
	return r.RAM.Read(s, a)
}

func (r *fcRAM) WriteFC(_ FunctionCode, s Size, a, v uint32) error {
	r.seen++
	return r.RAM.Write(s, a, v)
}

func TestFunctionCodeMemoryDeviceIsNotDirect(t *testing.T) {
	ram := &fcRAM{RAM: NewRAM(0, 0x10000)}
	ram.Write(Long, 0, 0x1000)
	ram.Write(Long, 4, 0x2000)
	ram.Write(Word, 0x2000, 0x4e71) // NOP
	cpu, err := NewCPU(NewBus(ram))
	if err != nil {
		t.Fatal(err)
	}
	seen := ram.seen
	step(t, cpu)
	if ram.seen == seen {
		t.Fatal("the CPU read a FunctionCodeDevice's memory directly")
	}
}

func TestFunctionCodeString(t *testing.T) {
	if s := FCSupervisorProgram.String(); s != "supervisor program" {
		t.Errorf("String = %q", s)
	}
	if !FCSupervisorData.Supervisor() || FCUserProgram.Supervisor() || !FCUserProgram.Program() || FCUserData.Program() {
		t.Error("Supervisor/Program wrong")
	}
}
