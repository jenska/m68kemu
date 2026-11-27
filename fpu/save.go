package fpu

import (
	"encoding/binary"
	"errors"
)

// ErrFrameFormat reports an FRESTORE frame the FPU does not accept. The CPU
// takes it as a format error.
var ErrFrameFormat = errors.New("fpu: invalid FRESTORE frame")

// FSAVE frames start with a long: version (bits 31-24), size of the rest of
// the frame in bytes (bits 23-16) and a reserved word. A null frame (version
// 0) means the FPU is in its reset state; an idle frame holds the internal
// state between instructions.
const idleVersion = 0x1f

// The MC68040's frames have version $41: an idle frame of only the header,
// and the unimplemented-instruction ($30) and busy ($60) frames, which the
// FPU never saves because it implements every instruction, but restores as
// idle ones (MC68040 User's Manual 9.8).
const (
	version040 = 0x41
	unimp040   = 0x30
	busy040    = 0x60
)

// version returns the version byte of the model's idle frame.
func (f *FPU) version() uint32 {
	if f.model == MC68040 {
		return version040
	}
	return idleVersion
}

// idleSize returns the size of the idle frame after its header.
func (f *FPU) idleSize() int {
	switch f.model {
	case MC68882:
		return 0x38
	case MC68040:
		return 0
	}
	return 0x18
}

// FrameHeader returns the first long of the frame Save would produce.
func (f *FPU) FrameHeader() uint32 {
	if f.null {
		return 0
	}
	return f.version()<<24 | uint32(f.idleSize())<<16
}

// Save returns the FSAVE frame: a null frame in the reset state, an idle
// frame otherwise. The idle frame of the MC68881 and MC68882 records a
// pending exception in its first byte; the rest is zero.
func (f *FPU) Save() []byte {
	if f.frame != nil { // the state of a reduced MC68040's trap
		frame := f.frame
		f.frame = nil
		return frame
	}
	frame := binary.BigEndian.AppendUint32(nil, f.FrameHeader())
	if f.null || f.idleSize() == 0 {
		return frame
	}
	state := make([]byte, f.idleSize())
	state[0] = f.pending
	return append(frame, state...)
}

// Restore loads an FSAVE frame. A null frame resets the FPU; an idle frame
// of the model's size restores its pending exception.
func (f *FPU) Restore(frame []byte) error {
	if len(frame) < 4 {
		return ErrFrameFormat
	}
	header := binary.BigEndian.Uint32(frame)
	switch {
	case header>>24 == 0:
		f.Reset()
		return nil
	case f.model == MC68040:
		size := int(header >> 16 & 0xff)
		if header>>24 != version040 || size != 0 && size != unimp040 && size != busy040 || len(frame) != 4+size {
			return ErrFrameFormat
		}
		if size == 0 {
			f.null, f.pending, f.frame = false, 0, nil
		} else {
			f.restoreState040(frame)
		}
		return nil
	case header>>24 == idleVersion && int(header>>16&0xff) == f.idleSize() && len(frame) == 4+f.idleSize():
		f.null = false
		f.pending = frame[4]
		return nil
	}
	return ErrFrameFormat
}
