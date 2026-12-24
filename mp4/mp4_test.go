package mp4_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"recursiveai.org/go/onemedia/container"
	"recursiveai.org/go/onemedia/mp4"
)

func open(t testing.TB, file []byte, opts ...container.Option) *mp4.Reader {
	t.Helper()
	r, err := mp4.Open(bytes.NewReader(file), int64(len(file)), opts...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// drain lists packets as data[*][-start][+end].
func drain(r *mp4.Reader) (got []string, err error) {
	var p container.Packet
	for {
		if err := r.ReadPacket(&p); err != nil {
			return got, err
		}
		s := string(p.Data)
		if p.Discard {
			s += "*"
		}
		if p.SkipStart > 0 {
			s += fmt.Sprint("-", p.SkipStart)
		}
		if p.SkipEnd > 0 {
			s += fmt.Sprint("+", p.SkipEnd)
		}
		got = append(got, s)
	}
}

func want(t *testing.T, r *mp4.Reader, packets string) {
	t.Helper()
	got, err := drain(r)
	if err != io.EOF || strings.Join(got, " ") != packets {
		t.Errorf("got %q, %v; want %q", strings.Join(got, " "), err, packets)
	}
}

func names(prefix string, n int) (s []string) {
	for i := range n {
		s = append(s, fmt.Sprint(prefix, i))
	}
	return
}

// Eight video frames of 40 ms, keyframes at 0 and 160 ms; audio in packets of
// 1024 frames at 8000 Hz (128 ms), one of priming.
func av() []byte {
	return movie(
		trackSpec{id: 1, video: true, timescale: 1000, delta: 40, samples: names("v", 8), sync: []int{1, 5}, perChunk: 2},
		trackSpec{id: 2, timescale: 8000, delta: 1024, samples: names("a", 6), perChunk: 1, edits: [][2]int{{600, 1024}}},
	)
}

func seek(t *testing.T, r *mp4.Reader, at time.Duration) {
	t.Helper()
	if err := r.Seek(at); err != nil {
		t.Fatal(err)
	}
}

func TestReadAndSeek(t *testing.T) {
	r := open(t, av())
	if d, ok := r.Duration(); !ok || d != 600*time.Millisecond {
		t.Error("duration", d, ok)
	}
	// The edit ends 4800 frames after the priming: a5 starts at media 5120 and
	// keeps 704.
	const all = "v0 v1 a0-1024 v2 v3 a1 v4 v5 a2 v6 v7 a3 a4 a5+320"
	want(t, r, all)
	seek(t, r, -1)
	want(t, r, all)
	r.Select(1)
	seek(t, r, 210*time.Millisecond)
	want(t, r, "v4* v5 v6 v7")
	r.Select(2)
	seek(t, r, 210*time.Millisecond)
	want(t, r, "a2 a3 a4 a5+320")
	seek(t, r, 256*time.Millisecond)
	want(t, r, "a3 a4 a5+320")
	seek(t, r, time.Hour)
	want(t, r, "a5*+320")
}

// The pictures are shown two frames after they are decoded, and the edit list
// takes that back: the track lasts as long as its pictures.
func TestReorderedDuration(t *testing.T) {
	r := open(t, movie(trackSpec{id: 1, video: true, timescale: 1000, delta: 40, samples: names("v", 4), perChunk: 1,
		compositions: []int{80, 160, 40, 40}, edits: [][2]int{{160, 80}}}))
	if d := r.Tracks()[0].Duration; d != 160 {
		t.Error(d)
	}
	want(t, r, "v0 v1 v2 v3")
}

func TestPreroll(t *testing.T) {
	r := open(t, av())
	r.Select(2)
	for _, c := range []struct {
		packets, frames int
		at              time.Duration
		want            string
	}{
		{1, 0, 270 * time.Millisecond, "a2* a3 a4 a5+320"},
		{2, 0, 270 * time.Millisecond, "a1* a2* a3 a4 a5+320"},
		{0, 112, 270 * time.Millisecond, "a3 a4 a5+320"}, // a3 starts 14 ms before, exactly enough
		{0, 113, 270 * time.Millisecond, "a2* a3 a4 a5+320"},
		{0, 1200, 270 * time.Millisecond, "a1* a2* a3 a4 a5+320"},
		{1, 1200, 270 * time.Millisecond, "a1* a2* a3 a4 a5+320"},
		{3, 10, 270 * time.Millisecond, "a0*-1024 a1* a2* a3 a4 a5+320"},
		{100, 1 << 40, 270 * time.Millisecond, "a0*-1024 a1* a2* a3 a4 a5+320"},
		{1, 0, 0, "a0*-1024 a1 a2 a3 a4 a5+320"},
		{-5, -5, 0, "a1 a2 a3 a4 a5+320"},
	} {
		r.SetPreroll(2, c.packets, c.frames)
		r.SetPreroll(1, 9, 9) // video: ignored
		r.SetPreroll(77, 9, 9)
		seek(t, r, c.at)
		if got, _ := drain(r); strings.Join(got, " ") != c.want {
			t.Errorf("%d packets, %d frames, %v: %q, want %q", c.packets, c.frames, c.at, strings.Join(got, " "), c.want)
		}
	}
	// With pictures: theirs start at their keyframe and are marked from t.
	r.Select()
	r.SetPreroll(2, 1, 0)
	seek(t, r, 270*time.Millisecond)
	want(t, r, "v4* v5* a2* v6 v7 a3 a4 a5+320")
}

// The iTunSMPB tag counts frames of the AAC core and leaves out the SBR
// decoder's delay of 481 of them.
func TestGaplessSBR(t *testing.T) {
	// Backward compatible signalling of SBR and parametric stereo over a mono
	// core at 22050 Hz, and the same core with nothing declared.
	sbr := []byte{0x13, 0x88, 0x56, 0xe5, 0xa5, 0x48, 0x80}
	plain := []byte{0x13, 0x88}
	// Six access units are 6144 core frames; 2112 of them are priming.
	tag := func(padding, length int) string {
		return fmt.Sprintf(" 00000000 00000840 %08X %016X 00000000", padding, length)
	}
	for name, c := range map[string]struct {
		asc       []byte
		tag       string
		rate      int
		duration  int64
		packets   string
		after40ms string
	}{
		"SBR": {sbr, tag(2032, 2000), 44100, 2000,
			"a0-2048 a1-2048 a2-1090 a3 a4+1054 a5-2048",
			"a2*-1090 a3 a4+1054 a5-2048"},
		"SBR, padding under 481": {sbr, tag(100, 3932), 44100, 3551,
			"a0-2048 a1-2048 a2-1090 a3 a4 a5",
			"a2*-1090 a3 a4 a5"},
		"plain": {plain, tag(2032, 2000), 22050, 2000,
			"a0-1024 a1-1024 a2-64 a3 a4+1008 a5-1024",
			"a1*-1024 a2-64 a3 a4+1008 a5-1024"},
	} {
		r := open(t, movie(trackSpec{id: 1, timescale: 22050, delta: 1024, samples: names("a", 6), perChunk: 1,
			asc: c.asc, smpb: c.tag}))
		tr := r.Tracks()[0]
		if tr.Audio.SampleRate != c.rate || tr.Duration != c.duration {
			t.Error(name, "rate and duration", tr.Audio.SampleRate, tr.Duration)
		}
		want(t, r, c.packets)
		// The packet holding 40 ms, and the marks on the one before it, follow
		// the new start.
		r.SetPreroll(1, 1, 0)
		seek(t, r, 40*time.Millisecond)
		want(t, r, c.after40ms)
	}
}

func TestFragments(t *testing.T) {
	file := fragmented(trackSpec{id: 1, video: true, timescale: 1000, delta: 40},
		[]string{"f0", "f1"}, []string{"f2", "f3"}, []string{"f4", "f5"})
	r := open(t, file)
	want(t, r, "f0 f1 f2 f3 f4 f5")
	for at, packets := range map[time.Duration]string{
		-1:                     "f0 f1 f2 f3 f4 f5",
		50 * time.Millisecond:  "f0* f1 f2 f3 f4 f5",
		130 * time.Millisecond: "f2* f3 f4 f5",
		200 * time.Millisecond: "f4* f5",
	} {
		seek(t, r, at)
		if got, _ := drain(r); strings.Join(got, " ") != packets {
			t.Errorf("Seek(%v): %v, want %s", at, got, packets)
		}
	}
	// Every truncation plays what is whole.
	for n := range file {
		r, err := mp4.Open(bytes.NewReader(file[:n]), int64(n))
		if err != nil {
			continue
		}
		if got, err := drain(r); err != io.EOF || !slices.Equal(got, names("f", 6)[:len(got)]) {
			t.Fatal(n, got, err)
		}
	}
}

func TestLimits(t *testing.T) {
	file := av()
	for name, l := range map[string]container.Limits{
		"tracks":  {MaxTracks: 1},
		"headers": {MaxHeaderBytes: 100},
	} {
		if _, err := mp4.Open(bytes.NewReader(file), int64(len(file)), container.WithLimits(l)); !errors.Is(err, container.ErrLimit) {
			t.Error(name, err)
		}
	}
	for name, l := range map[string]container.Limits{"packet": {MaxPacketBytes: 1}, "samples": {MaxSamples: 3}} {
		if _, err := drain(open(t, file, container.WithLimits(l))); !errors.Is(err, container.ErrLimit) {
			t.Error(name, err)
		}
	}
	frag := fragmented(trackSpec{id: 1, timescale: 1000, delta: 40}, []string{"a"}, []string{"b"})
	if _, err := drain(open(t, frag, container.WithLimits(container.Limits{MaxFragments: 1}))); !errors.Is(err, container.ErrLimit) {
		t.Error("fragments", err)
	}
}

// A table that names the same bytes over and over ends in an error, not in work
// without end.
func TestSharedSampleData(t *testing.T) {
	s := trackSpec{id: 1, timescale: 1000, delta: 1, samples: names("x", 100), perChunk: 1}
	file := movie(s)
	// Point every chunk at the first one.
	at := bytes.Index(file, []byte("stco")) + 12
	for i := 1; i < 100; i++ {
		copy(file[at+4*i:at+4*i+4], file[at:])
	}
	if got, err := drain(open(t, file)); err != io.EOF && !errors.Is(err, container.ErrFormat) || len(got) > len(file) {
		t.Error(len(got), err)
	}
}

// An overstated size costs no memory in proportion to what the boxes claim.
func TestOverstatedSize(t *testing.T) {
	file := cat(ftyp, u32(96<<20), []byte("moov"), make([]byte, 24))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := mp4.Open(bytes.NewReader(file), 1<<40)
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; !errors.Is(err, container.ErrFormat) || n > 4<<20 {
		t.Error(n, err)
	}
}

// Seeking walks the tables without reading the samples, so it has to find out
// how long the file really is.
func TestSeekOverstatedSize(t *testing.T) {
	file := movie(trackSpec{id: 1, timescale: 1000, delta: 1, samples: names("x", 1), perChunk: 1})
	// Far more samples than the file holds, all in one chunk.
	at := bytes.Index(file, []byte("stsz")) + 8
	copy(file[at:], u32(16, 50_000_000))
	copy(file[bytes.Index(file, []byte("stsc"))+16:], u32(50_000_000))
	r, err := mp4.Open(bytes.NewReader(file), 1<<40)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	seek(t, r, time.Hour)
	for range r.Samples(1) {
	}
	if d := time.Since(start); d > time.Second {
		t.Error(d)
	}
}

// Two readers with their own selections share one io.ReaderAt.
func TestParallelReaders(t *testing.T) {
	file := bytes.NewReader(av())
	var wg sync.WaitGroup
	for id, packets := range map[int]int{1: 8, 2: 6} {
		r, err := mp4.Open(file, file.Size())
		if err != nil {
			t.Fatal(err)
		}
		r.Select(id)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				if err := r.Seek(-1); err != nil {
					t.Error(err)
				}
				if got, err := drain(r); err != io.EOF || len(got) != packets {
					t.Error(id, got, err)
				}
			}
		}()
	}
	wg.Wait()
}

