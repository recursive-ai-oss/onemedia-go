package matroska_test

import (
	"bytes"
	"io"
	"slices"
	"testing"
	"time"

	"recursiveai.org/go/onemedia/container"
	"recursiveai.org/go/onemedia/matroska"
)

// tally counts the bytes read from a file.
type tally struct {
	r     *bytes.Reader
	bytes int
}

func (c *tally) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	c.bytes += n
	return n, err
}

func openTally(t *testing.T, data []byte) (*matroska.Reader, *tally) {
	t.Helper()
	c := &tally{r: bytes.NewReader(data)}
	r, err := matroska.Open(c, int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	return r, c
}

// A Seek that finds no keyframe looks further and further back. However the
// cues and the cluster times are laid out, what it reads must follow the size of
// the file, and it must end at the first packet.
func TestSeekReadsFollowFileSize(t *testing.T) {
	video := [][]byte{videoTrack(1, "V_VP8")}
	delta := cluster(0, simple(1, 0, 0, "x"))

	// Cues that name many times, all at one of two clusters ahead of a long one.
	var long [][]byte
	for range 30000 {
		long = append(long, simple(1, 0, 0, "x"))
	}
	var times, to []int
	for i := range 4000 {
		times, to = append(times, i), append(to, 1+i%2)
	}

	// No cues, and a long stretch that bisection cannot divide between a
	// cluster near the start and one far in the future.
	var blocks [][]byte
	for range 4000 {
		blocks = append(blocks, simple(1, 0, 0, "x"))
	}
	gap := [][]byte{delta, cluster(0, el(0xEC, make([]byte, 60000))), cluster(0, blocks...),
		cluster(1<<45, simple(1, 0, 0, "x"))}

	// Every cluster damaged, so each is left for the next.
	var damaged [][]byte
	for i := range 2000 {
		damaged = append(damaged, cluster(i, []byte{0}))
	}
	damaged = append(damaged, delta)

	for name, data := range map[string][]byte{
		"cues far back":        movie(video, [][]byte{delta, delta, delta, cluster(0, long...)}, times, to),
		"distant cluster time": movie(video, gap, nil, nil),
		"damaged clusters":     movie(video, damaged, nil, nil),
	} {
		t.Run(name, func(t *testing.T) {
			r, c := openTally(t, data)
			var first, p container.Packet
			if err := r.ReadPacket(&first); err != nil {
				t.Fatal(err)
			}
			c.bytes = 0
			if err := r.Seek(1 << 62); err != nil {
				t.Fatal(err)
			}
			if bound := 6*len(data) + 128<<10; c.bytes > bound {
				t.Errorf("Seek read %d bytes of a file of %d, want at most %d", c.bytes, len(data), bound)
			}
			if err := r.ReadPacket(&p); err != nil || p.Offset != first.Offset {
				t.Errorf("resumed at offset %d (%v), want %d", p.Offset, err, first.Offset)
			}
		})
	}
}

// The DiscardPadding of a laced block is shared out from its end. Each frame's
// share depends on the frames after it, which are looked at once per block and
// not once per frame.
func TestPaddingOfLacedBlockReadsOnce(t *testing.T) {
	// Opus frames of 20 ms, big enough that each lies outside the last read.
	frames := make([]string, 200)
	for i := range frames {
		frames[i] = "\xf8" + string(make([]byte, 999))
	}
	track := el(0xAE, uel(0xD7, 1), uel(0x83, 2), sel(0x86, "A_OPUS"), el(0xE1, fel(0xB5, 48000), uel(0x9F, 1)))
	// 50 ms of padding: the last two frames and half of the one before.
	group := el(0xA0, el(0xA1, blockData(1, 0, 0, 2, frames...)), iel(0x75A2, int64(50*time.Millisecond)))
	data := movie([][]byte{track}, [][]byte{cluster(0, group)}, nil, nil)
	r, c := openTally(t, data)
	c.bytes = 0
	var p container.Packet
	var ends []int
	for range frames {
		if err := r.ReadPacket(&p); err != nil {
			t.Fatal(err)
		}
		ends = append(ends, p.SkipEnd)
	}
	if bound := 4 * len(data); c.bytes > bound {
		t.Errorf("read %d bytes of a file of %d, want at most %d", c.bytes, len(data), bound)
	}
	for i, got := range ends {
		want := 0
		switch len(ends) - 1 - i {
		case 0, 1:
			want = 960
		case 2:
			want = 480
		}
		if got != want {
			t.Errorf("frame %d: SkipEnd %d, want %d", i, got, want)
		}
	}
}

// Laced frames of a fixed size that share no bytes are not packets: there would
// be 256 of them for a block of a few bytes. Other empty frames stay.
func TestEmptyFixedLacing(t *testing.T) {
	none := el(0xA3, blockData(1, 0, keyFlag, 4, make([]string, 256)...))
	blocks := [][]byte{}
	for range 100 {
		blocks = append(blocks, none)
	}
	blocks = append(blocks,
		el(0xA3, blockData(1, 0, keyFlag, 4, "ab", "cd")),
		el(0xA0, el(0xA1, blockData(1, 0, 0, 4, make([]string, 256)...))),
		el(0xA3, blockData(1, 0, keyFlag, 2, "", "x")),
		el(0xA3, blockData(1, 0, keyFlag, 6, "y", "", "")),
		simple(1, 0, keyFlag, ""),
		el(0xA3, blockData(1, 0, keyFlag, 4, "")))
	r, _ := openTally(t, movie([][]byte{audioTrack(1)}, [][]byte{cluster(0, blocks...)}, nil, nil))
	var got []string
	var p container.Packet
	for {
		err := r.ReadPacket(&p)
		if err == io.EOF {
			break
		}
		if err != nil || len(got) > 100 {
			t.Fatal(len(got), err)
		}
		got = append(got, string(p.Data))
	}
	if want := []string{"ab", "cd", "", "x", "y", "", "", "", ""}; !slices.Equal(got, want) {
		t.Errorf("packets %q, want %q", got, want)
	}
}

// When each step back through the index has to scan all that follows, the Seek
// soon reads from the first cluster instead: about two passes in all.
func TestSeekScanCountsAgainstBudget(t *testing.T) {
	// A video track without a block, so that no resume point is ever enough,
	// and cues that name clusters ahead of the long one.
	tracks := [][]byte{videoTrack(1, "V_VP8"), audioTrack(2)}
	var clusters, long [][]byte
	var times, to []int
	for i := range 64 {
		clusters = append(clusters, cluster(0))
		times, to = append(times, i), append(to, i)
	}
	for range 500 {
		long = append(long, simple(2, 0, keyFlag, string(make([]byte, 1000))))
	}
	data := movie(tracks, append(clusters, cluster(100, long...)), times, to)
	r, c := openTally(t, data)
	c.bytes = 0
	if err := r.Seek(time.Hour); err != nil {
		t.Fatal(err)
	}
	if bound := len(data)*5/2 + 128<<10; c.bytes > bound {
		t.Errorf("Seek read %d bytes of a file of %d, want at most %d", c.bytes, len(data), bound)
	}
	var p container.Packet
	if err := r.ReadPacket(&p); err != nil || p.Track != 2 || p.PTS != 100 {
		t.Errorf("resumed at track %d, time %d: %v", p.Track, p.PTS, err)
	}
}
