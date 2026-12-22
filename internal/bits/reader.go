// Package bits reads the bit-level syntax of video headers: the fixed and
// variable length descriptors of ITU-T H.264 and H.265 (clause 7.2 and 9), and
// of the AV1 (clause 4.10) and VP9 (clause 4) bitstream specifications.
package bits

import (
	"fmt"
	"io"
	"math"
	mathbits "math/bits"

	"recursiveai.org/go/onemedia/internal/core"
)

var (
	errPastEnd = fmt.Errorf("%w: header ends early: %w", core.ErrFormat, io.ErrUnexpectedEOF)
	errRange   = fmt.Errorf("%w: value out of range", core.ErrFormat)
)

// Reader reads bits from a byte slice, most significant bit first.
//
// Errors are sticky: the first read past the end, or of a value outside its
// range, sets Err, and every later read returns zero and consumes nothing. A
// parser can therefore read a run of fields and check Err once, provided that
// it bounds every loop by a range-checked value or also checks Err inside it.
// The errors wrap core.ErrFormat.
type Reader struct {
	data []byte
	pos  int // in bits
	err  error
}

// NewReader returns a Reader over data, which it does not copy or modify.
func NewReader(data []byte) Reader { return Reader{data: data} }

// Err returns the first error, or nil.
func (r *Reader) Err() error { return r.err }

// Fail records err as the Reader's error unless it already has one, for checks
// the caller makes itself.
func (r *Reader) Fail(err error) {
	if r.err == nil {
		r.err = err
	}
}

// Pos returns the number of bits consumed.
func (r *Reader) Pos() int { return r.pos }

// Left returns the number of bits not yet consumed.
func (r *Reader) Left() int { return len(r.data)*8 - r.pos }

// Aligned reports whether the position is on a byte boundary.
func (r *Reader) Aligned() bool { return r.pos&7 == 0 }

// Align advances to the next byte boundary, if not on one.
func (r *Reader) Align() {
	if r.err == nil {
		r.pos = (r.pos + 7) &^ 7
	}
}

// Skip advances by n bits. A negative n is a range error.
func (r *Reader) Skip(n int) {
	switch {
	case r.err != nil:
	case n < 0:
		r.err = errRange
	case n > r.Left():
		r.err = errPastEnd
	default:
		r.pos += n
	}
}

// Bits reads an unsigned field of n bits, 0 to 64: u(n) and f(n). A wider n is
// a range error.
func (r *Reader) Bits(n int) uint64 {
	if r.err != nil {
		return 0
	}
	if n < 0 || n > 64 {
		r.err = errRange
		return 0
	}
	if n > r.Left() {
		r.err = errPastEnd
		return 0
	}
	var v uint64
	for n > 0 {
		avail := 8 - r.pos&7
		take := min(avail, n)
		b := r.data[r.pos>>3] >> (avail - take)
		v = v<<take | uint64(b)&(1<<take-1)
		r.pos += take
		n -= take
	}
	return v
}

// U reads an unsigned field of n bits, at most 32.
func (r *Reader) U(n int) uint32 {
	if n > 32 {
		r.Fail(errRange)
		return 0
	}
	return uint32(r.Bits(n))
}

// Flag reads one bit.
func (r *Reader) Flag() bool { return r.Bits(1) != 0 }

// UE reads ue(v), an unsigned Exp-Golomb code. Values run from 0 to 1<<32-2
// (H.264 and H.265 clause 9); a longer code is a range error.
func (r *Reader) UE() uint32 {
	zeros := 0
	for !r.Flag() {
		if r.err != nil {
			return 0
		}
		if zeros++; zeros > 31 {
			r.err = errRange
			return 0
		}
	}
	v := uint32(1)<<zeros - 1 + r.U(zeros)
	if r.err != nil {
		return 0
	}
	return v
}

// UEMax reads ue(v) and requires it to be at most max.
func (r *Reader) UEMax(max uint32) uint32 {
	v := r.UE()
	if v > max {
		r.Fail(errRange)
		return 0
	}
	return v
}