func TestReadPacketDoesNotAllocate(t *testing.T) {
	video := trackSpec{id: 1, video: true, timescale: 1000, delta: 40, samples: names("v", 900), perChunk: 3}
	audio := trackSpec{id: 2, timescale: 8000, delta: 1024, samples: names("a", 900), perChunk: 2}
	groups := slices.Repeat([][]string{names("g", 20)}, 50)
	for name, file := range map[string][]byte{
		"tables":    movie(video, audio),
		"fragments": fragmented(video, groups...),
	} {
		r := open(t, file)
		var p container.Packet
		read := func() {
			if err := r.ReadPacket(&p); err != nil {
				t.Fatal(err)
			}
		}
		for range 200 {
			read()
		}
		if n := testing.AllocsPerRun(500, read); n != 0 {
			t.Errorf("%s: %v allocations per packet", name, n)
		}
	}
}

func FuzzOpen(f *testing.F) {
	f.Add(av())
	f.Add(fragmented(trackSpec{id: 1, video: true, timescale: 1000, delta: 40}, []string{"f0", "f1"}, []string{"f2"}))
	f.Fuzz(func(t *testing.T, file []byte) {
		r, err := mp4.Open(bytes.NewReader(file), int64(len(file)), container.WithLimits(container.Limits{MaxSamples: 1 << 16}))
		if err != nil {
			check(t, err)
			return
		}
		var p container.Packet
		read := func() {
			total := 0
			for n := 0; ; n++ {
				if err := r.ReadPacket(&p); err != nil {
					if err != io.EOF {
						check(t, err)
					}
					return
				}
				if total += len(p.Data); total > len(file)+1<<16 || n > len(file)+1<<16 || p.SkipStart < 0 || p.SkipEnd < 0 {
					t.Fatal("more packets than the file holds", n, total, p.SkipStart, p.SkipEnd)
				}
			}
		}
		read()
		for _, tr := range r.Tracks() {
			r.SetPreroll(tr.ID, 2, 2000)
			r.Edits(tr.ID)
			for range r.Samples(tr.ID) {
			}
		}
		r.Duration()
		for _, at := range []time.Duration{0, 100 * time.Millisecond, time.Hour} {
			if err := r.Seek(at); err != nil {
				check(t, err)
				continue
			}
			read()
		}
	})
}

