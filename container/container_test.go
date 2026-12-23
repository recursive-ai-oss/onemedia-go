package container

import (
	"errors"
	"math"
	"testing"
	"time"

	"recursiveai.org/go/onemedia/internal/core"
)

func TestRational(t *testing.T) {
	for _, r := range []Rational{{1, 1000}, {1, 48000}, {1, 90000}, {1001, 30000}, {1, 1e9}} {
		for _, n := range []int64{0, 1, -1, 2, 7, 1023, -1024, 1e12 / r.Num} {
			if got := r.Ticks(r.Duration(n)); got != n {
				t.Errorf("%v: Ticks(Duration(%d)) = %d", r, n, got)
			}
		}
	}
	ms := Rational{1, 1000}
	for _, c := range []struct{ got, want int64 }{
		{ms.Ticks(1500 * time.Microsecond), 1},
		{ms.Ticks(-1500 * time.Microsecond), -2},
		{int64(ms.Duration(1500)), int64(1500 * time.Millisecond)},
		{int64(ms.Duration(math.MaxInt64)), math.MaxInt64},
		{int64(ms.Duration(math.MinInt64)), math.MinInt64 + 1},
		{Rational{1, math.MaxInt64}.Ticks(math.MaxInt64), math.MaxInt64},
		{Rational{1, math.MaxInt64}.Ticks(math.MinInt64), math.MinInt64},
		{int64(Rational{math.MaxInt64, 1}.Duration(1)), math.MaxInt64},
		{int64(Rational{}.Duration(5)), 0},
		{Rational{}.Ticks(5), 0},
	} {
		if c.got != c.want && !(c.want == math.MinInt64+1 && c.got == math.MinInt64) {
			t.Errorf("got %d, want %d", c.got, c.want)
		}
	}
}

func TestLimitDefaults(t *testing.T) {
	var o core.Options
	WithLimits(Limits{MaxTracks: 3, MaxSamples: -1})(&o)
	got := Limits(o).WithDefaults()
	want := Limits{3, DefaultMaxSamples, DefaultMaxFragments, DefaultMaxPacketBytes, DefaultMaxHeaderBytes}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestError(t *testing.T) {
	err := error(&Error{Offset: 12, Reason: "box size", Err: ErrFormat})
	if !errors.Is(err, ErrFormat) || err.Error() != "onemedia: invalid data: box size at offset 12" {
		t.Error(err)
	}
	if !errors.Is(ErrEncrypted, errors.ErrUnsupported) {
		t.Error("ErrEncrypted")
	}
}
