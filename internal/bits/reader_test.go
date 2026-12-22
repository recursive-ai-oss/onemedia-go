package bits

import (
	"bytes"
	"errors"
	"io"
	"math"
	"testing"

	"recursiveai.org/go/onemedia/internal/core"
)

// pack turns a string of 0s and 1s (spaces ignored) into bytes, padded with
// zeros.
func pack(s string) []byte {
	var b []byte
	n := 0
	for _, c := range s {
		if c == ' ' {
			continue
		}
		if n%8 == 0 {
			b = append(b, 0)
		}
		if c == '1' {
			b[n/8] |= 0x80 >> (n % 8)
		}
		n++
	}
	return b
}

func check[T comparable](t *testing.T, name, in string, read func(*Reader) T, want T) {
	t.Helper()
	r := NewReader(pack(in))
	if got := read(&r); got != want || r.Err() != nil {
		t.Errorf("%s(%s) = %v, %v; want %v", name, in, got, r.Err(), want)
	}
}

func TestDescriptors(t *testing.T) {
	bits := func(n int) func(*Reader) uint64 {
		return func(r *Reader) uint64 { return r.Bits(n) }
	}
	check(t, "Bits", "101", bits(3), 5)
	check(t, "Bits", "10000001 00000000 11111111 00000000 00000000 00000000 00000000 00000001", bits(64), 0x8100ff0000000001)
	check(t, "Skip", "00000 11111", func(r *Reader) uint32 { r.Skip(5); return r.U(5) }, 31)

	// H.264 Tables 9-2 and 9-3.
	for in, want := range map[string]uint32{"1": 0, "010": 1, "011": 2, "00100": 3, "0001001": 8} {
		check(t, "UE", in, (*Reader).UE, want)
	}
	for in, want := range map[string]int32{"1": 0, "010": 1, "011": -1, "00100": 2, "00101": -2} {
		check(t, "SE", in, (*Reader).SE, want)
	}
	zeros31 := "0000000000000000000000000000000"
	ones31 := "1111111111111111111111111111111"
	check(t, "UE", zeros31+"1"+ones31, (*Reader).UE, math.MaxUint32-1)
	check(t, "SE", zeros31+"1"+ones31, (*Reader).SE, -math.MaxInt32)
	check(t, "SE", zeros31+"1"+ones31[1:]+"0", (*Reader).SE, math.MaxInt32)
	check(t, "TE", "0", func(r *Reader) uint32 { return r.TE(1) }, 1)
	check(t, "TE", "1", func(r *Reader) uint32 { return r.TE(1) }, 0)
	check(t, "TE", "011", func(r *Reader) uint32 { return r.TE(2) }, 2)

	// AV1 4.10.
	check(t, "UVLC", "1", (*Reader).UVLC, 0)
	check(t, "UVLC", "011", (*Reader).UVLC, 2)
	check(t, "UVLC", zeros31+"0 1", (*Reader).UVLC, math.MaxUint32)
	check(t, "LEB128", "00000101", (*Reader).LEB128, 5)
	check(t, "LEB128", "11100101 10001110 00100110", (*Reader).LEB128, 624485)
	check(t, "SU", "1110", func(r *Reader) int32 { return r.SU(4) }, -2)
	check(t, "SU", "0111", func(r *Reader) int32 { return r.SU(4) }, 7)
	check(t, "SU", ones31+"1", func(r *Reader) int32 { return r.SU(32) }, -1)
	// ns(5): 0, 1, 2 take two bits; 3 and 4 take three.
	ns := func(r *Reader) uint32 { return r.NS(5) }
	for in, want := range map[string]uint32{"00": 0, "01": 1, "10": 2, "110": 3, "111": 4} {
		check(t, "NS", in, ns, want)
	}
	check(t, "NS", "", func(r *Reader) uint32 { return r.NS(1) }, 0)
	check(t, "NS", ones31+"1", func(r *Reader) uint32 { return r.NS(math.MaxUint32) }, math.MaxUint32-1)

	// VP9 s(n): magnitude then sign.
	check(t, "S", "0101 1", func(r *Reader) int32 { return r.S(4) }, -5)
	check(t, "S", "0101 0", func(r *Reader) int32 { return r.S(4) }, 5)
}

