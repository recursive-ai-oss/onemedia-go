package onemedia

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"testing"
	"time"
)

type rec struct {
	track    byte
	key      bool
	pts, dur int
	data     string
}

// fakeFile has a video track 1 and an audio track 7.
func fakeFile(recs ...rec) []byte {
	b := []byte{'F', 'A', 'K', 'E', 2, 1, byte(KindVideo), 7, byte(KindAudio)}
	for _, r := range recs {
		key := byte(0)
		if r.key {
			key = 1
		}
		b = append(b, r.track, key)
		b = binary.BigEndian.AppendUint32(b, uint32(int32(r.pts)))
		b = binary.BigEndian.AppendUint32(b, uint32(r.dur))
		b = binary.BigEndian.AppendUint32(b, uint32(len(r.data)))
		b = append(b, r.data...)
	}
	return b
}

var sample = fakeFile(
	rec{7, true, -20, 20, "a0"},
	rec{1, true, 0, 40, "v0"},
	rec{7, true, 0, 20, "a1"},
	rec{1, false, 40, 40, "v1"},
	rec{7, true, 20, 20, "a2"},
	rec{1, true, 80, 40, "v2"},
	rec{7, true, 80, 20, "a3"},
	rec{1, false, 120, 40, "v3"},
	rec{7, true, 100, 20, "a4"},
)

