package matroska_test

import (
	"encoding/binary"
	"math"
)

// el builds one element from its ID, as written in RFC 9559, and its content.
func el(id uint32, parts ...[]byte) []byte {
	var body []byte
	for _, p := range parts {
		body = append(body, p...)
	}
	return append(append(idBytes(id), size(len(body))...), body...)
}

// open writes an element of unknown size.
func openEl(id uint32, parts ...[]byte) []byte {
	out := append(idBytes(id), 0x01, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func idBytes(id uint32) []byte {
	b := binary.BigEndian.AppendUint32(nil, id)
	for b[0] == 0 {
		b = b[1:]
	}
	return b
}

func size(n int) []byte { return binary.BigEndian.AppendUint64(nil, uint64(n)|1<<56) }

func uel(id uint32, v uint64) []byte { return el(id, binary.BigEndian.AppendUint64(nil, v)) }
func iel(id uint32, v int64) []byte  { return uel(id, uint64(v)) }
func sel(id uint32, s string) []byte { return el(id, []byte(s)) }
func fel(id uint32, v float64) []byte {
	return uel(id, math.Float64bits(v))
}

func header(doc string) []byte { return el(0x1A45DFA3, sel(0x4282, doc)) }

func videoTrack(n int, codec string, extra ...[]byte) []byte {
	return el(0xAE, append([][]byte{uel(0xD7, uint64(n)), uel(0x83, 1), sel(0x86, codec),
		uel(0x23E383, 40e6), el(0xE0, uel(0xB0, 320), uel(0xBA, 240))}, extra...)...)
}

// audioTrack is a track of AAC LC at 8000 Hz mono: packets of 1024 frames,
// 128 ms.
func audioTrack(n int, extra ...[]byte) []byte {
	return el(0xAE, append([][]byte{uel(0xD7, uint64(n)), uel(0x83, 2), sel(0x86, "A_AAC"),
		el(0x63A2, []byte{0x15, 0x88}), el(0xE1, fel(0xB5, 8000), uel(0x9F, 1))}, extra...)...)
}

// blockData is the content of a SimpleBlock or Block with the given lacing
// (0 none, 2 Xiph, 4 fixed size, 6 EBML).
func blockData(track, rel int, flags byte, lacing byte, frames ...string) []byte {
	b := []byte{0x80 | byte(track), byte(rel >> 8), byte(rel), flags | lacing}
	if lacing != 0 {
		b = append(b, byte(len(frames)-1))
	}
	switch lacing {
	case 2:
		for _, f := range frames[:len(frames)-1] {
			n := len(f)
			for ; n >= 255; n -= 255 {
				b = append(b, 255)
			}
			b = append(b, byte(n))
		}
	case 6:
		for i, f := range frames[:len(frames)-1] {
			v := len(f)
			if i > 0 {
				v -= len(frames[i-1])
				v += 8191 // the bias of a two-byte signed value
			}
			b = append(b, 0x40|byte(v>>8), byte(v))
		}
	}
	for _, f := range frames {
		b = append(b, f...)
	}
	return b
}

const keyFlag = 0x80

func simple(track, rel int, flags byte, data string) []byte {
	return el(0xA3, blockData(track, rel, flags, 0, data))
}

func cluster(ts int, blocks ...[]byte) []byte {
	return el(0x1F43B675, append([][]byte{uel(0xE7, uint64(ts))}, blocks...)...)
}

// movie is a file of the tracks and clusters. With cues it has, ahead of the
// clusters, a seek head pointing at an index behind them: cueTimes[i] names
// cluster cueTo[i].
func movie(tracks [][]byte, clusters [][]byte, cueTimes, cueTo []int) []byte {
	info := el(0x1549A966, uel(0x2AD7B1, 1e6), fel(0x4489, 1000))
	seekHead := func(pos int) []byte {
		return el(0x114D9B74, el(0x4DBB, el(0x53AB, idBytes(0x1C53BB6B)), uel(0x53AC, uint64(pos))))
	}
	head := append(append([]byte{}, info...), el(0x1654AE6B, tracks...)...)
	at := []int{}
	pos := len(head)
	if cueTimes != nil {
		pos += len(seekHead(0))
	}
	var body []byte
	for _, c := range clusters {
		at = append(at, pos+len(body))
		body = append(body, c...)
	}
	var cues []byte
	if cueTimes != nil {
		var points [][]byte
		for i, t := range cueTimes {
			points = append(points, el(0xBB, uel(0xB3, uint64(t)), el(0xB7, uel(0xF7, 1), uel(0xF1, uint64(at[cueTo[i]])))))
		}
		cues = el(0x1C53BB6B, points...)
		head = append(seekHead(pos+len(body)), head...)
	}
	return append(header("webm"), el(0x18538067, head, body, cues)...)
}
