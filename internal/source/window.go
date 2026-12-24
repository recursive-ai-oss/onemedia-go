package source

import (
	"io"
	"math"

	"recursiveai.org/go/onemedia/internal/core"
)

// Window is a buffer over a Source, for reading headers and table entries a
// few bytes at a time without a read call or an allocation for each. With
// ReadAhead it also gathers the reads of a walk through the file into larger
// ones.
type Window struct {
	src   Source
	buf   []byte
	off   int64 // file offset of buf[0]
	n     int   // valid bytes in buf
	size  int   // of the smallest read, and the most Bytes gives
	most  int   // of the largest read ahead; 0 without ReadAhead
	ahead int   // of the last read, before the bytes asked for raised it

	share  int   // see Earn; 0 without it
	credit int64 // bytes that may still be read beyond those asked for
}

// NewWindow returns a Window that reads s size bytes at a time.
func NewWindow(s Source, size int) *Window {
	return &Window{src: s, buf: make([]byte, size), size: size, ahead: size}
}

// ReadAhead lets reads that follow on from one another double in size up to
// most bytes, which is all the memory the Window then takes. A read elsewhere
// starts small again, so jumping about the file costs no more than before.
func (w *Window) ReadAhead(most int) { w.most = max(most, w.size) }

// Earn makes reading ahead depend on its use: all reads together take no more
// beyond what was asked for than share times the bytes Append has handed out,
// and twice the largest read besides. Walking through the file earns far more
// than it spends, while reads that only look like a walk soon read just what
// they are asked for. Append then reads a range elsewhere exactly, however
// short.
func (w *Window) Earn(share int) {
	w.share, w.credit = share, 2*int64(w.most)
}

// Bytes returns the n bytes at off. The result is valid until the next call
// and must not be modified. n may not exceed the window's size (core.ErrLimit).
func (w *Window) Bytes(off int64, n int) ([]byte, error) {
	if n > w.size {
		return nil, core.ErrLimit
	}
	if err := w.src.Check(off, int64(n)); err != nil {
		return nil, err
	}
	if off < w.off || off-w.off > int64(w.n-n) {
		if err := w.fill(off, n, w.size); err != nil {
			return nil, err
		}
	}
	i := int(off - w.off)
	return w.buf[i : i+n : i+n], nil
}

// Peek returns the bytes at off, n of them unless the source ends first. With
// fewer it also says why, as ReadAt does, and what it returns is still good:
// the caller decides how many it needs. The same limits as for Bytes apply.
func (w *Window) Peek(off int64, n int) ([]byte, error) {
	if off < 0 {
		return nil, core.ErrFormat
	}
	if n > w.size {
		return nil, core.ErrLimit
	}
	want := int(min(int64(n), max(w.src.size-off, 0)))
	var err error
	if off < w.off || off-w.off > int64(w.n-want) {
		err = w.fill(off, want, w.size)
	}
	// After a failed fill the window starts at off with what arrived.
	i := int(off - w.off)
	b := w.buf[i:min(i+want, w.n)]
	if err == nil && want < n {
		err = io.ErrUnexpectedEOF
	}
	return b, err
}

// fill reads at off, at least n bytes, which the caller has checked lie within
// the source. With Earn, what it reads beyond the larger of n and least is
// paid for.
func (w *Window) fill(off int64, n, least int) error {
	// The next read of a walk begins in the last one or a short step past it.
	if d := off - w.off; w.most > 0 && d >= 0 && d-int64(w.n) <= int64(w.ahead) {
		w.ahead = min(2*w.ahead, w.most)
	} else {
		w.ahead = w.size
	}
	size := max(w.ahead, n)
	if w.share > 0 {
		least = max(least, n)
		extra := min(int64(max(size-least, 0)), w.credit)
		w.credit -= extra
		size = least + int(extra)
	}
	if size > len(w.buf) {
		w.buf = make([]byte, w.most)
	}
	m, err := w.src.ReadAt(w.buf[:size], off)
	w.off, w.n = off, m
	// Running short beyond the bytes asked for is no failure.
	if m < n {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return err
	}
	return nil
}

// Append is Source.Append through the window: what the window holds is copied
// from it, a short range is read ahead with what follows, and the rest of a
// long one is read straight into dst.
func (w *Window) Append(dst []byte, off, n, max int64) ([]byte, error) {
	if w.most == 0 {
		return w.src.Append(dst, off, n, max)
	}
	if err := w.src.Check(off, n); err != nil {
		return dst, err
	}
	if n > max || n > int64(math.MaxInt-len(dst)) {
		return dst, core.ErrLimit
	}
	w.credit += int64(w.share) * n
	if i := off - w.off; i >= 0 && i <= int64(w.n)-n {
		return append(dst, w.buf[i:i+n]...), nil
	}
	start := len(dst)
	if i := off - w.off; i >= 0 && i < int64(w.n) {
		dst = append(dst, w.buf[i:w.n]...)
		off, n = off+int64(w.n)-i, n-(int64(w.n)-i)
	}
	if n <= int64(w.most/4) {
		if err := w.fill(off, int(n), 0); err != nil {
			return dst[:start], err
		}
		return append(dst, w.buf[:n]...), nil
	}
	dst, err := w.src.Append(dst, off, n, n)
	if err != nil {
		return dst[:start], err
	}
	return dst, nil
}
