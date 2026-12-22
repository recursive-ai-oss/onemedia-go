package container

import (
	"math"
	"math/bits"
	"time"
)

// Rational is the fraction Num/Den. The readers give it in lowest terms with
// both parts positive; the zero value means unknown.
type Rational struct {
	Num, Den int64
}

// Float returns Num/Den, or 0 when Den is 0.
func (r Rational) Float() float64 {
	if r.Den == 0 {
		return 0
	}
	return float64(r.Num) / float64(r.Den)
}

// Duration converts a count of ticks to time, taking r as the length of one
// tick in seconds, as in [Track.Timebase]. It rounds up to the next
// nanosecond, so that Ticks(Duration(n)) is n again for any tick of at least a
// nanosecond. It saturates instead of overflowing and returns 0 when Num or Den
// is not positive.
func (r Rational) Duration(ticks int64) time.Duration {
	if r.Num <= 0 || r.Den <= 0 {
		return 0
	}
	if r.Num > math.MaxInt64/int64(time.Second) {
		switch {
		case ticks > 0:
			return math.MaxInt64
		case ticks < 0:
			return math.MinInt64
		}
		return 0
	}
	// ceil(x) = -floor(-x); MinInt64 has no negation and saturates anyway.
	if ticks == math.MinInt64 {
		ticks++
	}
	v := mulDivFloor(-ticks, r.Num*int64(time.Second), r.Den)
	if v == math.MinInt64 {
		return math.MaxInt64
	}
	return time.Duration(-v)
}

// Ticks converts a time to a count of ticks, taking r as the length of one
// tick in seconds. It rounds down (toward negative infinity), saturates instead
// of overflowing and returns 0 when Num or Den is not positive.
func (r Rational) Ticks(d time.Duration) int64 {
	if r.Num <= 0 || r.Den <= 0 {
		return 0
	}
	if r.Num > math.MaxInt64/int64(time.Second) {
		if d < 0 {
			return -1
		}
		return 0
	}
	return mulDivFloor(int64(d), r.Den, r.Num*int64(time.Second))
}

// mulDivFloor returns floor(x*a/b) for positive a and b, saturated to int64.
func mulDivFloor(x, a, b int64) int64 {
	neg := x < 0
	ux := uint64(x)
	if neg {
		ux = -ux
	}
	hi, lo := bits.Mul64(ux, uint64(a))
	if hi >= uint64(b) {
		if neg {
			return math.MinInt64
		}
		return math.MaxInt64
	}
	q, rem := bits.Div64(hi, lo, uint64(b))
	if !neg {
		return int64(min(q, math.MaxInt64))
	}
	if q >= 1<<63 {
		return math.MinInt64
	}
	if rem != 0 {
		q++
	}
	return int64(-q)
}
