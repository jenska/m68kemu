// Package state encodes the save states of the emulator's parts: a compact,
// big-endian byte stream that starts with a tag naming the part and a format
// version.
//
// A part lists its fields once, in a function that takes a Stream. The same
// function saves the fields when the Stream saves and loads them when it
// loads, so the two directions cannot drift apart:
//
//	func (m *MMU) state(s *state.Stream) {
//		s.U32(&m.tc)
//		s.U64(&m.crp)
//	}
//
// Part bundles such a function with the part's tag and version into
// MarshalBinary and UnmarshalBinary.
package state

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// ErrCorrupt reports a save state that ends early, carries extra bytes or
// holds an impossible value.
var ErrCorrupt = errors.New("m68kemu: corrupt save state")

// Stream saves values to a save state or loads them from one. Each method
// takes a pointer to the value: saving reads it, loading writes it. After
// the first error a loading Stream reads zeros and changes nothing more, and
// Load reports the error.
type Stream struct {
	loading bool
	version uint8
	buf     []byte
	err     error
}

// Save returns the save state of the part tag in format version, with the
// fields that fields lists.
func Save(tag string, version uint8, fields func(*Stream)) ([]byte, error) {
	s := &Stream{version: version}
	s.String(&tag)
	s.U8(&version)
	fields(s)
	return s.buf, s.err
}

// Load reads data, a save state of the part tag, into the fields that
// fields lists. The format version must not exceed maxVersion. Load fails
// with an error wrapping ErrCorrupt if data is corrupt, has bytes left over
// or has another version.
func Load(data []byte, tag string, maxVersion uint8, fields func(*Stream)) error {
	s := &Stream{loading: true, buf: data}
	var got string
	if s.String(&got); got != tag {
		if s.err != nil {
			return s.err
		}
		return fmt.Errorf("%w: a save state of %q, not %q", ErrCorrupt, got, tag)
	}
	if s.U8(&s.version); s.err != nil {
		return s.err
	}
	if s.version == 0 || s.version > maxVersion {
		return fmt.Errorf("%w: %s version %d, not 1 to %d", ErrCorrupt, tag, s.version, maxVersion)
	}
	fields(s)
	if s.err == nil && len(s.buf) != 0 {
		s.err = fmt.Errorf("%w: %d bytes left over", ErrCorrupt, len(s.buf))
	}
	return s.err
}

// Loading reports whether s loads a save state.
func (s *Stream) Loading() bool { return s.loading }

// Version returns the format version of the save state.
func (s *Stream) Version() uint8 { return s.version }

// take returns the next n bytes when loading, or nil after an error.
func (s *Stream) take(n int) []byte {
	if s.err != nil {
		return nil
	}
	if n < 0 || n > len(s.buf) {
		s.err = fmt.Errorf("%w: it ends early", ErrCorrupt)
		return nil
	}
	b := s.buf[:n]
	s.buf = s.buf[n:]
	return b
}

func (s *Stream) U8(p *uint8) {
	if !s.loading {
		s.buf = append(s.buf, *p)
	} else if b := s.take(1); b != nil {
		*p = b[0]
	}
}

func (s *Stream) U16(p *uint16) {
	if !s.loading {
		s.buf = binary.BigEndian.AppendUint16(s.buf, *p)
	} else if b := s.take(2); b != nil {
		*p = binary.BigEndian.Uint16(b)
	}
}

func (s *Stream) U32(p *uint32) {
	if !s.loading {
		s.buf = binary.BigEndian.AppendUint32(s.buf, *p)
	} else if b := s.take(4); b != nil {
		*p = binary.BigEndian.Uint32(b)
	}
}

func (s *Stream) U64(p *uint64) {
	if !s.loading {
		s.buf = binary.BigEndian.AppendUint64(s.buf, *p)
	} else if b := s.take(8); b != nil {
		*p = binary.BigEndian.Uint64(b)
	}
}

// Bool streams *p as one byte, 0 or 1.
func (s *Stream) Bool(p *bool) {
	var v uint8
	if *p {
		v = 1
	}
	s.U8(&v)
	switch {
	case !s.loading || s.err != nil:
	case v > 1:
		s.Fail("a bool that is neither 0 nor 1")
	default:
		*p = v == 1
	}
}

