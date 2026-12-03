// Package state encodes the save states of the emulator's parts: a compact,
// big-endian byte stream that starts with a tag naming the part and a format
// version.
package state

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// ErrCorrupt reports a save state that ends early, carries extra bytes or
// holds an impossible value.
var ErrCorrupt = errors.New("corrupt save state")

// Encoder appends values to a save state.
type Encoder struct {
	buf []byte
}

// NewEncoder starts a save state of the part tag in format version.
func NewEncoder(tag string, version uint8) *Encoder {
	e := &Encoder{}
	e.String(tag)
	e.U8(version)
	return e
}

// Data returns the encoded save state.
func (e *Encoder) Data() []byte { return e.buf }

func (e *Encoder) U8(v uint8)   { e.buf = append(e.buf, v) }
func (e *Encoder) U16(v uint16) { e.buf = binary.BigEndian.AppendUint16(e.buf, v) }
func (e *Encoder) U32(v uint32) { e.buf = binary.BigEndian.AppendUint32(e.buf, v) }
func (e *Encoder) U64(v uint64) { e.buf = binary.BigEndian.AppendUint64(e.buf, v) }

func (e *Encoder) Bool(v bool) {
	if v {
		e.U8(1)
	} else {
		e.U8(0)
	}
}

// Bytes appends b with its length; a nil b reads back as nil, an empty one
// as empty.
func (e *Encoder) Bytes(b []byte) {
	if b == nil {
		e.U32(^uint32(0))
		return
	}
	e.U32(uint32(len(b)))
	e.buf = append(e.buf, b...)
}

func (e *Encoder) String(s string) { e.Bytes([]byte(s)) }

// Decoder reads the values of a save state back. After the first error every
// read returns zero, and Finish reports the error.
type Decoder struct {
	buf []byte
	err error
}

// NewDecoder starts reading data, a save state of the part tag. It returns
// the format version, which must not exceed maxVersion.
func NewDecoder(data []byte, tag string, maxVersion uint8) (*Decoder, uint8, error) {
	d := &Decoder{buf: data}
	if got := d.String(); got != tag {
		if d.err != nil {
			return nil, 0, d.err
		}
		return nil, 0, fmt.Errorf("%w: a save state of %q, not %q", ErrCorrupt, got, tag)
	}
	version := d.U8()
	if d.err != nil {
		return nil, 0, d.err
	}
	if version == 0 || version > maxVersion {
		return nil, 0, fmt.Errorf("unsupported %s save state version %d", tag, version)
	}
	return d, version, nil
}

func (d *Decoder) take(n int) []byte {
	if d.err != nil {
		return nil
	}
	if n < 0 || n > len(d.buf) {
		d.err = fmt.Errorf("%w: it ends early", ErrCorrupt)
		return nil
	}
	b := d.buf[:n]
	d.buf = d.buf[n:]
	return b
}

func (d *Decoder) U8() uint8 {
	if b := d.take(1); b != nil {
		return b[0]
	}
	return 0
}

func (d *Decoder) U16() uint16 {
	if b := d.take(2); b != nil {
		return binary.BigEndian.Uint16(b)
	}
	return 0
}

func (d *Decoder) U32() uint32 {
	if b := d.take(4); b != nil {
		return binary.BigEndian.Uint32(b)
	}
	return 0
}

func (d *Decoder) U64() uint64 {
	if b := d.take(8); b != nil {
		return binary.BigEndian.Uint64(b)
	}
	return 0
}

func (d *Decoder) Bool() bool {
	switch d.U8() {
	case 0:
		return false
	case 1:
		return true
	}
	d.Fail("a bool that is neither 0 nor 1")
	return false
}

// Bytes returns a copy of the next byte string.
func (d *Decoder) Bytes() []byte {
	n := d.U32()
	if n == ^uint32(0) || d.err != nil {
		return nil
	}
	b := d.take(int(n))
	if b == nil {
		return nil
	}
	return append(make([]byte, 0, len(b)), b...)
}

func (d *Decoder) String() string { return string(d.Bytes()) }

// Fail records a corrupt value, described by what.
func (d *Decoder) Fail(what string) {
	if d.err == nil {
		d.err = fmt.Errorf("%w: %s", ErrCorrupt, what)
	}
}

// Err returns the first error.
func (d *Decoder) Err() error { return d.err }

// Finish returns the first error, or an error if bytes are left over.
func (d *Decoder) Finish() error {
	if d.err == nil && len(d.buf) != 0 {
		d.err = fmt.Errorf("%w: %d bytes left over", ErrCorrupt, len(d.buf))
	}
	return d.err
}
