package matroska_test

import (
	"encoding/binary"
	"testing"
)

// vorbisPrivate is the CodecPrivate of an 8000 Hz mono stream with blocks of
// 256 and 2048 samples and two modes, short then long (Vorbis I 4.2). Only the
// end of the setup header, the modes, is filled in.
func vorbisPrivate() []byte {
	id := append([]byte("\x01vorbis\x00\x00\x00\x00\x01"), binary.LittleEndian.AppendUint32(nil, 8000)...)
	id = append(append(id, make([]byte, 12)...), 0xB8, 1)
	comment := []byte("\x03vorbis\x00\x00\x00\x00\x00\x00\x00\x00\x01")
	// From the least significant bit: the number of modes less one (6 bits),
	// then per mode the block flag, 32 zero bits and the mapping, then the
	// framing bit.
	setup := []byte("\x05vorbis")
	bits := []byte{}
	put := func(v, n int) {
		for i := range n {
			bits = append(bits, byte(v>>i&1))
		}
	}
	put(1, 6)
	for mode := range 2 {
		put(mode, 1)
		put(0, 32)
		put(0, 8)
	}
	put(1, 1)
	for i := 0; i < len(bits); i += 8 {
		var b byte
		for j := i; j < min(i+8, len(bits)); j++ {
			b |= bits[j] << (j - i)
		}
		setup = append(setup, b)
	}
	p := []byte{2, byte(len(id)), byte(len(comment))}
	return append(append(append(p, id...), comment...), setup...)
}

// The first byte of a packet of the short and of the long mode.
const shortBlock, longBlock = "\x00s", "\x02l"

func TestVorbisLacing(t *testing.T) {
	track := el(0xAE, uel(0xD7, 1), uel(0x83, 2), sel(0x86, "A_VORBIS"), el(0x63A2, vorbisPrivate()),
		el(0xE1, fel(0xB5, 8000), uel(0x9F, 1)))
	// A packet yields a quarter of its block and of the one before: 1024, 576
	// (the long one before, this short), 128 frames, or 128, 72 and 16 ms.
	// DiscardPadding of 25 ms is 200 frames: all 128 of the last packet and 72
	// of the one before.
	r := open(t, oneCluster(track, el(0xA0,
		el(0xA1, blockData(1, 0, 0, 2, longBlock, shortBlock, shortBlock)), iel(0x75A2, 25e6))))
	want(t, r, longBlock+"@0 "+shortBlock+"@128+72 "+shortBlock+"@200+128")
}
