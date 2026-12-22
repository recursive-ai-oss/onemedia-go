package source

import (
	"io"

	"recursiveai.org/go/onemedia/internal/core"
)

// Window is a fixed buffer over a Source, for reading headers and table
// entries a few bytes at a time without a read call or an allocation for each.
type Window struct {
	src Source
	buf []byte
	off int64 // file offset of buf[0]
	n   int   // valid bytes in buf
}

// NewWindow returns a Window holding up to size bytes of s.
func NewWindow(s Source, size int) *Window {
	return &Window{src: s, buf: make([]byte, size)}
}

// Bytes returns the n bytes at off. The result is valid until the next call
// and must not be modified. n may not exceed the window's size (core.ErrLimit).
func (w *Window) Bytes(off int64, n int) ([]byte, error) {
	if n > len(w.buf) {
		return nil, core.ErrLimit
	}
	if err := w.src.Check(off, int64(n)); err != nil {
		return nil, err
	}
	if off < w.off || off-w.off > int64(w.n-n) {
		m, err := w.src.ReadAt(w.buf, off)
		w.off, w.n = off, m
		// Running short beyond the bytes asked for is no failure.
		if m < n {
			if err == nil {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
	}
	i := int(off - w.off)
	return w.buf[i : i+n : i+n], nil
}
