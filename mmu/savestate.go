package mmu

import "github.com/jenska/m68kemu/internal/state"

// Save states of the MMUs. MarshalBinary saves the registers and the address
// translation caches, so a restored MMU translates as the saved one did, also
// with entries that no longer match the tables. The memory the tables are
// searched in is not part of the state. UnmarshalBinary loads a state saved
// from the same kind of MMU and leaves the MMU unchanged on an error.

const stateVersion = 1

func encodeATC(e *state.Encoder, a *atc) {
	e.U32(uint32(len(a.entries)))
	for _, x := range a.entries {
		e.Bool(x.valid)
		e.Bool(x.used)
		e.U8(x.fc)
		e.U8(x.alias)
		e.U8(x.root)
		e.U32(x.logical)
		e.U32(x.physical)
		for _, b := range []bool{x.bus, x.ci, x.wp, x.modified, x.gate, x.shared, x.locked} {
			e.Bool(b)
		}
	}
}

func decodeATC(d *state.Decoder, a *atc) {
	if n := d.U32(); n != uint32(len(a.entries)) {
		d.Fail("an ATC of another size")
		return
	}
	entries := make([]atcEntry, len(a.entries))
	for i := range entries {
		x := &entries[i]
		x.valid = d.Bool()
		x.used = d.Bool()
		x.fc = d.U8()
		x.alias = d.U8()
		x.root = d.U8()
		x.logical = d.U32()
		x.physical = d.U32()
		for _, b := range []*bool{&x.bus, &x.ci, &x.wp, &x.modified, &x.gate, &x.shared, &x.locked} {
			*b = d.Bool()
		}
	}
	a.entries = entries
}

// MarshalBinary implements encoding.BinaryMarshaler.
func (m *MC68030) MarshalBinary() ([]byte, error) {
	e := state.NewEncoder("mmu.MC68030", stateVersion)
	e.U32(m.tc)
	e.U64(m.crp)
	e.U64(m.srp)
	e.U32(m.tt[0])
	e.U32(m.tt[1])
	e.U16(m.mmusr)
	encodeATC(e, &m.atc)
	return e.Data(), nil
}

// UnmarshalBinary implements encoding.BinaryUnmarshaler.
func (m *MC68030) UnmarshalBinary(data []byte) error {
	d, _, err := state.NewDecoder(data, "mmu.MC68030", stateVersion)
	if err != nil {
		return err
	}
	n := *m
	n.tc = d.U32()
	n.crp = d.U64()
	n.srp = d.U64()
	n.tt[0] = d.U32()
	n.tt[1] = d.U32()
	n.mmusr = d.U16()
	decodeATC(d, &n.atc)
	if err := d.Finish(); err != nil {
		return err
	}
	*m = n
	return nil
}

// MarshalBinary implements encoding.BinaryMarshaler.
func (m *MC68851) MarshalBinary() ([]byte, error) {
	e := state.NewEncoder("mmu.MC68851", stateVersion)
	e.U32(m.tc)
	e.U64(m.crp)
	e.U64(m.srp)
	e.U64(m.drp)
	e.U16(m.psr)
	e.U16(m.pcsr)
	e.U16(m.ac)
	e.U8(m.cal)
	e.U8(m.val)
	e.U8(m.scc)
	for i := range m.bad {
		e.U16(m.bad[i])
		e.U16(m.bac[i])
	}
	encodeATC(e, &m.atc)
	for _, r := range m.rpt {
		e.U64(r.rp)
		e.Bool(r.valid)
		e.Bool(r.used)
	}
	e.U8(m.alias)
	return e.Data(), nil
}

// UnmarshalBinary implements encoding.BinaryUnmarshaler.
func (m *MC68851) UnmarshalBinary(data []byte) error {
	d, _, err := state.NewDecoder(data, "mmu.MC68851", stateVersion)
	if err != nil {
		return err
	}
	n := *m
	n.tc = d.U32()
	n.crp = d.U64()
	n.srp = d.U64()
	n.drp = d.U64()
	n.psr = d.U16()
	n.pcsr = d.U16()
	n.ac = d.U16()
	n.cal = d.U8()
	n.val = d.U8()
	n.scc = d.U8()
	for i := range n.bad {
		n.bad[i] = d.U16()
		n.bac[i] = d.U16()
	}
	decodeATC(d, &n.atc)
	for i := range n.rpt {
		n.rpt[i] = rptEntry{rp: d.U64(), valid: d.Bool(), used: d.Bool()}
	}
	n.alias = d.U8()
	if err := d.Finish(); err != nil {
		return err
	}
	*m = n
	return nil
}

func encodeATC040(e *state.Encoder, a *atc040) {
	for _, set := range a.sets {
		for _, x := range set {
			e.Bool(x.valid)
			e.Bool(x.super)
			e.U32(x.page)
			e.U32(x.physical)
			e.U32(x.attrs)
			for _, b := range []bool{x.global, x.resident, x.busError, x.wp, x.modified, x.superOnly} {
				e.Bool(b)
			}
		}
	}
	e.U8(a.next)
}

func decodeATC040(d *state.Decoder, a *atc040) {
	for s := range a.sets {
		for i := range a.sets[s] {
			x := &a.sets[s][i]
			x.valid = d.Bool()
			x.super = d.Bool()
			x.page = d.U32()
			x.physical = d.U32()
			x.attrs = d.U32()
			for _, b := range []*bool{&x.global, &x.resident, &x.busError, &x.wp, &x.modified, &x.superOnly} {
				*b = d.Bool()
			}
		}
	}
	a.next = d.U8()
}

// MarshalBinary implements encoding.BinaryMarshaler.
func (m *MC68040) MarshalBinary() ([]byte, error) {
	e := state.NewEncoder("mmu.MC68040", stateVersion)
	e.U32(m.tc)
	e.U32(m.urp)
	e.U32(m.srp)
	for i := range m.itt {
		e.U32(m.itt[i])
		e.U32(m.dtt[i])
	}
	e.U32(m.mmusr)
	encodeATC040(e, &m.iatc)
	encodeATC040(e, &m.datc)
	return e.Data(), nil
}

// UnmarshalBinary implements encoding.BinaryUnmarshaler.
func (m *MC68040) UnmarshalBinary(data []byte) error {
	d, _, err := state.NewDecoder(data, "mmu.MC68040", stateVersion)
	if err != nil {
		return err
	}
	n := *m
	n.tc = d.U32()
	n.urp = d.U32()
	n.srp = d.U32()
	for i := range n.itt {
		n.itt[i] = d.U32()
		n.dtt[i] = d.U32()
	}
	n.mmusr = d.U32()
	decodeATC040(d, &n.iatc)
	decodeATC040(d, &n.datc)
	if err := d.Finish(); err != nil {
		return err
	}
	*m = n
	return nil
}