func TestErrors(t *testing.T) {
	for name, f := range map[string]func(*Reader){
		"end":     func(r *Reader) { r.U(17) },
		"skip":    func(r *Reader) { r.Skip(math.MaxInt) },
		"UE":      func(r *Reader) { r.Skip(16); r.UE() },
		"UVLC":    func(r *Reader) { r.UVLC() },
		"LEB128":  func(r *Reader) { r.Skip(12); r.LEB128() },
		"UEMax":   func(r *Reader) { r.Skip(16); r.UEMax(3) },
		"wide":    func(r *Reader) { r.Bits(65) },
		"negskip": func(r *Reader) { r.Skip(-1) },
		"NS":      func(r *Reader) { r.NS(0) },
		"SU":      func(r *Reader) { r.SU(0) },
	} {
		r := NewReader([]byte{0, 0})
		f(&r)
		err := r.Err()
		if !errors.Is(err, core.ErrFormat) {
			t.Errorf("%s: %v", name, err)
		}
		pos := r.Pos()
		if r.U(1) != 0 || r.Flag() || r.UE() != 0 || r.UVLC() != 0 || r.Pos() != pos || r.Err() != err {
			t.Errorf("%s: error is not sticky", name)
		}
	}
	r := NewReader(nil)
	r.U(1)
	if !errors.Is(r.Err(), io.ErrUnexpectedEOF) {
		t.Error(r.Err())
	}
	// Out of range values.
	for name, f := range map[string]func(*Reader){
		"UE too long": func(r *Reader) { r.UE() },
		"LEB128 wide": func(r *Reader) { r.Skip(40); r.LEB128() },
	} {
		r := NewReader([]byte{0, 0, 0, 0, 0xff, 0xff, 0xff, 0xff, 0xff, 0x7f})
		f(&r)
		if r.Err() != errRange {
			t.Errorf("%s: %v", name, r.Err())
		}
	}
	r = NewReader(pack("00101"))
	if r.SERange(-1, 1) != 0 || r.Err() != errRange {
		t.Error(r.Err())
	}
}

func TestMoreRBSPData(t *testing.T) {
	for _, c := range []struct {
		in   string
		skip int
		want bool
	}{
		{"10000000", 0, false},
		{"01010000", 2, true},
		{"01010000", 3, false},
		{"00000001 10000000 00000000 00000000", 7, true},
		{"00000001 10000000 00000000 00000000", 8, false},
		{"00000000", 0, false},
	} {
		r := NewReader(pack(c.in))
		r.Skip(c.skip)
		if r.MoreRBSPData() != c.want {
			t.Errorf("%s after %d: %v", c.in, c.skip, !c.want)
		}
	}
}

func TestUnescape(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"", ""},
		{"\x00\x00\x03\x01", "\x00\x00\x01"},
		{"\x00\x00\x03\x00\x00\x03", "\x00\x00\x00\x00"},
		{"\x00\x00\x03\x03", "\x00\x00\x03"},
		{"\x00\x01\x03", "\x00\x01\x03"},
	} {
		if got := Unescape([]byte("x"), []byte(c.in)); string(got) != "x"+c.want {
			t.Errorf("%q: %q", c.in, got)
		}
	}
}

// FuzzReader reads data with a sequence of operations chosen by ops.
func FuzzReader(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}, []byte{0, 0, 3, 1, 0xff, 0x80, 0, 0, 0})
	f.Add([]byte{5, 5, 5}, bytes.Repeat([]byte{0}, 20))
	f.Add([]byte{6, 7}, bytes.Repeat([]byte{0xff}, 20))
	f.Fuzz(func(t *testing.T, ops, data []byte) {
		if len(Unescape(nil, data)) > len(data) {
			t.Fatal("Unescape grew")
		}
		r := NewReader(data)
		for _, op := range ops {
			pos, n := r.Pos(), int(op>>4)*5-2
			switch op & 15 {
			case 0:
				r.Bits(n)
			case 1:
				r.U(n)
			case 2:
				r.UE()
			case 3:
				r.SERange(int32(-n), int32(n))
			case 4:
				r.TE(uint32(op >> 4))
			case 5:
				r.UVLC()
			case 6:
				r.LEB128()
			case 7:
				r.SU(n)
			case 8:
				if v := r.NS(uint32(n + 2)); n > 0 && v >= uint32(n+2) {
					t.Fatal("NS out of range", v, n+2)
				}
			case 9:
				r.S(n)
			case 10:
				r.Skip(n)
				r.Align()
			case 11:
				r.MoreRBSPData()
			default:
				r.UEMax(uint32(op))
			}
			if r.Pos() < pos || r.Left() < 0 {
				t.Fatal("position", pos, r.Pos(), r.Left())
			}
		}
	})
}