func open(t *testing.T, file []byte, opts ...Option) *Reader {
	t.Helper()
	r, err := Open(bytes.NewReader(file), int64(len(file)), opts...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// drain reads to the first error and lists the packets, "*" marking Discard.
func drain(r *Reader) (got []string, err error) {
	var p Packet
	for {
		if err := r.ReadPacket(&p); err != nil {
			return got, err
		}
		s := string(p.Data)
		if p.Discard {
			s += "*"
		}
		got = append(got, s)
	}
}

func want(t *testing.T, r *Reader, end error, packets ...string) {
	t.Helper()
	got, err := drain(r)
	if !slices.Equal(got, packets) || !errors.Is(err, end) {
		t.Errorf("got %v, %v; want %v, %v", got, err, packets, end)
	}
}

func TestOpenUnknown(t *testing.T) {
	for _, s := range []string{"", "F", "not a media file", string(make([]byte, 10000))} {
		_, err := Open(bytes.NewReader([]byte(s)), int64(len(s)))
		if err != ErrUnknownContainer || !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("%.20q: %v", s, err)
		}
	}
}

type readerFunc func([]byte, int64) (int, error)

func (f readerFunc) ReadAt(p []byte, off int64) (int, error) { return f(p, off) }

func TestOpenErrors(t *testing.T) {
	if _, err := Open(nil, 0); err == nil {
		t.Error("nil reader accepted")
	}
	if _, err := Open(bytes.NewReader(nil), -1); err == nil {
		t.Error("negative size accepted")
	}
	broken := errors.New("disk on fire")
	if _, err := Open(readerFunc(func([]byte, int64) (int, error) { return 0, broken }), 100); !errors.Is(err, broken) {
		t.Errorf("read error: %v", err)
	}
	// A size larger than the content still opens.
	if _, err := Open(bytes.NewReader(sample), int64(len(sample))+100); err != nil {
		t.Errorf("overstated size: %v", err)
	}
	_, err := Open(bytes.NewReader(sample), int64(len(sample)), WithLimits(Limits{MaxTracks: 1}))
	var e *Error
	if !errors.Is(err, ErrLimit) || !errors.As(err, &e) || e.Offset != 4 {
		t.Errorf("track limit: %v", err)
	}
}

func TestReadPacket(t *testing.T) {
	r := open(t, sample)
	if tr := r.Tracks(); len(tr) != 2 || tr[0].ID != 1 || tr[1].Kind != KindAudio {
		t.Fatalf("tracks: %+v", tr)
	}
	p := Packet{Data: make([]byte, 0, 64), SkipEnd: 9, Discard: true}
	buf := &p.Data[:1][0]
	if err := r.ReadPacket(&p); err != nil {
		t.Fatal(err)
	}
	if p.Track != 7 || p.PTS != -20 || p.SkipStart != 20 || p.SkipEnd != 0 || p.Discard || &p.Data[0] != buf {
		t.Errorf("first packet: %+v", p)
	}
	if string(sample[p.Offset:p.Offset+2]) != "a0" {
		t.Errorf("offset %d", p.Offset)
	}
	want(t, r, io.EOF, "v0", "a1", "v1", "a2", "v2", "a3", "v3", "a4")
	want(t, r, io.EOF)
}

func TestSelect(t *testing.T) {
	r := open(t, sample)
	r.Select(1, 99)
	want(t, r, io.EOF, "v0", "v1", "v2", "v3")
	r.Select()
	if err := r.Seek(-time.Second); err != nil {
		t.Fatal(err)
	}
	want(t, r, io.EOF, "a0", "v0", "a1", "v1", "a2", "v2", "a3", "v3", "a4")
	r.Select(99)
	if err := r.Seek(0); err != nil {
		t.Fatal(err)
	}
	want(t, r, io.EOF)
}

func TestSeek(t *testing.T) {
	r := open(t, sample)
	for _, c := range []struct {
		at      time.Duration
		packets []string
	}{
		// Zero is the presentation start: the priming packet is left out.
		{0, []string{"v0", "a1", "v1", "a2", "v2", "a3", "v3", "a4"}},
		{-time.Nanosecond, []string{"a0", "v0", "a1", "v1", "a2", "v2", "a3", "v3", "a4"}},
		// The video keyframe is at 0, the audio packet at 20.
		{30 * time.Millisecond, []string{"v0", "a1*", "v1", "a2", "v2", "a3", "v3", "a4"}},
		// v2 is still on screen at 110; v3 is not reached yet.
		{110 * time.Millisecond, []string{"v2", "a3*", "v3", "a4"}},
		// A frame that ends at the target is discarded.
		{40 * time.Millisecond, []string{"v0*", "a1*", "v1", "a2*", "v2", "a3", "v3", "a4"}},
		{time.Hour, []string{"v2*", "a3*", "v3*", "a4*"}},
	} {
		if err := r.Seek(c.at); err != nil {
			t.Fatal(err)
		}
		if got, err := drain(r); !slices.Equal(got, c.packets) || err != io.EOF {
			t.Errorf("Seek(%v): %v, %v; want %v", c.at, got, err, c.packets)
		}
	}
}

func TestTruncationAndDamage(t *testing.T) {
	for cut := 1; cut < fakeHeader+2; cut++ {
		r := open(t, sample[:len(sample)-cut])
		want(t, r, io.EOF, "a0", "v0", "a1", "v1", "a2", "v2", "a3", "v3")
	}

	damaged := fakeFile(rec{1, true, 0, 40, "v0"}, rec{3, true, 0, 40, "??"}, rec{1, true, 40, 40, "v1"})
	r := open(t, damaged)
	want(t, r, ErrFormat, "v0")
	want(t, r, ErrFormat) // again, without moving
	if err := r.Seek(0); err != nil {
		t.Fatal(err)
	}
	want(t, r, ErrFormat, "v0")

	r = open(t, sample, WithLimits(Limits{MaxPacketBytes: 1}))
	want(t, r, ErrLimit)
	want(t, r, ErrLimit)
}

func TestReadErrorCanBeRetried(t *testing.T) {
	broken, fail := errors.New("try again"), false
	f := readerFunc(func(p []byte, off int64) (int, error) {
		if fail {
			return 0, broken
		}
		return bytes.NewReader(sample).ReadAt(p, off)
	})
	r, err := Open(f, int64(len(sample)))
	if err != nil {
		t.Fatal(err)
	}
	fail = true
	// The headers may be buffered already; the packet data is not.
	want(t, r, broken)
	fail = false
	want(t, r, io.EOF, "a0", "v0", "a1", "v1", "a2", "v2", "a3", "v3", "a4")
}

func TestReadPacketDoesNotAllocate(t *testing.T) {
	var recs []rec
	for i := range 500 {
		recs = append(recs, rec{1, true, i, 1, fmt.Sprintf("%0*d", 100+i%50, i)})
	}
	r := open(t, fakeFile(recs...))
	var p Packet
	read := func() {
		if err := r.ReadPacket(&p); err != nil {
			t.Fatal(err)
		}
	}
	for range 100 {
		read()
	}
	if n := testing.AllocsPerRun(300, read); n != 0 {
		t.Errorf("%v allocations per packet", n)
	}
}