func check(t *testing.T, err error) {
	if !errors.Is(err, container.ErrFormat) && !errors.Is(err, container.ErrLimit) && !errors.Is(err, errors.ErrUnsupported) {
		t.Fatal(err)
	}
}

// counting adds up the bytes read from a file.
type counting struct {
	r     io.ReaderAt
	bytes int
}

func (c *counting) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	c.bytes += n
	return n, err
}

// The samples read are held against the size of the file. ReadPacket checks
// that size itself, so an overstated one does not raise the bound.
func TestReadPacketOverstatedSize(t *testing.T) {
	file := movie(trackSpec{id: 1, timescale: 1000, delta: 1, samples: names("", 200), perChunk: 1})
	// Every sample 1000 bytes, and every chunk where the first one is.
	copy(file[bytes.Index(file, []byte("stsz"))+8:], u32(1000))
	at := bytes.Index(file, []byte("stco")) + 12
	for i := 1; i < 200; i++ {
		copy(file[at+4*i:at+4*i+4], file[at:])
	}
	r, err := mp4.Open(bytes.NewReader(file), 1<<40)
	if err != nil {
		t.Fatal(err)
	}
	got, err := drain(r)
	if bound := (len(file) + 64<<10) / 1000; !errors.Is(err, container.ErrFormat) || len(got) > bound {
		t.Errorf("%d packets, %v; want at most %d and ErrFormat", len(got), err, bound)
	}
}