// Bools streams each of ps with Bool.
func (s *Stream) Bools(ps ...*bool) {
	for _, p := range ps {
		s.Bool(p)
	}
}

// Bytes streams *p with its length. A nil slice loads as nil, an empty one
// as empty. Loading gives *p a new array, so a copy of the owner that
// shares the old one keeps it.
func (s *Stream) Bytes(p *[]byte) {
	if !s.loading {
		if *p == nil {
			s.buf = binary.BigEndian.AppendUint32(s.buf, ^uint32(0))
			return
		}
		s.buf = binary.BigEndian.AppendUint32(s.buf, uint32(len(*p)))
		s.buf = append(s.buf, *p...)
		return
	}
	var n uint32
	if s.U32(&n); s.err != nil {
		return
	}
	if n == ^uint32(0) {
		*p = nil
		return
	}
	if b := s.take(int(n)); b != nil {
		*p = append(make([]byte, 0, len(b)), b...)
	}
}

// String streams *p as Bytes do.
func (s *Stream) String(p *string) {
	b := []byte(*p)
	s.Bytes(&b)
	if s.loading && s.err == nil {
		*p = string(b)
	}
}

// Fail records a corrupt value, described by what.
func (s *Stream) Fail(what string) {
	s.Error(fmt.Errorf("%w: %s", ErrCorrupt, what))
}

// Error records err unless an error is recorded already.
func (s *Stream) Error(err error) {
	if s.err == nil {
		s.err = err
	}
}

// Err returns the first error.
func (s *Stream) Err() error { return s.err }

type integer interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64
}

// Uint8 streams *p, an integer that fits in a byte, as U8 does.
func Uint8[T integer](s *Stream, p *T) {
	v := uint8(*p)
	if s.U8(&v); s.loading && s.err == nil {
		*p = T(v)
	}
}

// Int32 streams *p, an integer that fits in 32 bits, as the four bytes of
// its two's complement.
func Int32[T integer](s *Stream, p *T) {
	v := uint32(*p)
	if s.U32(&v); s.loading && s.err == nil {
		*p = T(int32(v))
	}
}

// Slice streams the elements of *p with elem, after its length. Loading
// gives *p a new array.
func Slice[T any](s *Stream, p *[]T, elem func(*Stream, *T)) {
	n := uint32(len(*p))
	if s.U32(&n); !s.loading {
		for i := range *p {
			elem(s, &(*p)[i])
		}
		return
	}
	var v []T
	for i := uint32(0); i < n && s.err == nil; i++ {
		var x T
		elem(s, &x)
		v = append(v, x)
	}
	if s.err == nil {
		*p = v
	}
}

// FixedSlice is Slice for a slice whose length the owner decides: a save
// state with another length is corrupt.
func FixedSlice[T any](s *Stream, p *[]T, elem func(*Stream, *T)) {
	n := uint32(len(*p))
	if s.U32(&n); s.loading && s.err == nil && n != uint32(len(*p)) {
		s.Fail(fmt.Sprintf("%d elements, not %d", n, len(*p)))
		return
	}
	v := *p
	if s.loading {
		v = make([]T, len(*p))
	}
	for i := range v {
		elem(s, &v[i])
	}
	if s.loading && s.err == nil {
		*p = v
	}
}

// Part is the save state of a part of type T: its tag, its format version
// and the function that lists its fields.
type Part[T any] struct {
	Tag     string
	Version uint8
	Fields  func(*T, *Stream)
}

// Save returns the save state of p.
func (pt Part[T]) Save(p *T) ([]byte, error) {
	return Save(pt.Tag, pt.Version, func(s *Stream) { pt.Fields(p, s) })
}

// Load reads data into a copy of *p and, if that succeeds, stores the copy
// in *p, so *p is unchanged on an error. Fields must give slices it loads
// new arrays (Bytes, Slice and FixedSlice do), and must not load through
// pointers that the copy shares with *p.
func (pt Part[T]) Load(p *T, data []byte) error {
	n := *p
	if err := Load(data, pt.Tag, pt.Version, func(s *Stream) { pt.Fields(&n, s) }); err != nil {
		return err
	}
	*p = n
	return nil
}
