package vp9_test

// bitWriter builds headers bit by bit, most significant first.
type bitWriter struct {
	b []byte
	n int
}

func (w *bitWriter) put(bits int, v uint32) {
	for i := bits - 1; i >= 0; i-- {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		w.b[w.n/8] |= byte(v>>i&1) << (7 - w.n%8)
		w.n++
	}
}

func (w *bitWriter) flag(v bool) {
	if v {
		w.put(1, 1)
	} else {
		w.put(1, 0)
	}
}

// signed writes s(n): the magnitude, then the sign.
func (w *bitWriter) signed(bits, v int) {
	w.put(bits, uint32(max(v, -v)))
	w.flag(v < 0)
}

// testFrame describes a frame of 8-bit 4:2:0 video, or 10-bit in profile 2. A
// size taken from a reference must be 64 wide, as tile_info depends on it.
type testFrame struct {
	profile       int
	key           bool
	hidden        bool
	resilient     bool
	intraOnly     bool
	reset         int
	width, height int // coded size; 0 takes the size of reference found
	found         int // the found_ref index when width is 0
	refresh       int
	idx           [3]int
	context       int
	level         int
	refDeltas     map[int]int
	segments      func(*bitWriter) // segmentation_params after the enabled flag
	tiles         [2]int           // log2 of columns and rows
	tileData      []int            // size of each tile, one byte each by default
	render        [2]int           // render size of a key frame, if not the frame size
}

func (f testFrame) header() []byte {
	w := &bitWriter{}
	w.put(2, 2)
	w.put(1, uint32(f.profile&1))
	w.put(1, uint32(f.profile>>1))
	if f.profile == 3 {
		w.put(1, 0)
	}
	w.flag(false) // show_existing_frame
	w.flag(!f.key)
	w.flag(!f.hidden)
	w.flag(f.resilient)
	color := func() {
		if f.profile >= 2 {
			w.put(1, 0)
		}
		w.put(3, 2) // CS_BT_709
		w.put(1, 0)
	}
	size := func() {
		w.put(16, uint32(f.width-1))
		w.put(16, uint32(f.height-1))
	}
	width := f.width
	if f.key {
		w.put(24, 0x498342)
		color()
		size()
		w.flag(f.render != [2]int{})
		if f.render != [2]int{} {
			w.put(16, uint32(f.render[0]-1))
			w.put(16, uint32(f.render[1]-1))
		}
	} else {
		if f.hidden {
			w.flag(f.intraOnly)
		}
		if !f.resilient {
			w.put(2, uint32(f.reset))
		}
		if f.intraOnly {
			w.put(24, 0x498342)
			if f.profile > 0 {
				color()
			}
			w.put(8, uint32(f.refresh))
			size()
			w.flag(false)
		} else {
			w.put(8, uint32(f.refresh))
			for i := range 3 {
				w.put(3, uint32(f.idx[i]))
				w.put(1, uint32(i/2)) // only Altref is biased
			}
			if f.width == 0 {
				for range f.found {
					w.flag(false)
				}
				w.flag(true)
				width = 64
			} else {
				w.put(3, 0)
				size()
			}
			w.flag(false) // render_and_frame_size_different
			w.flag(true)  // allow_high_precision_mv
			w.put(1, 0)   // is_filter_switchable
			w.put(2, 2)   // raw_interpolation_filter: sharp
		}
	}
	if !f.resilient {
		w.put(2, 2) // refresh_frame_context, not frame parallel
	}
	w.put(2, uint32(f.context))
	w.put(6, uint32(f.level))
	w.put(3, 0)
	w.flag(true) // loop_filter_delta_enabled
	w.flag(f.refDeltas != nil)
	if f.refDeltas != nil {
		for i := range 4 {
			v, ok := f.refDeltas[i]
			w.flag(ok)
			if ok {
				w.signed(6, v)
			}
		}
		w.put(2, 0)
	}
	w.put(8, 40) // base_q_idx
	w.put(3, 0)
	w.flag(f.segments != nil)
	if f.segments != nil {
		f.segments(w)
	}
	// tile_info: the number of increment bits follows from the width.
	cols := (width + 63) / 64
	minLog2, maxLog2 := 0, 0
	for 64<<minLog2 < cols {
		minLog2++
	}
	for cols>>(maxLog2+1) >= 4 {
		maxLog2++
	}
	for i := minLog2; i < maxLog2; i++ {
		w.flag(i < f.tiles[0])
		if i >= f.tiles[0] {
			break
		}
	}
	w.flag(f.tiles[1] > 0)
	if f.tiles[1] > 0 {
		w.flag(f.tiles[1] > 1)
	}
	w.put(16, 2) // header_size_in_bytes
	return w.b
}

// bytes is the whole frame: the header, two bytes of compressed header and the
// tiles.
func (f testFrame) bytes() []byte {
	b := append(f.header(), 0xaa, 0xbb)
	n := 1 << f.tiles[0] << f.tiles[1]
	for i := range n {
		size := 1
		if i < len(f.tileData) {
			size = f.tileData[i]
		}
		if i < n-1 {
			b = append(b, 0, 0, 0, byte(size))
		}
		b = append(b, make([]byte, size)...)
	}
	return b
}

// showExisting is a frame that shows the picture of a reference entry.
func showExisting(entry int) []byte { return []byte{0x88 | byte(entry)} }

// superframe joins frames of fewer than 65536 bytes under an index (Annex B).
func superframe(frames ...[]byte) []byte {
	marker := byte(0xc8 | (len(frames) - 1))
	var b []byte
	index := []byte{marker}
	for _, f := range frames {
		b = append(b, f...)
		index = append(index, byte(len(f)), byte(len(f)>>8))
	}
	return append(append(b, index...), marker)
}

func keyFrame(width, height int) testFrame {
	return testFrame{key: true, width: width, height: height, level: 20}
}

func interFrame(refresh int, idx ...int) testFrame {
	f := testFrame{refresh: refresh, level: 20}
	copy(f.idx[:], idx)
	return f
}
