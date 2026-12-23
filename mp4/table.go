package mp4

// sample is one sample as the tables or a track run give it.
type sample struct {
	off, size     int64
	dts, dur, cto int64
	key, last     bool
}

// sampleTable is the stbl box's tables, kept as stored and read through a
// tableCursor. Nothing is expanded per sample.
type sampleTable struct {
	n        int    // number of samples
	fixed    uint32 // size of every sample, or 0
	bits     int    // width of an entry in sizes: 4, 8, 16 or 32
	sizes    []byte
	chunks   []byte // stco or co64 entries
	wide     bool
	stsc     []byte
	stts     []byte
	ctts     []byte
	stss     []byte
	hasSync  bool
	negative int64 // the largest negative composition offset, as a positive number
}

func parseTable(stbl []byte, maxSamples int) sampleTable {
	t := sampleTable{
		stsc: table(child(stbl, "stsc"), 12),
		stts: table(child(stbl, "stts"), 8),
		ctts: table(child(stbl, "ctts"), 8),
	}
	if p := child(stbl, "stco"); p != nil {
		t.chunks = table(p, 4)
	} else {
		t.chunks, t.wide = table(child(stbl, "co64"), 8), true
	}
	if p := child(stbl, "stss"); p != nil {
		t.stss, t.hasSync = table(p, 4), true
	}
	var count uint64
	if p := child(stbl, "stsz"); len(p) >= 12 {
		t.fixed, t.bits = be.Uint32(p[4:]), 32
		count = uint64(be.Uint32(p[8:]))
		if t.fixed == 0 {
			t.sizes = p[12:]
			count = min(count, uint64(len(t.sizes)/4))
		}
	} else if p := child(stbl, "stz2"); len(p) >= 12 {
		if b := int(p[7]); b == 4 || b == 8 || b == 16 {
			t.bits, t.sizes = b, p[12:]
			count = min(uint64(be.Uint32(p[8:])), uint64(len(t.sizes))*8/uint64(b))
		}
	}
	// One past the limit is enough to report it.
	t.n = int(min(count, uint64(maxSamples)+1))
	for p := t.ctts; len(p) >= 8; p = p[8:] {
		if v := int64(int32(be.Uint32(p[4:]))); v < 0 {
			t.negative = max(t.negative, -v)
		}
	}
	return t
}

func (t *sampleTable) size(i int) int64 {
	if t.fixed != 0 {
		return int64(t.fixed)
	}
	switch t.bits {
	case 4:
		return int64(t.sizes[i/2] >> (4 - 4*(i&1)) & 15)
	case 8:
		return int64(t.sizes[i])
	case 16:
		return int64(be.Uint16(t.sizes[2*i:]))
	}
	return int64(be.Uint32(t.sizes[4*i:]))
}

// duration returns the sum of the samples' durations.
func (t *sampleTable) duration() int64 {
	c := runLength{}
	var d int64
	c.advance(t.stts, t.n, &d)
	return d
}

// compositionEnd returns where the last picture or sound ends in composition
// time, which composition offsets put later than the decoding durations say. It
// takes one step per table entry, not per sample.
func (t *sampleTable) compositionEnd() int64 {
	var stts, ctts runLength
	var dts, end int64
	for i := 0; i < t.n; {
		stts.load(t.stts)
		ctts.load(t.ctts)
		// A run of samples that share a duration and an offset ends latest
		// with its last one.
		k := t.n - i
		if stts.left > 0 {
			k = int(min(int64(k), int64(stts.left)))
		}
		if ctts.left > 0 {
			k = int(min(int64(k), int64(ctts.left)))
		}
		offset := int64(int32(ctts.value))
		stts.advance(t.stts, k, &dts)
		ctts.advance(t.ctts, k, nil)
		end = max(end, min(dts+offset, maxTime))
		i += k
	}
	return end
}

// runLength walks a table of (count, value) pairs.
type runLength struct {
	entry       int
	left, value uint32
}

// load makes value that of the current sample; past the table's end it is 0.
func (c *runLength) load(p []byte) {
	for c.left == 0 {
		if c.entry*8 >= len(p) {
			c.value = 0
			return
		}
		c.left, c.value = be.Uint32(p[c.entry*8:]), be.Uint32(p[c.entry*8+4:])
		c.entry++
	}
}

// advance passes k samples, adding their values to sum, which stays within
// maxTime.
func (c *runLength) advance(p []byte, k int, sum *int64) {
	for k > 0 {
		c.load(p)
		if c.left == 0 {
			return
		}
		n := int(min(int64(c.left), int64(k)))
		if sum != nil {
			if c.value != 0 && int64(n) > (maxTime-*sum)/int64(c.value) {
				*sum = maxTime
			} else {
				*sum += int64(n) * int64(c.value)
			}
		}
		c.left -= uint32(n)
		k -= n
	}
}

// tableCursor is a position in a sampleTable. Copying it saves the position.
type tableCursor struct {
	i, chunk   int    // next sample and next chunk
	left       uint32 // samples left in the current chunk
	off        int64  // of the next sample
	stsc, stss int
	stts, ctts runLength
	dts        int64
}

func (t *sampleTable) start() tableCursor { return tableCursor{} }

// next gives the next sample that lies within a file of the given size. Each
// turn of its loop uses up a chunk or returns.
func (c *tableCursor) next(t *sampleTable, fileSize int64, s *sample) bool {
	for c.i < t.n {
		if c.left == 0 {
			width := 4
			if t.wide {
				width = 8
			}
			if c.chunk >= len(t.chunks)/width || len(t.stsc) == 0 {
				return false
			}
			if t.wide {
				c.off = int64(be.Uint64(t.chunks[c.chunk*8:])) // negative is out of the file
			} else {
				c.off = int64(be.Uint32(t.chunks[c.chunk*4:]))
			}
			for (c.stsc+1)*12 < len(t.stsc) && int64(be.Uint32(t.stsc[(c.stsc+1)*12:])) <= int64(c.chunk)+1 {
				c.stsc++
			}
			c.left = be.Uint32(t.stsc[c.stsc*12+4:])
			c.chunk++
			continue
		}
		size := t.size(c.i)
		if c.off < 0 || size > fileSize || c.off > fileSize-size {
			// The rest of the chunk lies further out still.
			k := int(min(int64(c.left), int64(t.n-c.i)))
			c.pass(t, k)
			c.left = 0
			continue
		}
		c.stts.load(t.stts)
		c.ctts.load(t.ctts)
		*s = sample{off: c.off, size: size, dts: c.dts, dur: int64(c.stts.value), cto: int64(int32(c.ctts.value)), key: true, last: c.i == t.n-1}
		if t.hasSync {
			for c.stss*4 < len(t.stss) && int64(be.Uint32(t.stss[c.stss*4:])) < int64(c.i)+1 {
				c.stss++
			}
			s.key = c.stss*4 < len(t.stss) && int64(be.Uint32(t.stss[c.stss*4:])) == int64(c.i)+1
		}
		// pass(t, 1), without its loops: both runs are loaded.
		if c.stts.left > 0 {
			c.stts.left--
			c.dts = min(c.dts+int64(c.stts.value), maxTime)
		}
		if c.ctts.left > 0 {
			c.ctts.left--
		}
		c.i++
		c.off += size
		c.left--
		return true
	}
	return false
}

func (c *tableCursor) pass(t *sampleTable, k int) {
	c.stts.advance(t.stts, k, &c.dts)
	c.ctts.advance(t.ctts, k, nil)
	c.i += k
}
