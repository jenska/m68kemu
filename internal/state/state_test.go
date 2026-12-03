package state

import (
	"errors"
	"reflect"
	"testing"
)

type sample struct {
	a     uint8
	b     uint16
	c     uint32
	d     uint64
	flag  bool
	data  []byte
	name  string
	small int
	neg   int
	list  []uint16
	fixed []uint32
}

func (x *sample) state(s *Stream) {
	s.U8(&x.a)
	s.U16(&x.b)
	s.U32(&x.c)
	s.U64(&x.d)
	s.Bool(&x.flag)
	s.Bytes(&x.data)
	s.String(&x.name)
	Uint8(s, &x.small)
	Int32(s, &x.neg)
	Slice(s, &x.list, (*Stream).U16)
	FixedSlice(s, &x.fixed, (*Stream).U32)
}

var samplePart = Part[sample]{Tag: "test.sample", Version: 2, Fields: (*sample).state}

func newSample() sample {
	return sample{a: 1, b: 0x203, c: 0x4050607, d: 0x8090a0b0c0d0e0f, flag: true,
		data: []byte{}, name: "x", small: 200, neg: -5, list: []uint16{7, 8}, fixed: []uint32{9, 10, 11}}
}

func TestPartRoundTrip(t *testing.T) {
	x := newSample()
	data, err := samplePart.Save(&x)
	if err != nil {
		t.Fatal(err)
	}
	y := sample{fixed: make([]uint32, 3)}
	if err := samplePart.Load(&y, data); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(x, y) {
		t.Fatalf("loaded %+v, want %+v", y, x)
	}
	if y.data == nil {
		t.Error("an empty byte string loaded as nil")
	}
	y.fixed[0] = 99
	if x.fixed[0] != 9 {
		t.Error("the loaded slice shares the saved one's array")
	}
}

func TestPartLoadLeavesValueOnError(t *testing.T) {
	x := newSample()
	data, _ := samplePart.Save(&x)
	tests := map[string][]byte{
		"short":       data[:len(data)-1],
		"extra":       append(append([]byte{}, data...), 0),
		"other tag":   mustSave(t, "test.other", 1),
		"new version": mustSave(t, "test.sample", 3),
	}
	// The flag byte follows tag, version, a, b, c and d.
	bad := append([]byte{}, data...)
	bad[4+len("test.sample")+1+1+2+4+8] = 2
	tests["bad bool"] = bad
	fixed := sample{fixed: make([]uint32, 2)}
	for name, data := range tests {
		y := fixed
		y.fixed = []uint32{1, 2}
		if err := samplePart.Load(&y, data); err == nil {
			t.Errorf("%s: no error", name)
		}
		if !reflect.DeepEqual(y.fixed, []uint32{1, 2}) || y.a != 0 {
			t.Errorf("%s: the value changed", name)
		}
	}
	// A FixedSlice of another length.
	y := sample{fixed: make([]uint32, 2)}
	if err := samplePart.Load(&y, data); !errors.Is(err, ErrCorrupt) {
		t.Errorf("FixedSlice of another length: %v, want ErrCorrupt", err)
	}
}

func mustSave(t *testing.T, tag string, version uint8) []byte {
	t.Helper()
	data, err := Save(tag, version, func(*Stream) {})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestNilBytes(t *testing.T) {
	var b []byte
	data, _ := Save("t", 1, func(s *Stream) { s.Bytes(&b) })
	got := []byte{1}
	if err := Load(data, "t", 1, func(s *Stream) { s.Bytes(&got) }); err != nil || got != nil {
		t.Fatalf("nil loaded as %v, %v", got, err)
	}
}
