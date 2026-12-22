package source

import (
	"bytes"
	"errors"
	"io"
	"math"
	"runtime"
	"testing"

	"recursiveai.org/go/onemedia/internal/core"
)

func allocated(f func()) uint64 {
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

func data(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i * 7)
	}
	return b
}

func TestAppendBeyondTheFileDoesNotAllocate(t *testing.T) {
	s, _ := New(bytes.NewReader(data(10)), 10)
	n := allocated(func() {
		_, err := s.Append(nil, 0, 1<<40, math.MaxInt64)
		if err != io.ErrUnexpectedEOF {
			t.Error(err)
		}
	})
	if n > 1<<16 {
		t.Errorf("allocated %d bytes", n)
	}
}

// The stated size may itself be wrong: memory still follows what is read.
func TestAppendOverstatedSize(t *testing.T) {
	s, _ := New(bytes.NewReader(data(10)), 1<<50)
	n := allocated(func() {
		dst, err := s.Append([]byte("x"), 0, 1<<40, math.MaxInt64)
		if err != io.ErrUnexpectedEOF || string(dst) != "x" {
			t.Error(len(dst), err)
		}
	})
	if n > 4<<20 {
		t.Errorf("allocated %d bytes", n)
	}
}

func TestAppend(t *testing.T) {
	file := data(3*chunk + 5)
	s, _ := New(bytes.NewReader(file), int64(len(file)))
	got, err := s.Append([]byte("ab"), 1, int64(len(file))-1, math.MaxInt64)
	if err != nil || !bytes.Equal(got[2:], file[1:]) || string(got[:2]) != "ab" {
		t.Fatal(len(got), err)
	}
	for _, c := range []struct {
		off, n, max int64
		err         error
	}{
		{0, 11, 10, core.ErrLimit},
		{-1, 1, 10, core.ErrFormat},
		{1, -1, 10, core.ErrFormat},
		{math.MaxInt64, 1, 10, core.ErrFormat},
		{int64(len(file)), 1, 10, io.ErrUnexpectedEOF},
		{int64(len(file)), 0, 10, nil},
	} {
		if _, err := s.Append(nil, c.off, c.n, c.max); err != c.err {
			t.Errorf("Append(%d, %d): %v, want %v", c.off, c.n, err, c.err)
		}
	}
}

func TestWindow(t *testing.T) {
	file := data(100)
	s, _ := New(bytes.NewReader(file), 100)
	w := NewWindow(s, 16)
	for _, c := range []struct{ off, n int }{{0, 4}, {4, 16}, {19, 1}, {90, 10}, {95, 5}, {10, 0}, {100, 0}, {0, 16}} {
		b, err := w.Bytes(int64(c.off), c.n)
		if err != nil || !bytes.Equal(b, file[c.off:c.off+c.n]) {
			t.Errorf("Bytes(%d, %d): %v %v", c.off, c.n, b, err)
		}
	}
	if _, err := w.Bytes(0, 17); err != core.ErrLimit {
		t.Error(err)
	}
	if _, err := w.Bytes(95, 6); err != io.ErrUnexpectedEOF {
		t.Error(err)
	}
	if _, err := w.Bytes(-1, 1); err != core.ErrFormat {
		t.Error(err)
	}
	// An overstated size: what is there reads, what is not fails, twice.
	s, _ = New(bytes.NewReader(file), 200)
	w = NewWindow(s, 16)
	if b, err := w.Bytes(96, 4); err != nil || !bytes.Equal(b, file[96:]) {
		t.Error(b, err)
	}
	for range 2 {
		if _, err := w.Bytes(98, 4); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Error(err)
		}
	}
}

func TestConfirm(t *testing.T) {
	for _, c := range []struct{ real, stated int64 }{{0, 0}, {0, 100}, {10, 10}, {10, 11}, {1000, 1 << 50}, {1, math.MaxInt64}} {
		s, _ := New(bytes.NewReader(data(int(c.real))), c.stated)
		got, err := s.Confirm()
		if err != nil || got.Size() != c.real {
			t.Error(c, got.Size(), err)
		}
	}
}
