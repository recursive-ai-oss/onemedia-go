package matroska_test

import (
	"bytes"
	"io"
	"testing"
	"time"

	"recursiveai.org/go/onemedia/container"
	"recursiveai.org/go/onemedia/matroska"
)

func FuzzRead(f *testing.F) {
	f.Add(film(nil, nil), int64(0))
	f.Add(film([]int{0, 400, 800}, []int{0, 2, 4}), int64(time.Second))
	f.Add(film([]int{0, 400}, []int{9, 9}), int64(500*time.Millisecond))
	laced := oneCluster(audioTrack(1, uel(0x56AA, 128e6), el(0x6D80, el(0x6240, el(0x5034, uel(0x4254, 3), sel(0x4255, "h"))))),
		el(0xA3, blockData(1, 0, keyFlag, 2, "aaaa", "bb", "c")),
		el(0xA0, el(0xA1, blockData(1, 384, 0, 6, "aaaa", "bb", "c")), iel(0x75A2, 3e8), uel(0x9B, 384)),
		el(0xA3, blockData(1, 768, keyFlag, 4, "aa", "bb")))
	f.Add(laced, int64(200*time.Millisecond))
	head := el(0x1654AE6B, videoTrack(1, "V_VP9"), audioTrack(2))
	unknown := append(header("webm"), openEl(0x18538067, head,
		openEl(0x1F43B675, uel(0xE7, 0), simple(1, 0, keyFlag, "\x82\x49\x83\x42\x40\x13\xf0\x0e\xf0\x00"), simple(2, 0, keyFlag, "a")),
		openEl(0x1F43B675, uel(0xE7, 40), simple(1, 0, 0, "b")))...)
	f.Add(unknown, int64(time.Second))
	damaged := bytes.Clone(film(nil, nil))
	for i := 200; i < len(damaged); i += 97 {
		damaged[i] ^= 0xA5
	}
	f.Add(damaged, int64(time.Second))

	vorbis := el(0xAE, uel(0xD7, 1), uel(0x83, 2), sel(0x86, "A_VORBIS"), el(0x63A2, vorbisPrivate()), el(0xE1, fel(0xB5, 8000)))
	f.Add(oneCluster(vorbis, el(0xA0, el(0xA1, blockData(1, 0, 0, 2, longBlock, shortBlock, shortBlock)), iel(0x75A2, 25e6))), int64(0))
	f.Fuzz(func(t *testing.T, data []byte, at int64) {
		// A hang would otherwise only stall the run.
		defer time.AfterFunc(20*time.Second, func() { panic("reading does not end") }).Stop()
		r, err := matroska.Open(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return
		}
		tracks := r.Tracks()
		var p container.Packet
		// Every frame is stored in the file, so reading ends within its
		// length in packets, and their stored bytes add up to no more.
		read := func() {
			total := 0
			for n := 0; ; n++ {
				err := r.ReadPacket(&p)
				if err == io.EOF {
					return
				}
				if err != nil {
					return
				}
				total += len(p.Data) - 64
				if n > len(data) || total > len(data) {
					t.Fatalf("%d packets and %d bytes from %d", n, total, len(data))
				}
			}
		}
		read()
		if _, err := r.Cues(); err != nil {
			t.Fatal(err)
		}
		for i, tr := range tracks {
			r.SetPreroll(tr.ID, i+1, 4096)
		}
		for _, d := range []time.Duration{time.Duration(at), 0, 1 << 62} {
			if err := r.Seek(d); err != nil {
				t.Fatal(err)
			}
			read()
		}
		if len(tracks) > 1 {
			r.Select(tracks[len(tracks)-1].ID)
			if err := r.Seek(time.Duration(at)); err != nil {
				t.Fatal(err)
			}
			read()
		}
	})
}
