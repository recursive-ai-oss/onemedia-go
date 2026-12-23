package mp4_test

import (
	"bytes"
	"encoding/binary"
)

// Files built box by box from ISO/IEC 14496-12.

func u16(v ...int) (b []byte) {
	for _, x := range v {
		b = binary.BigEndian.AppendUint16(b, uint16(x))
	}
	return
}

func u32(v ...int) (b []byte) {
	for _, x := range v {
		b = binary.BigEndian.AppendUint32(b, uint32(x))
	}
	return
}

func cat(p ...[]byte) []byte { return bytes.Join(p, nil) }

func box(typ string, body ...[]byte) []byte {
	p := cat(body...)
	return cat(u32(len(p)+8), []byte(typ), p)
}

func full(typ string, versionFlags int, body ...[]byte) []byte {
	return box(typ, append([][]byte{u32(versionFlags)}, body...)...)
}

var ftyp = box("ftyp", []byte("isom"), u32(0), []byte("isom"))

var unity = cat(u32(0x10000, 0, 0, 0, 0x10000, 0, 0, 0, 0x40000000))

type trackSpec struct {
	id            int
	video         bool
	timescale     int
	delta         int
	samples       []string
	sync          []int // 1-based; nil means all
	perChunk      int
	edits         [][2]int // duration (movie timescale 1000), media time
	offsets       []int    // chunk offsets, filled in by movie
	compositions  []int
	extraInSample []byte
	asc           []byte // AudioSpecificConfig
	smpb          string // iTunSMPB tag, written by movie for the first track
}

func (s trackSpec) trak() []byte {
	// Without an asc the track has a decoder specific information one byte out of
	// place, which is not read: the rate is then the sample entry's.
	esds := []byte{3, 22, 0, 1, 0, 4, 17, 0x40, 0x15, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 5, 2, 0x12, 0x10}
	if n := byte(len(s.asc)); n > 0 {
		esds = cat([]byte{3, 20 + n, 0, 1, 0, 4, 15 + n, 0x40, 0x15}, make([]byte, 11), []byte{5, n}, s.asc)
	}
	handler, entry := "soun", box("mp4a", make([]byte, 6), u16(1), u32(0, 0), u16(2, 16, 0, 0), u32(s.timescale<<16),
		full("esds", 0, esds))
	if s.video {
		handler = "vide"
		entry = box("avc1", make([]byte, 6), u16(1), make([]byte, 16), u16(64, 48), make([]byte, 50),
			box("avcC", []byte{1, 66, 0, 30, 0xff, 0xe0, 0}))
	}
	var sizes, offs, syncs, ctts, elst []byte
	for _, d := range s.samples {
		sizes = append(sizes, u32(len(d))...)
	}
	for _, o := range s.offsets {
		offs = append(offs, u32(o)...)
	}
	stbl := [][]byte{
		full("stsd", 0, u32(1), entry),
		full("stts", 0, u32(1, len(s.samples), s.delta)),
		full("stsc", 0, u32(1, 1, s.perChunk, 1)),
		full("stsz", 0, u32(0, len(s.samples)), sizes),
		full("stco", 0, u32(len(s.offsets)), offs),
	}
	if s.sync != nil {
		for _, i := range s.sync {
			syncs = append(syncs, u32(i)...)
		}
		stbl = append(stbl, full("stss", 0, u32(len(s.sync)), syncs))
	}
	if s.compositions != nil {
		for _, c := range s.compositions {
			ctts = append(ctts, u32(1, c)...)
		}
		stbl = append(stbl, full("ctts", 1<<24, u32(len(s.compositions)), ctts))
	}
	var edts []byte
	if s.edits != nil {
		for _, e := range s.edits {
			elst = append(elst, u32(e[0], e[1], 0x10000)...)
		}
		edts = box("edts", full("elst", 0, u32(len(s.edits)), elst))
	}
	return box("trak",
		full("tkhd", 3, u32(0, 0, s.id, 0, 0, 0, 0), u16(0, 0, 0, 0), unity, u32(64<<16, 48<<16)),
		edts,
		box("mdia",
			full("mdhd", 0, u32(0, 0, s.timescale, len(s.samples)*s.delta), u16(0x55c4, 0)),
			full("hdlr", 0, u32(0), []byte(handler), make([]byte, 13)),
			box("minf", box("stbl", stbl...))))
}

// movie interleaves the tracks' chunks in turn in an mdat before the moov.
func movie(tracks ...trackSpec) []byte {
	var mdat []byte
	next := make([]int, len(tracks))
	for more := true; more; {
		more = false
		for i := range tracks {
			t := &tracks[i]
			if next[i] >= len(t.samples) {
				continue
			}
			t.offsets = append(t.offsets, len(ftyp)+8+len(mdat))
			for range t.perChunk {
				if next[i] < len(t.samples) {
					mdat = append(mdat, t.samples[next[i]]...)
					next[i]++
				}
			}
			more = true
		}
	}
	moov := [][]byte{full("mvhd", 0, u32(0, 0, 1000, 0, 0x10000), make([]byte, 12), unity, make([]byte, 28))}
	for _, t := range tracks {
		moov = append(moov, t.trak())
	}
	if tag := tracks[0].smpb; tag != "" {
		item := box("----", full("mean", 0, []byte("com.apple.iTunes")), full("name", 0, []byte("iTunSMPB")),
			box("data", u32(1, 0), []byte(tag)))
		moov = append(moov, box("udta", full("meta", 0, box("ilst", item))))
	}
	return cat(ftyp, box("mdat", mdat), box("moov", moov...))
}

// fragmented is one track: each group of samples in a moof and mdat of its own,
// the first sample of each a sync sample.
func fragmented(t trackSpec, groups ...[]string) []byte {
	empty := t
	empty.samples = nil
	file := cat(ftyp, box("moov",
		full("mvhd", 0, u32(0, 0, 1000, 0, 0x10000), make([]byte, 12), unity, make([]byte, 28)),
		empty.trak(),
		box("mvex", full("trex", 0, u32(t.id, 1, t.delta, 0, 0x10000)))))
	time := 0
	for _, g := range groups {
		var entries, data []byte
		for _, s := range g {
			entries = append(entries, u32(len(s))...)
			data = append(data, s...)
		}
		moof := func(offset int) []byte {
			return box("moof", full("mfhd", 0, u32(1)), box("traf",
				full("tfhd", 0x20000, u32(t.id)),
				full("tfdt", 0, u32(time)),
				full("trun", 0x205, u32(len(g), offset, 0), entries)))
		}
		file = cat(file, moof(len(moof(0))+8), box("mdat", data))
		time += len(g) * t.delta
	}
	return file
}
