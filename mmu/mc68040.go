package mmu

// Registers of the MC68040, beside TC, SRP and MMUSR.
const (
	URP  Register = BAC0 + 8 + iota // user root pointer
	ITT0                            // instruction transparent translation 0
	ITT1                            // instruction transparent translation 1
	DTT0                            // data transparent translation 0
	DTT1                            // data transparent translation 1
)

// MC68040 register and descriptor bits (MC68040 User's Manual, section 3).
const (
	tc040Enable   = 1 << 15
	tc040PageSize = 1 << 14 // 8 KB pages
	tc040Mask     = 0xc000
	rootMask040   = 0xfffffe00
	tt040Enable   = 1 << 15
	tt040AnyMode  = 1 << 14 // S field 1x: ignore FC2
	tt040Super    = 1 << 13 // S field 01: supervisor accesses only
	tt040WP       = 1 << 2
	tt040Mask     = 0xffffe364

	desc040Resident = 1 << 1 // UDT of table descriptors: 10 or 11
	desc040WP       = 1 << 2
	desc040U        = 1 << 3
	desc040M        = 1 << 4
	desc040S        = 1 << 7
	desc040G        = 1 << 10
	pdtInvalid      = 0
	pdtIndirect     = 2
)

// MMUSR bits of the MC68040, set by PTEST: the physical address in bits
// 31-12, then the page descriptor's attributes.
const (
	SR040Resident     uint32 = 1 << 0
	SR040Transparent  uint32 = 1 << 1
	SR040WriteProtect uint32 = 1 << 2
	SR040Modified     uint32 = 1 << 4
	SR040Supervisor   uint32 = 1 << 7
	SR040Global       uint32 = 1 << 10
	SR040BusError     uint32 = 1 << 11
)

// MC68040 is the MMU of the MC68040 (MC68040 User's Manual, section 3): an
// instruction and a data MMU, each with two transparent translation
// registers and a 64-entry, four-way set-associative ATC, which share the
// user and supervisor translation tables. The tables have three fixed
// levels for 4 KB or 8 KB pages. The CPU reaches the registers with MOVEC
// and runs PFLUSH and PTEST on it.
type MC68040 struct {
	mem        Memory
	tc         uint32
	urp, srp   uint32
	itt, dtt   [2]uint32
	mmusr      uint32
	iatc, datc atc040
}

// atc040 is one MMU's address translation cache: 16 sets of four entries,
// indexed by the four logical address bits above the page offset. A 2-bit
// counter, incremented on every access, picks the entry to replace when a
// set is full.
type atc040 struct {
	sets [16][4]entry040
	next uint8
}

// entry040 is a cached translation of one page. An entry is also made for a
// failed search (resident clear), so a retried access faults at once.
type entry040 struct {
	valid     bool
	super     bool   // FC2 of the accesses it translates
	page      uint32 // logical page number
	physical  uint32 // page frame address
	attrs     uint32 // U1, U0 and CM, in their descriptor bit positions
	global    bool
	resident  bool
	busError  bool // the search ended in a bus error
	wp        bool
	modified  bool
	superOnly bool
}

// NewMC68040 returns an MC68040 MMU that searches translation tables in mem,
// with translation and the transparent translation registers disabled.
func NewMC68040(mem Memory) *MC68040 {
	return &MC68040{mem: mem}
}

// Reset disables translation and the transparent translation registers. It
// keeps the page size and does not flush the ATCs.
func (m *MC68040) Reset() {
	m.tc &^= tc040Enable
	for i := range m.itt {
		m.itt[i] &^= tt040Enable
		m.dtt[i] &^= tt040Enable
	}
}

// Enabled reports whether the MMU takes part in accesses: while TC's E bit
// is set, and also while a transparent translation register is enabled,
// since those work without E and can write-protect their blocks.
func (m *MC68040) Enabled() bool {
	if m.tc&tc040Enable != 0 {
		return true
	}
	for i := range m.itt {
		if m.itt[i]&tt040Enable != 0 || m.dtt[i]&tt040Enable != 0 {
			return true
		}
	}
	return false
}

// Register returns an MMU register: TC (16 bits), URP, SRP, ITT0, ITT1,
// DTT0, DTT1 and MMUSR (32 bits). Other registers read as 0.
func (m *MC68040) Register(r Register) uint64 {
	switch r {
	case TC:
		return uint64(m.tc)
	case URP:
		return uint64(m.urp)
	case SRP:
		return uint64(m.srp)
	case ITT0, ITT1:
		return uint64(m.itt[r-ITT0])
	case DTT0, DTT1:
		return uint64(m.dtt[r-DTT0])
	case MMUSR:
		return uint64(m.mmusr)
	}
	return 0
}

// SetRegister loads an MMU register. The MC68040 checks no values and never
// flushes its ATCs on a register write, so flush is ignored.
func (m *MC68040) SetRegister(r Register, value uint64, flush bool) error {
	v := uint32(value)
	switch r {
	case TC:
		m.tc = v & tc040Mask
	case URP:
		m.urp = v & rootMask040
	case SRP:
		m.srp = v & rootMask040
	case ITT0, ITT1:
		m.itt[r-ITT0] = v & tt040Mask
	case DTT0, DTT1:
		m.dtt[r-DTT0] = v & tt040Mask
	case MMUSR:
		m.mmusr = v
	}
	return nil
}

