package mmu

import "github.com/jenska/m68kemu/internal/state"

// Save states of the MMUs. MarshalBinary saves the registers and the address
// translation caches, so a restored MMU translates as the saved one did, also
// with entries that no longer match the tables. The memory the tables are
// searched in is not part of the state. UnmarshalBinary loads a state saved
// from the same kind of MMU and leaves the MMU unchanged on an error.

const stateVersion = 1

var (
	mc68030State = state.Part[MC68030]{Tag: "mmu.MC68030", Version: stateVersion, Fields: (*MC68030).state}
	mc68851State = state.Part[MC68851]{Tag: "mmu.MC68851", Version: stateVersion, Fields: (*MC68851).state}
	mc68040State = state.Part[MC68040]{Tag: "mmu.MC68040", Version: stateVersion, Fields: (*MC68040).state}
)

func (a *atc) state(s *state.Stream) {
	state.FixedSlice(s, &a.entries, func(s *state.Stream, x *atcEntry) {
		s.Bools(&x.valid, &x.used)
		s.U8(&x.fc)
		s.U8(&x.alias)
		s.U8(&x.root)
		s.U32(&x.logical)
		s.U32(&x.physical)
		s.Bools(&x.bus, &x.ci, &x.wp, &x.modified, &x.gate, &x.shared, &x.locked)
	})
}

func (m *MC68030) state(s *state.Stream) {
	s.U32(&m.tc)
	s.U64(&m.crp)
	s.U64(&m.srp)
	s.U32(&m.tt[0])
	s.U32(&m.tt[1])
	s.U16(&m.mmusr)
	m.atc.state(s)
}

// MarshalBinary implements encoding.BinaryMarshaler.
func (m *MC68030) MarshalBinary() ([]byte, error) { return mc68030State.Save(m) }

// UnmarshalBinary implements encoding.BinaryUnmarshaler.
func (m *MC68030) UnmarshalBinary(data []byte) error { return mc68030State.Load(m, data) }

func (m *MC68851) state(s *state.Stream) {
	s.U32(&m.tc)
	s.U64(&m.crp)
	s.U64(&m.srp)
	s.U64(&m.drp)
	s.U16(&m.psr)
	s.U16(&m.pcsr)
	s.U16(&m.ac)
	s.U8(&m.cal)
	s.U8(&m.val)
	s.U8(&m.scc)
	for i := range m.bad {
		s.U16(&m.bad[i])
		s.U16(&m.bac[i])
	}
	m.atc.state(s)
	for i := range m.rpt {
		r := &m.rpt[i]
		s.U64(&r.rp)
		s.Bools(&r.valid, &r.used)
	}
	s.U8(&m.alias)
}

// MarshalBinary implements encoding.BinaryMarshaler.
func (m *MC68851) MarshalBinary() ([]byte, error) { return mc68851State.Save(m) }

// UnmarshalBinary implements encoding.BinaryUnmarshaler.
func (m *MC68851) UnmarshalBinary(data []byte) error { return mc68851State.Load(m, data) }

func (a *atc040) state(s *state.Stream) {
	for i := range a.sets {
		for j := range a.sets[i] {
			x := &a.sets[i][j]
			s.Bools(&x.valid, &x.super)
			s.U32(&x.page)
			s.U32(&x.physical)
			s.U32(&x.attrs)
			s.Bools(&x.global, &x.resident, &x.busError, &x.wp, &x.modified, &x.superOnly)
		}
	}
	s.U8(&a.next)
}

func (m *MC68040) state(s *state.Stream) {
	s.U32(&m.tc)
	s.U32(&m.urp)
	s.U32(&m.srp)
	for i := range m.itt {
		s.U32(&m.itt[i])
		s.U32(&m.dtt[i])
	}
	s.U32(&m.mmusr)
	m.iatc.state(s)
	m.datc.state(s)
}

// MarshalBinary implements encoding.BinaryMarshaler.
func (m *MC68040) MarshalBinary() ([]byte, error) { return mc68040State.Save(m) }

// UnmarshalBinary implements encoding.BinaryUnmarshaler.
func (m *MC68040) UnmarshalBinary(data []byte) error { return mc68040State.Load(m, data) }