// Small samples far apart, placed as if each read went on from the last, are
// read for little more than they hold.
func TestScatteredSamplesReadLittle(t *testing.T) {
	const n, room = 2000, 1 << 20
	file := movie(trackSpec{id: 1, timescale: 1000, delta: 1, samples: names("", n), perChunk: 1})
	copy(file[bytes.Index(file, []byte("stsz"))+8:], u32(1))
	// Each offset is twice the last read further on, then from the start again.
	var offsets []int
	for at, ahead := len(file)+8, 512; at+2*ahead+32<<10 < len(file)+room; ahead = min(2*ahead, 32<<10) {
		offsets = append(offsets, at)
		at += 2 * ahead
	}
	at := bytes.Index(file, []byte("stco")) + 12
	for i := range n {
		copy(file[at+4*i:], u32(offsets[i%len(offsets)]))
	}
	file = cat(file, box("free", make([]byte, room)))
	c := &counting{r: bytes.NewReader(file)}
	r, err := mp4.Open(c, int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	c.bytes = 0
	got, err := drain(r)
	if len(got) != n || err != io.EOF {
		t.Fatal(len(got), err)
	}
	if bound := 16*n + 128<<10; c.bytes > bound {
		t.Errorf("read %d bytes for %d samples of one byte, want at most %d", c.bytes, n, bound)
	}
}