// pageShift returns log2 of the page size.
func (m *MC68040) pageShift() uint32 {
	if m.tc&tc040PageSize != 0 {
		return 13
	}
	return 12
}

// instruction reports whether fc is an instruction fetch, which the
// instruction MMU translates; all other accesses go to the data MMU.
func instruction(fc uint8) bool { return fc&3 == 2 }

// transparent returns the transparent translation register of the MMU for
// fc that matches the access, TT0 before TT1.
func (m *MC68040) transparent(address uint32, fc uint8) (uint32, bool) {
	tts := &m.dtt
	if instruction(fc) {
		tts = &m.itt
	}
	for _, tt := range tts {
		if tt&tt040Enable == 0 {
			continue
		}
		if tt&tt040AnyMode == 0 && (fc&4 != 0) != (tt&tt040Super != 0) {
			continue
		}
		base, mask := tt>>24, (tt>>16)&0xff
		if (address>>24^base)&^mask&0xff == 0 {
			return tt, true
		}
	}
	return 0, false
}

// atc returns the ATC of the MMU for fc.
func (m *MC68040) atc(fc uint8) *atc040 {
	if instruction(fc) {
		return &m.iatc
	}
	return &m.datc
}

// Translate returns the translation of a read or write at address with
// function code fc. ok is false when the access must end in an access
// error.
func (m *MC68040) Translate(address uint32, fc uint8, write bool) (Translation, bool) {
	if fc == 7 {
		return Translation{Physical: address, Mask: 0x00ffffff, Writable: true}, true
	}
	if tt, ok := m.transparent(address, fc); ok {
		if write && tt&tt040WP != 0 {
			return Translation{}, false
		}
		return Translation{Physical: address, Mask: 0x00ffffff, Writable: tt&tt040WP == 0}, true
	}
	if m.tc&tc040Enable == 0 {
		return Translation{Physical: address, Mask: 0x00ffffff, Writable: true}, true
	}
	shift := m.pageShift()
	a := m.atc(fc)
	user := fc&4 == 0
	e := a.lookup(address, fc, shift)
	if e == nil || write && e.resident && !e.modified && !e.wp && !(user && e.superOnly) {
		// A miss, or the first write to the page, which sets M.
		e = m.load(a, address, fc, write)
	}
	if !e.resident || user && e.superOnly || write && e.wp {
		return Translation{}, false
	}
	pageMask := uint32(1)<<shift - 1
	return Translation{
		Physical: e.physical | address&pageMask,
		Mask:     pageMask,
		Writable: e.modified && !e.wp,
	}, true
}

// lookup returns the entry for the page of address with fc's FC2, or nil.
// Every access steps the replacement counter.
func (a *atc040) lookup(address uint32, fc uint8, shift uint32) *entry040 {
	a.next++
	page := address >> shift
	set := &a.sets[page&15]
	for i := range set {
		if e := &set[i]; e.valid && e.page == page && e.super == (fc&4 != 0) {
			return e
		}
	}
	return nil
}

// victim returns the entry of the set for page that a new translation
// replaces: an invalid one, or else the one the counter points to.
func (a *atc040) victim(page uint32) *entry040 {
	set := &a.sets[page&15]
	for i := range set {
		if !set[i].valid {
			return &set[i]
		}
	}
	return &set[a.next&3]
}

// flush invalidates the entries match selects.
func (a *atc040) flush(match func(*entry040) bool) {
	for s := range a.sets {
		for i := range a.sets[s] {
			if e := &a.sets[s][i]; e.valid && match(e) {
				e.valid = false
			}
		}
	}
}

// search040 is the outcome of a table search.
type search040 struct {
	physical  uint32
	resident  bool
	busError  bool
	wp        bool
	modified  bool
	superOnly bool
	global    bool
	attrs     uint32 // U1, U0 and CM of the page descriptor, in their bit positions
}

