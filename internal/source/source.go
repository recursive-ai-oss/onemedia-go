// Package source reads an io.ReaderAt of known size within bounds. Memory it
// allocates follows the bytes it has actually read, never a size asked for.
//
// Its errors are:
//   - io.ErrUnexpectedEOF for a range that goes past the end of the data;
//   - core.ErrFormat for a negative offset or length, or a range whose end
//     overflows;
//   - core.ErrLimit for a length above the caller's maximum;
//   - otherwise the reader's own error.
//
// Callers add the file offset and their own context.
package source

import (
	"errors"
	"fmt"
	"io"
	"math"
	"slices"

	"recursiveai.org/go/onemedia/internal/core"
)

// Source is a bounded view of an io.ReaderAt. Copying it is cheap.
type Source struct {
	r    io.ReaderAt
	size int64
}

// New returns a Source over the first size bytes of r.
func New(r io.ReaderAt, size int64) (Source, error) {
	if r == nil {
		return Source{}, errors.New("onemedia: nil reader")
	}
	if size < 0 {
		return Source{}, fmt.Errorf("onemedia: negative size %d", size)
	}
	return Source{r, size}, nil
}

// Size returns the size given to New.
func (s Source) Size() int64 { return s.size }

// End returns off+n after checking that both are non-negative and that the sum
// does not overflow. It does not look at the size of any source.
func End(off, n int64) (int64, error) {
	if off < 0 || n < 0 || n > math.MaxInt64-off {
		return 0, core.ErrFormat
	}
	return off + n, nil
}

// Check reports whether the n bytes at off lie within the source.
func (s Source) Check(off, n int64) error {
	end, err := End(off, n)
	if err != nil {
		return err
	}
	if end > s.size {
		return io.ErrUnexpectedEOF
	}
	return nil
}

// ReadAt fills p from off and returns how much it read. Unlike io.ReaderAt it
// returns nil whenever p is filled, and io.ErrUnexpectedEOF when the source or
// the underlying reader ends first, having read what there was.
func (s Source) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, core.ErrFormat
	}
	want := int(min(int64(len(p)), max(s.size-off, 0)))
	n := 0
	if want > 0 {
		var err error
		n, err = s.r.ReadAt(p[:want], off)
		if n < want {
			if err == nil || errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return n, err
		}
	}
	if n < len(p) {
		return n, io.ErrUnexpectedEOF
	}
	return n, nil
}

// chunk is the most Append grows a buffer by before the bytes have arrived.
const chunk = 1 << 20

// Append appends the n bytes at off to dst, after checking n against max and
// the range against the source's size. It does not allocate when dst has room.
// Growth follows what has been read, so a source that ends short of its stated
// size costs little however large n is. On error dst is returned at its
// original length, though possibly in a new array.
func (s Source) Append(dst []byte, off, n, max int64) ([]byte, error) {
	if err := s.Check(off, n); err != nil {
		return dst, err
	}
	start := len(dst)
	if n > max || n > int64(math.MaxInt-start) {
		return dst, core.ErrLimit
	}
	for n > 0 {
		step := int(min(n, int64(cap(dst)-len(dst))))
		if step == 0 {
			step = int(min(n, chunk))
			dst = slices.Grow(dst, step)
		}
		l := len(dst)
		if _, err := s.ReadAt(dst[l:l+step], off); err != nil {
			return dst[:start], err
		}
		dst = dst[:l+step]
		off += int64(step)
		n -= int64(step)
	}
	return dst, nil
}

// Confirm returns s with its size cut to what the reader can deliver, for work
// that trusts the size without reading what it covers. An honest size costs one
// read of one byte; an overstated one at most 63 more.
func (s Source) Confirm() (Source, error) {
	if s.size == 0 {
		return s, nil
	}
	var b [1]byte
	readable := func(size int64) (bool, error) {
		_, err := s.ReadAt(b[:], size-1)
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return false, nil
		}
		return err == nil, err
	}
	if ok, err := readable(s.size); ok || err != nil {
		return s, err
	}
	lo, hi := int64(0), s.size-1 // lo is readable, nothing above hi is
	for lo < hi {
		mid := hi - (hi-lo)/2
		ok, err := readable(mid)
		if err != nil {
			return s, err
		}
		if ok {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	s.size = lo
	return s, nil
}
