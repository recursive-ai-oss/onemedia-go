package matroska_test

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onemedia"
	"recursiveai.org/go/onemedia/container"
	"recursiveai.org/go/onemedia/matroska"
)

func open(t testing.TB, file []byte, opts ...container.Option) *matroska.Reader {
	t.Helper()
	r, err := matroska.Open(bytes.NewReader(file), int64(len(file)), opts...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// drain lists packets as data@pts[*][-start][+end].
func drain(r *matroska.Reader) (got string, err error) {
	var p container.Packet
	var list []string
	for {
		if err := r.ReadPacket(&p); err != nil {
			return strings.Join(list, " "), err
		}
		s := fmt.Sprintf("%s@%d", p.Data, p.PTS)
		if p.Discard {
			s += "*"
		}
		if p.SkipStart > 0 {
			s += fmt.Sprint("-", p.SkipStart)
		}
		if p.SkipEnd > 0 {
			s += fmt.Sprint("+", p.SkipEnd)
		}
		list = append(list, s)
	}
}

func want(t *testing.T, r *matroska.Reader, packets string) {
	t.Helper()
	got, err := drain(r)
	if err != io.EOF || got != packets {
		t.Errorf("got %q, %v\nwant %q", got, err, packets)
	}
}

func oneCluster(track []byte, blocks ...[]byte) []byte {
	return movie([][]byte{track}, [][]byte{cluster(0, blocks...)}, nil, nil)
}

func TestLacing(t *testing.T) {
	long := strings.Repeat("x", 300)
	for _, c := range []struct {
		lacing byte
		frames []string
	}{{2, []string{long, "bb", "ccc"}}, {6, []string{"aaaa", long, "c"}}, {4, []string{"aa", "bb", "cc"}}} {
		r := open(t, oneCluster(audioTrack(1), el(0xA3, blockData(1, 0, keyFlag, c.lacing, c.frames...))))
		want(t, r, fmt.Sprintf("%s@0 %s@128 %s@256", c.frames[0], c.frames[1], c.frames[2]))
	}
}

func TestBlockGroupsDelayAndPadding(t *testing.T) {
	// A delay of 1024 frames: the first packet is priming. The second block
	// time, 128 ms, is exact; the last drops 24 frames.
	track := audioTrack(1, uel(0x56AA, 128e6))
	r := open(t, oneCluster(track,
		el(0xA0, el(0xA1, blockData(1, 0, 0, 0, "a"))),
		el(0xA0, el(0xA1, blockData(1, 128, 0, 0, "b"))),
		el(0xA0, el(0xA1, blockData(1, 256, 0, 0, "c")), iel(0x75A2, 3e6)),
		el(0xA0, el(0xA1, blockData(1, 384, 0, 2, "d", "e")), iel(0x75A2, 129e6)),
		el(0xA0, el(0xA1, blockData(1, 640, 0, 0, "f")), iel(0x75A2, -1e6))))
	want(t, r, "a@-128-1024 b@0 c@128+24 d@256+8 e@384+1024 f@512-8")

	// Video: no ReferenceBlock is a keyframe, BlockDuration is the duration.
	r = open(t, oneCluster(videoTrack(1, "V_VP8"),
		el(0xA0, el(0xA1, blockData(1, 0, 0, 0, "k")), uel(0x9B, 33)),
		el(0xA0, el(0xA1, blockData(1, 33, 0, 0, "p")), iel(0xFB, -33)),
		simple(1, 66, 0x08, "hidden")))
	var p container.Packet
	for i, w := range []struct {
		key, discard bool
		dur          int64
	}{{true, false, 33}, {false, false, 40}, {false, true, 40}} {
		if err := r.ReadPacket(&p); err != nil || p.Key != w.key || p.Discard != w.discard || p.Duration != w.dur {
			t.Errorf("packet %d: %+v, %v; want %+v", i, p, err, w)
		}
	}
}

func TestContentEncodings(t *testing.T) {
	encodings := func(list ...[]byte) []byte { return el(0x6D80, list...) }
	strip := func(order int, s string) []byte {
		return el(0x6240, uel(0x5031, uint64(order)), el(0x5034, uel(0x4254, 3), sel(0x4255, s)))
	}
	tracks := [][]byte{
		audioTrack(1, encodings(strip(0, "AB"), strip(1, "CD"))),
		audioTrack(2, encodings(el(0x6240, uel(0x5033, 1)))),
		audioTrack(3, encodings(el(0x6240, el(0x5034)))), // zlib
		audioTrack(4, encodings(strip(0, strings.Repeat("h", 65)))),
	}
	r := open(t, movie(tracks, [][]byte{cluster(0,
		simple(1, 0, 0, "x"), simple(2, 0, 0, "y"), simple(3, 0, 0, "z"), simple(4, 0, 0, "w"))}, nil, nil))
	want(t, r, "ABCDx@0")
	got := r.Tracks()
	if got[0].Err != nil || !errors.Is(got[1].Err, container.ErrEncrypted) {
		t.Errorf("errors %v, %v", got[0].Err, got[1].Err)
	}
	for _, tr := range got[2:] {
		if !errors.Is(tr.Err, errors.ErrUnsupported) || errors.Is(tr.Err, container.ErrEncrypted) {
			t.Errorf("track %d: %v", tr.ID, tr.Err)
		}
	}
}

func TestUnknownSizesAndDamage(t *testing.T) {
	c := func(ts int, data string) []byte {
		return openEl(0x1F43B675, uel(0xE7, uint64(ts)), simple(1, 0, keyFlag, data))
	}
	head := append(el(0x1549A966), el(0x1654AE6B, videoTrack(1, "V_VP8"))...)
	file := append(header("matroska"), openEl(0x18538067, head, c(0, "a"), c(40, "b"), el(0x1254C367), c(80, "c"))...)
	want(t, open(t, file), "a@0 b@40 c@80")
	// Another document after the Segment ends it.
	want(t, open(t, append(file, file...)), "a@0 b@40 c@80")

	// Junk inside a cluster is skipped up to the next one.
	file = movie([][]byte{videoTrack(1, "V_VP8")}, [][]byte{
		cluster(0, simple(1, 0, keyFlag, "a"), []byte{0, 0, 0, 0}, simple(1, 20, 0, "lost")),
		cluster(40, simple(1, 0, keyFlag, "b"), el(0xA3, []byte{0x81, 0, 0, 0x06, 9, 0xff})),
		cluster(80, simple(1, 0, keyFlag, "c")),
	}, nil, nil)
	want(t, open(t, file), "a@0 b@40 c@80")
}

func TestTruncated(t *testing.T) {
	file := oneCluster(audioTrack(1),
		simple(1, 0, keyFlag, "aaaa"), el(0xA3, blockData(1, 128, keyFlag, 4, "bbbb", "cccc")))
	want(t, open(t, file[:len(file)-1]), "aaaa@0 bbbb@128")
	want(t, open(t, file[:len(file)-5]), "aaaa@0")
	for n := range len(file) {
		r, err := matroska.Open(bytes.NewReader(file[:n]), int64(n))
		if err != nil {
			continue
		}
		if _, err := drain(r); err != io.EOF {
			t.Errorf("cut at %d: %v", n, err)
		}
	}
	// A source shorter than the size it is said to have.
	r, err := matroska.Open(bytes.NewReader(file[:len(file)-1]), 1<<40)
	if err != nil {
		t.Fatal(err)
	}
	want(t, r, "aaaa@0 bbbb@128")
	if err := r.Seek(time.Hour); err != nil {
		t.Fatal(err)
	}
}

// film has ten clusters of 200 ms: a video frame each 40 ms with a keyframe at
// the start of every second cluster, and audio packets of 128 ms.
func film(cueTimes, cueTo []int) []byte {
	var clusters [][]byte
	audio := 0
	for c := range 10 {
		var blocks [][]byte
		for f := range 5 {
			ms := c*200 + f*40
			flags := byte(0)
			if f == 0 && c%2 == 0 {
				flags = keyFlag
			}
			blocks = append(blocks, simple(1, ms-c*200, flags, fmt.Sprint("v", c*5+f)))
			for ; audio*128 <= ms; audio++ {
				blocks = append(blocks, simple(2, audio*128-c*200, keyFlag, fmt.Sprint("a", audio)))
			}
		}
		clusters = append(clusters, cluster(c*200, blocks...))
	}
	return movie([][]byte{videoTrack(1, "V_VP8"), audioTrack(2)}, clusters, cueTimes, cueTo)
}

// misplaced moves every CueClusterPosition three bytes into its cluster.
func misplaced(file []byte) []byte {
	position := append(idBytes(0xF1), size(8)...)
	for at := 0; ; {
		i := bytes.Index(file[at:], position)
		if i < 0 {
			return file
		}
		at += i + len(position) + 8
		file[at-1] += 3
	}
}

// firstOf returns, per track, the first packet that r reads, and the first not
// marked Discard.
func firstOf(t *testing.T, r *matroska.Reader) string {
	t.Helper()
	var p container.Packet
	first, shown := map[int]string{}, map[int]string{}
	for {
		if err := r.ReadPacket(&p); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if first[p.Track] == "" {
			first[p.Track] = string(p.Data)
		}
		if shown[p.Track] == "" && !p.Discard {
			shown[p.Track] = string(p.Data)
		}
	}
	return fmt.Sprintf("%s %s %s %s", first[1], shown[1], first[2], shown[2])
}

func TestSeek(t *testing.T) {
	good := []int{0, 400, 800, 1200, 1600}
	for name, file := range map[string][]byte{
		"cues":       film(good, []int{0, 2, 4, 6, 8}),
		"no cues":    film(nil, nil),
		"cues late":  film(good, []int{5, 7, 9, 9, 9}),
		"cues early": film(good, []int{0, 0, 0, 0, 0}),
		"one cue":    film([]int{1600}, []int{8}),
		"not a cue":  misplaced(film(good, []int{0, 2, 4, 6, 8})),
	} {
		t.Run(name, func(t *testing.T) {
			r := open(t, file)
			for _, c := range []struct {
				at   time.Duration
				want string
			}{
				// Keyframes at 0, 400, ...; the audio packet holding 1 s starts at 896 ms.
				{time.Second, "v20 v25 a7 a7"},
				{799 * time.Millisecond, "v10 v19 a6 a6"},
				{800 * time.Millisecond, "v20 v20 a6 a6"},
				{0, "v0 v0 a0 a0"},
				{time.Hour, "v40  a15 "},
				{-time.Second, "v0 v0 a0 a0"},
			} {
				if err := r.Seek(c.at); err != nil {
					t.Fatal(err)
				}
				if got := firstOf(t, r); got != c.want {
					t.Errorf("Seek(%v): %q, want %q", c.at, got, c.want)
				}
			}
			// Three packets before the one holding 1 s; then 4000 frames,
			// 500 ms, before 1 s.
			r.SetPreroll(2, 3, 0)
			r.Seek(time.Second)
			if got := firstOf(t, r); got != "v20 v25 a4 a7" {
				t.Errorf("packets of pre-roll: %q", got)
			}
			r.SetPreroll(2, 0, 4000)
			r.Seek(time.Second)
			if got := firstOf(t, r); got != "v20 v25 a3 a7" {
				t.Errorf("frames of pre-roll: %q", got)
			}
			r.SetPreroll(2, 100, 0)
			r.Seek(time.Second)
			if got := firstOf(t, r); got != "v20 v25 a0 a7" {
				t.Errorf("more pre-roll than there is: %q", got)
			}
			r.Select(2)
			r.SetPreroll(2, 0, 0)
			r.Seek(time.Second)
			if got := firstOf(t, r); got != "  a7 a7" {
				t.Errorf("audio alone: %q", got)
			}
		})
	}
}

func TestCues(t *testing.T) {
	r := open(t, film([]int{400, 0}, []int{2, 0}))
	cues, err := r.Cues()
	if err != nil || len(cues) != 2 || cues[0].Time != 0 || cues[1].Time != 400*time.Millisecond || cues[0].Offset >= cues[1].Offset {
		t.Errorf("cues %v, %v", cues, err)
	}
}

func TestVP9Config(t *testing.T) {
	// A key frame of profile 0, 320x240, studio range BT.709 (VP9 6.2).
	frame, _ := hex.DecodeString("824983424013f00ef000")
	r := open(t, oneCluster(videoTrack(1, "V_VP9"), el(0xA3, blockData(1, 0, keyFlag, 0, string(frame)))))
	got := r.Tracks()[0]
	// Level 2 holds 320x240 at 25 frames a second.
	if hex.EncodeToString(got.Config) != "0014820202010000" || got.CodecString != "vp09.00.20.08.01.02.02.01.00" || got.Video.BitDepth != 8 {
		t.Errorf("config %x, %s", got.Config, got.CodecString)
	}
	// CodecPrivate states all four features, so no frame is needed.
	private := el(0x63A2, []byte{1, 1, 2, 2, 1, 31, 3, 1, 10, 4, 1, 1})
	r = open(t, oneCluster(videoTrack(1, "V_VP9", private), simple(1, 0, keyFlag, "?")))
	if got := r.Tracks()[0]; got.CodecString != "vp09.02.31.10.01.02.02.02.00" {
		t.Errorf("from CodecPrivate: %x, %s", got.Config, got.CodecString)
	}
}

func TestDetection(t *testing.T) {
	file := film(nil, nil)
	r, err := onemedia.Open(bytes.NewReader(file), int64(len(file)))
	if err != nil || len(r.Tracks()) != 2 {
		t.Fatal(err)
	}
	if d, ok := r.Duration(); !ok || d != time.Second {
		t.Errorf("duration %v %v", d, ok)
	}
	if matroska.Sniff(header("something else")) {
		t.Error("sniffed another document type")
	}
}

func TestLimits(t *testing.T) {
	file := film(nil, nil)
	for name, l := range map[string]container.Limits{
		"tracks": {MaxTracks: 1}, "header": {MaxHeaderBytes: 8},
	} {
		if _, err := matroska.Open(bytes.NewReader(file), int64(len(file)), container.WithLimits(l)); !errors.Is(err, container.ErrLimit) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, l := range map[string]container.Limits{
		"samples": {MaxSamples: 3}, "clusters": {MaxFragments: 2}, "packet": {MaxPacketBytes: 1},
	} {
		r := open(t, file, container.WithLimits(l))
		if _, err := drain(r); !errors.Is(err, container.ErrLimit) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := drain(r); !errors.Is(err, container.ErrLimit) {
			t.Errorf("%s again: %v", name, err)
		}
		if err := r.Seek(time.Second); err != nil {
			t.Errorf("%s seek: %v", name, err)
		}
	}
}

// Declared sizes and positions far beyond the data cost nothing.
func TestDeclaredSizes(t *testing.T) {
	huge := []byte{0x01, 0x7f, 0xff, 0xff, 0xff, 0xff, 0xff, 0xfe}
	grow := func(id uint32, content []byte) []byte { return append(append(idBytes(id), huge...), content...) }
	tracks := el(0x1654AE6B, videoTrack(1, "V_VP8"))
	seek := func(id uint32, pos uint64) []byte {
		return el(0x4DBB, el(0x53AB, idBytes(id)), uel(0x53AC, pos))
	}
	for name, file := range map[string][]byte{
		"tracks": openEl(0x18538067, grow(0x1654AE6B, videoTrack(1, "V_VP8"))),
		"block":  openEl(0x18538067, tracks, openEl(0x1F43B675, uel(0xE7, 0), grow(0xA3, []byte{0x81, 0, 0, 0x80, 1}))),
		"cues":   openEl(0x18538067, el(0x114D9B74, seek(0x1C53BB6B, math63), seek(0x1654AE6B, math63), seek(0x114D9B74, 0)), tracks),
		"loop": openEl(0x18538067, el(0x114D9B74, seek(0x114D9B74, 0), seek(0x114D9B74, 0)), tracks,
			cluster(1<<62, el(0xA0, el(0xA1, blockData(1, -1, 0, 0, "x")), iel(0x75A2, -1<<63), uel(0x9B, 1<<63)))),
	} {
		file = append(header("webm"), file...)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if r, err := matroska.Open(bytes.NewReader(file), 1<<62); err == nil {
			// A block said to be larger than any packet may be is over the limit.
			if _, err := drain(r); err != io.EOF && !(name == "block" && errors.Is(err, container.ErrLimit)) {
				t.Errorf("%s: %v", name, err)
			}
			if err := r.Seek(time.Second); err != nil {
				t.Errorf("%s: %v", name, err)
			}
			drain(r)
		}
		runtime.ReadMemStats(&after)
		if n := after.TotalAlloc - before.TotalAlloc; n > 4<<20 {
			t.Errorf("%s: %d bytes allocated", name, n)
		}
	}
}

const math63 = 1<<63 - 1

func TestReadDoesNotAllocate(t *testing.T) {
	var blocks [][]byte
	for i := range 100 {
		blocks = append(blocks, el(0xA3, blockData(1, i*384, keyFlag, 6, "aaaa", "bbbbbb", "cc")))
	}
	file := oneCluster(audioTrack(1, uel(0x56AA, 128e6), el(0x6D80, el(0x6240, el(0x5034, uel(0x4254, 3), sel(0x4255, "h"))))), blocks...)
	r := open(t, file)
	var p container.Packet
	if err := r.ReadPacket(&p); err != nil {
		t.Fatal(err)
	}
	if n := testing.AllocsPerRun(200, func() {
		if err := r.ReadPacket(&p); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Errorf("%v allocations a packet", n)
	}
}

type failing struct {
	r    io.ReaderAt
	fail bool
}

func (f *failing) ReadAt(p []byte, off int64) (int, error) {
	if f.fail {
		return 0, errors.New("unplugged")
	}
	return f.r.ReadAt(p, off)
}

func TestReaderErrorCanBeRetried(t *testing.T) {
	file := oneCluster(audioTrack(1), simple(1, 0, keyFlag, strings.Repeat("a", 600)), simple(1, 128, keyFlag, strings.Repeat("b", 600)))
	f := &failing{r: bytes.NewReader(file)}
	r, err := matroska.Open(f, int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	var p container.Packet
	var got []byte
	for {
		f.fail = true
		if err := r.ReadPacket(&p); err == nil || errors.Is(err, container.ErrFormat) {
			t.Fatalf("got %v", err)
		}
		f.fail = false
		if err := r.ReadPacket(&p); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		got = append(got, p.Data[0])
	}
	if string(got) != "ab" {
		t.Errorf("read %q", got)
	}
}

// Tracks behind the clusters are found even when the seek head is wrong.
func TestLateTracks(t *testing.T) {
	bad := el(0x114D9B74, el(0x4DBB, el(0x53AB, idBytes(0x1654AE6B)), uel(0x53AC, math63)))
	file := append(header("webm"), el(0x18538067, bad, cluster(0, simple(1, 0, keyFlag, "a")),
		el(0x1654AE6B, videoTrack(1, "V_VP8")))...)
	want(t, open(t, file), "a@0")
}