// search walks the three-level tree for address: the root table that URP
// or SRP points to, indexed by bits 31-25, a pointer table indexed by bits
// 24-18 and a page table indexed by bits 17-12 (4 KB pages) or 17-13 (8 KB
// pages). It sets the U bits of the descriptors it fetches and, for a
// write, the M bit of the page descriptor unless it is write protected or a
// user access to a supervisor-only page (Table 3-1).
func (m *MC68040) search(address uint32, fc uint8, write bool) search040 {
	var r search040
	eight := m.tc&tc040PageSize != 0
	base := m.urp & rootMask040
	if fc&4 != 0 {
		base = m.srp & rootMask040
	}
	// fetch reads the descriptor at, accumulates its write protection and
	// sets its U bit; ok is false at a bus error.
	fetch := func(at uint32) (uint32, bool) {
		d, err := m.mem.ReadLong(at)
		if err != nil {
			r.busError = true
			return 0, false
		}
		return d, true
	}
	used := func(at, d uint32) bool {
		if d&desc040U == 0 {
			if err := m.mem.WriteLong(at, d|desc040U); err != nil {
				r.busError = true
				return false
			}
		}
		return true
	}

	index := [2]uint32{address >> 25, (address >> 18) & 0x7f}
	for level, ix := range index {
		at := base + ix*4
		d, ok := fetch(at)
		if !ok || d&desc040Resident == 0 {
			return r
		}
		r.wp = r.wp || d&desc040WP != 0
		if !used(at, d) {
			return r
		}
		switch {
		case level == 0:
			base = d &^ 0x1ff // pointer table
		case eight:
			base = d &^ 0x7f // page table of 32 descriptors
		default:
			base = d &^ 0xff // page table of 64 descriptors
		}
	}

	pgi := (address >> 12) & 0x3f
	if eight {
		pgi = (address >> 13) & 0x1f
	}
	at := base + pgi*4
	pd, ok := fetch(at)
	if !ok {
		return r
	}
	if pd&3 == pdtIndirect {
		at = pd &^ 3
		if pd, ok = fetch(at); !ok {
			return r
		}
		if pd&3 == pdtIndirect {
			return r
		}
	}
	if pd&3 == pdtInvalid {
		return r
	}
	r.resident = true
	r.wp = r.wp || pd&desc040WP != 0
	r.superOnly = pd&desc040S != 0
	r.global = pd&desc040G != 0
	r.attrs = pd & 0x360 // U1, U0, CM
	updated := pd | desc040U
	if write && !r.wp && !(fc&4 == 0 && r.superOnly) {
		updated |= desc040M
	}
	r.modified = updated&desc040M != 0
	if updated != pd {
		if err := m.mem.WriteLong(at, updated); err != nil {
			r.busError, r.resident = true, false
			return r
		}
	}
	r.physical = pd &^ 0xfff
	if eight {
		r.physical = pd &^ 0x1fff
	}
	return r
}

// load searches the tables for address and caches the result in a, in
// place of any entry for the page.
func (m *MC68040) load(a *atc040, address uint32, fc uint8, write bool) *entry040 {
	shift := m.pageShift()
	if e := a.lookup(address, fc, shift); e != nil {
		e.valid = false
	}
	r := m.search(address, fc, write)
	page := address >> shift
	e := a.victim(page)
	*e = entry040{
		valid:     true,
		super:     fc&4 != 0,
		page:      page,
		physical:  r.physical,
		attrs:     r.attrs,
		busError:  r.busError,
		global:    r.global,
		resident:  r.resident,
		wp:        r.wp,
		modified:  r.modified,
		superOnly: r.superOnly,
	}
	return e
}

// FlushAll invalidates every entry of both ATCs (PFLUSHA).
func (m *MC68040) FlushAll() {
	all := func(*entry040) bool { return true }
	m.iatc.flush(all)
	m.datc.flush(all)
}

// Flush invalidates entries of both ATCs: with fcMask set, those whose FC2
// matches fc's; with byAddress, those of the page that holds address; and
// global entries only with shared. PFLUSH (An) is Flush(dfc, 4, An, true,
// true), PFLUSHN (An) the same with shared false, and PFLUSHAN Flush(0, 0,
// 0, false, false).
func (m *MC68040) Flush(fc, fcMask uint8, address uint32, byAddress, shared bool) {
	page := address >> m.pageShift()
	match := func(e *entry040) bool {
		return (shared || !e.global) &&
			(fcMask&4 == 0 || e.super == (fc&4 != 0)) &&
			(!byAddress || e.page == page)
	}
	m.iatc.flush(match)
	m.datc.flush(match)
}

// Load is not an MC68040 operation (it has no PLOAD); it does nothing.
func (m *MC68040) Load(address uint32, fc uint8, write bool) error { return nil }

// Test is PTESTR and PTESTW: it searches the tables for address as a read
// or write with function code fc would, replaces the ATC entry for the page
// with the result and sets MMUSR. A transparent translation register match
// sets only T and R. level is ignored, and the MC68040 returns no
// descriptor address.
func (m *MC68040) Test(address uint32, fc uint8, level int, write bool) (uint32, error) {
	if _, ok := m.transparent(address, fc); ok {
		m.mmusr = SR040Transparent | SR040Resident
		return 0, nil
	}
	m.mmusr = status040(m.load(m.atc(fc), address, fc, write))
	return 0, nil
}

// status040 returns the MMUSR value PTEST sets from the entry it loaded:
// only B after a bus error during the search, nothing for a nonresident
// page, else the page's physical address and attributes with R.
func status040(e *entry040) uint32 {
	switch {
	case e.busError:
		return SR040BusError
	case !e.resident:
		return 0
	}
	sr := e.physical | e.attrs | SR040Resident
	if e.global {
		sr |= SR040Global
	}
	if e.superOnly {
		sr |= SR040Supervisor
	}
	if e.modified {
		sr |= SR040Modified
	}
	if e.wp {
		sr |= SR040WriteProtect
	}
	return sr
}
