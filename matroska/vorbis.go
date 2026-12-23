package matroska

import "math/bits"

// vorbisModes is what timing the frames of a laced block needs of the Vorbis
// headers: the block size each mode selects (Vorbis I 4.2 and 4.3.1).
type vorbisModes struct {
	sizes []int // block size by mode number
}

// size returns the block size of the audio packet that begins with the byte, 0
// for a header packet or an unknown mode.
func (v *vorbisModes) size(first byte) int {
	if first&1 != 0 {
		return 0
	}
	mode := int(first>>1) & (1<<bits.Len(uint(len(v.sizes)-1)) - 1)
	if mode >= len(v.sizes) {
		return 0
	}
	return v.sizes[mode]
}

// parseVorbis reads the three Xiph-laced headers of CodecPrivate; nil when
// they cannot be understood.
func parseVorbis(private []byte) *vorbisModes {
	if len(private) < 1 || private[0] != 2 {
		return nil
	}
	p := private[1:]
	var lens [2]int
	for i := range lens {
		for {
			if len(p) == 0 {
				return nil
			}
			c := p[0]
			p = p[1:]
			lens[i] += int(c)
			if c != 255 {
				break
			}
		}
	}
	if lens[0] < 30 || lens[0]+lens[1] >= len(p) {
		return nil
	}
	short, long := 1<<(p[28]&15), 1<<(p[28]>>4)
	setup := p[lens[0]+lens[1]:]

	// The modes end the setup header, so they are read from the back: the
	// framing bit, then 41 bits a mode (block flag, window type and transform
	// type, both zero, and mapping), preceded by their number less one.
	bit := func(i int) uint32 { return uint32(setup[i>>3]>>(i&7)) & 1 }
	field := func(at, n int) (v uint32) {
		for i := range n {
			v |= bit(at+i) << i
		}
		return v
	}
	framing := len(setup)*8 - 1
	for framing >= 0 && bit(framing) == 0 {
		framing--
	}
	modes := 0
	for n := 1; n <= 64; n++ {
		at := framing - 41*n
		if at < 6 || field(at+1, 16) != 0 || field(at+17, 16) != 0 || field(at+33, 8) >= 64 {
			break
		}
		if int(field(at-6, 6)) == n-1 {
			modes = n
		}
	}
	if modes == 0 {
		return nil
	}
	v := &vorbisModes{sizes: make([]int, modes)}
	for i := range v.sizes {
		v.sizes[i] = short
		if bit(framing-41*(modes-i)) != 0 {
			v.sizes[i] = long
		}
	}
	return v
}