// SE reads se(v), a signed Exp-Golomb code, from -(1<<31)+1 to 1<<31-1.
func (r *Reader) SE() int32 {
	k := r.UE()
	// Table 9-3: 0, 1, -1, 2, -2, ...
	if k&1 != 0 {
		return int32(k/2 + 1)
	}
	return -int32(k / 2)
}

// SERange reads se(v) and requires it to lie in [lo, hi]. On error it returns
// 0, whether or not that is in the range.
func (r *Reader) SERange(lo, hi int32) int32 {
	v := r.SE()
	if r.err != nil {
		return 0
	}
	if v < lo || v > hi {
		r.err = errRange
		return 0
	}
	return v
}

// TE reads te(v) for a syntax element whose largest value is max: ue(v), or a
// single inverted bit when max is 1 or less.
func (r *Reader) TE(max uint32) uint32 {
	if max > 1 {
		return r.UEMax(max)
	}
	if r.Flag() || r.err != nil {
		return 0
	}
	if max == 0 {
		r.err = errRange
		return 0
	}
	return 1
}

// MoreRBSPData is more_rbsp_data() of H.264 and H.265: whether anything comes
// before the rbsp_trailing_bits, that is before the last one bit of the data.
// The data must be unescaped (see Unescape).
func (r *Reader) MoreRBSPData() bool {
	if r.err != nil {
		return false
	}
	for i := len(r.data) - 1; i >= r.pos>>3; i-- {
		if b := r.data[i]; b != 0 {
			return r.pos < i*8+7-mathbits.TrailingZeros8(b)
		}
	}
	return false
}

// UVLC reads uvlc() of AV1 clause 4.10.3. A code with 32 or more leading zeros
// gives 1<<32-1.
func (r *Reader) UVLC() uint32 {
	zeros := 0
	for !r.Flag() {
		if r.err != nil {
			return 0
		}
		zeros++
	}
	if zeros >= 32 {
		return math.MaxUint32
	}
	v := r.U(zeros)
	if r.err != nil {
		return 0
	}
	return v + 1<<zeros - 1
}

// LEB128 reads leb128() of AV1 clause 4.10.5: at most eight bytes, low groups
// first, with a value that fits 32 bits.
func (r *Reader) LEB128() uint32 {
	var v uint64
	for i := 0; i < 8; i++ {
		b := r.Bits(8)
		v |= (b & 0x7f) << (7 * i)
		if b&0x80 == 0 {
			break
		}
	}
	if v > math.MaxUint32 {
		r.Fail(errRange)
	}
	if r.err != nil {
		return 0
	}
	return uint32(v)
}

// SU reads su(n) of AV1 clause 4.10.6, an n-bit two's complement integer with
// n from 1 to 32.
func (r *Reader) SU(n int) int32 {
	if n < 1 {
		r.Fail(errRange)
		return 0
	}
	v := r.U(n)
	if r.err != nil {
		return 0
	}
	return int32(v<<(32-n)) >> (32 - n)
}

// S reads s(n) of VP9 clause 4: an n-bit magnitude, then a sign bit. n is from
// 0 to 31.
func (r *Reader) S(n int) int32 {
	if n > 31 {
		r.Fail(errRange)
		return 0
	}
	v := int32(r.U(n))
	if r.Flag() {
		return -v
	}
	return v
}

// NS reads ns(n) of AV1 clause 4.10.7, a value from 0 to n-1. n of 0 is a range
// error.
func (r *Reader) NS(n uint32) uint32 {
	if n == 0 {
		r.Fail(errRange)
		return 0
	}
	w := mathbits.Len32(n)
	m := uint32(uint64(1)<<w - uint64(n))
	v := r.U(w - 1)
	if v >= m {
		v = v<<1 - m + r.U(1)
	}
	if r.err != nil {
		return 0
	}
	return v
}
