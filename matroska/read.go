package matroska

import (
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"time"

	"recursiveai.org/go/onemedia/container"
	"recursiveai.org/go/onemedia/internal/codecconf"
)

// maxTime saturates times and positions far beyond any real file, leaving room
// to add two of them.
const maxTime = 1 << 61

// cursor is where reading stands between blocks. Copying it saves the place.
type cursor struct {
	pos      int64 // the next element
	end      int64 // the end of the current cluster; 0 outside one
	ts       int64 // the cluster's Timestamp
	clusters int   // entered since reading began here
}

// block is the current Block or SimpleBlock and how far its laced frames have
// been taken.
type block struct {
	track     int   // index in Reader.tracks
	off       int64 // of the SimpleBlock or BlockGroup element
	ns        int64 // block time in nanoseconds, codec delay not applied
	duration  int64 // BlockDuration in nanoseconds; -1 when absent
	padding   int64 // DiscardPadding in nanoseconds
	key       bool
	invisible bool

	n       int // frames
	next    int // the frame to take next
	data    int64
	sizes   [256]int64
	elapsed int64 // nanoseconds of the frames before next
	passed  int64 // audio frames they decode to
	last    int   // block size of the Vorbis packet before next; 0 at the start

	// after[k] is the audio frames that frames k and later decode to, filled
	// in once per block, and only for one with padding at its end.
	after  [256]int64
	totted bool
}

// place is a frame in file order.
type place struct {
	off  int64
	lace int
}

func (a place) before(b place) bool { return a.off < b.off || a.off == b.off && a.lace < b.lace }

// frame is one frame of a block, timed.
type frame struct {
	off, size          int64 // the stored bytes
	pts, dur           int64 // in the track's ticks
	ns, durNS          int64
	skipStart, skipEnd int64
	decoded            int64 // audio frames; 0 when unknown
	blockSize          int   // of a Vorbis packet in a laced block
}

// rewind returns to the first cluster.
func (r *Reader) rewind() {
	r.cur = cursor{pos: r.first}
	r.blk.n, r.blk.next = 0, 0
	clear(r.seen)
	clear(r.from)
	r.sought, r.err = false, nil
}

// Select limits ReadPacket to the tracks with these IDs.
func (r *Reader) Select(ids ...int) {
	for i := range r.skip {
		r.skip[i] = len(ids) != 0
	}
	for _, id := range ids {
		if i := r.index(id); i >= 0 {
			r.skip[i] = false
		}
	}
}

// SetPreroll sets what Seek leaves before its target in an audio track.
func (r *Reader) SetPreroll(track, packets, frames int) {
	if i := r.index(track); i >= 0 && r.tracks[i].Kind == container.KindAudio {
		r.preroll[i].packets, r.preroll[i].frames = max(packets, 0), max(frames, 0)
	}
}

func (r *Reader) selected(i int) bool { return !r.skip[i] && r.tracks[i].Err == nil }

// topLevel reports whether an element with the ID belongs directly in a
// Segment or above it, and so ends a cluster.
func topLevel(id uint32) bool {
	switch id {
	case idCluster, idCues, idTags, idSeekHead, idInfo, idTracks, idChapters, idAttachments, idSegment, idEBML:
		return true
	}
	return false
}

// nextBlock reads on from c to the next block of a known track. It returns
// io.EOF at the end of the Segment, an error wrapping ErrLimit, or the
// underlying reader's error, in which case c has not passed what failed.
// Damage is skipped up to the next cluster.
func (r *Reader) nextBlock(c *cursor, b *block) error {
	for {
		if c.end != 0 && c.pos >= c.end {
			c.pos, c.end = c.end, 0
		}
		limit := c.end
		if limit == 0 {
			limit = r.segEnd
		}
		if c.pos >= r.segEnd {
			return io.EOF
		}
		e, err := r.element(c.pos, limit)
		if err != nil && (errors.Is(err, errShort) || errors.Is(err, errDamage)) {
			if err := r.resync(c); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if e.id == idSegment || e.id == idEBML {
			c.pos, c.end = r.segEnd, 0 // another document follows
			return io.EOF
		}
		if c.end != 0 && topLevel(e.id) {
			c.end = 0 // a cluster of unknown or overstated size ends here
		}
		if c.end == 0 {
			switch {
			case e.id == idCluster:
				if c.clusters >= r.limits.MaxFragments {
					return limitError(e.off, "more clusters than MaxFragments")
				}
				c.clusters++
				c.end, c.ts, c.pos = r.segEnd, 0, e.data
				if e.end != unknownSize {
					c.end = min(e.end, r.segEnd)
				}
			case e.end != unknownSize && e.end <= r.segEnd:
				c.pos = e.end
			default:
				if err := r.resync(c); err != nil {
					return err
				}
			}
			continue
		}
		// A block that the end of the file cuts may still hold whole frames.
		cut := e.id == idSimpleBlock || e.id == idBlockGroup
		if e.end == unknownSize || e.end > limit && !(cut && limit == r.segEnd) {
			if err := r.resync(c); err != nil {
				return err
			}
			continue
		}
		found := false
		switch e.id {
		case idTimestamp:
			v, err := r.number(e)
			if errors.Is(err, errShort) {
				break
			}
			if err != nil {
				return err
			}
			c.ts = int64(min(v, maxTime))
		case idSimpleBlock:
			found, err = r.parseBlock(c, b, e.data, e.end, limit)
			if err == nil && found {
				b.duration, b.padding = -1, 0
			}
		case idBlockGroup:
			found, err = r.parseGroup(c, b, e.data, min(e.end, limit))
		}
		if err != nil && (errors.Is(err, errShort) || errors.Is(err, errDamage)) {
			err = nil // a damaged block is dropped
		}
		if err != nil {
			return err
		}
		c.pos = e.end
		if found {
			b.off = e.off
			return nil
		}
	}
}

// number reads the payload of an unsigned integer element.
func (r *Reader) number(e element) (uint64, error) {
	n := e.end - e.data
	if n <= 0 || n > 8 {
		return 0, nil
	}
	p, err := r.bytesAt(e.data, int(n))
	if err != nil {
		return 0, err
	}
	return uintValue(p, 0), nil
}

func (r *Reader) parseGroup(c *cursor, b *block, off, end int64) (bool, error) {
	duration, padding, key, found := int64(-1), int64(0), true, false
	for off < end {
		e, err := r.element(off, end)
		if err != nil {
			if errors.Is(err, errShort) || errors.Is(err, errDamage) {
				break
			}
			return false, err
		}
		if e.end == unknownSize || e.end > end && e.id != idBlock {
			break
		}
		switch e.id {
		case idBlock:
			if !found {
				if found, err = r.parseBlock(c, b, e.data, e.end, end); err != nil {
					return false, err
				}
			}
		case idBlockDuration, idDiscardPadding:
			n := e.end - e.data
			if n <= 0 || n > 8 {
				break
			}
			p, err := r.bytesAt(e.data, int(n))
			if errors.Is(err, errShort) {
				break
			}
			if err != nil {
				return false, err
			}
			if e.id == idDiscardPadding {
				padding = max(min(intValue(p), maxTime), -maxTime)
			} else {
				duration = scaled(int64(min(uintValue(p, 0), maxTime)), r.scale)
			}
		case idReferenceBlock:
			key = false
		}
		off = e.end
	}
	b.duration, b.padding, b.key = duration, padding, key
	return found, nil
}

// scaled returns v*scale, saturated to maxTime either way.
func scaled(v, scale int64) int64 {
	neg := v < 0
	if neg {
		v = -v
	}
	hi, lo := bits.Mul64(uint64(v), uint64(scale))
	x := int64(maxTime)
	if hi == 0 && lo < maxTime {
		x = int64(lo)
	}
	if neg {
		return -x
	}
	return x
}

// parseBlock reads the header of the block whose data is [off, end), of which
// the bytes up to limit are present, and its lacing (RFC 9559 10). It reports
// false for a block of no known track, a damaged one and one with no whole
// frame.
func (r *Reader) parseBlock(c *cursor, b *block, off, end, limit int64) (bool, error) {
	present := min(end, limit)
	p := off
	// peek returns up to n bytes at p, and at least least of them.
	peek := func(n, least int) ([]byte, error) {
		if int64(n) > present-p {
			n = int(present - p)
		}
		if n < least {
			return nil, errShort
		}
		return r.bytesAt(p, n)
	}
	// vintAt reads a variable-size integer at p and passes it.
	vintAt := func() (uint64, int, error) {
		h, err := peek(1, 1)
		if err != nil {
			return 0, 0, err
		}
		if h[0] == 0 {
			return 0, 0, errDamage
		}
		n := bits.LeadingZeros8(h[0]) + 1
		if h, err = peek(n, n); err != nil {
			return 0, 0, err
		}
		v, _ := vint(h)
		p += int64(n)
		return v, n, nil
	}
	byteAt := func() (byte, error) {
		h, err := peek(1, 1)
		if err != nil {
			return 0, err
		}
		p++
		return h[0], nil
	}

	// The track number, the relative time and the flags, in one piece. A block
	// too short for them is dropped whatever its track.
	h, err := peek(1, 1)
	if err != nil {
		return false, err
	}
	if h[0] == 0 {
		return false, errDamage
	}
	length := bits.LeadingZeros8(h[0]) + 1
	if h, err = peek(length+3, length+3); err != nil {
		return false, err
	}
	number, _ := vint(h)
	i := -1
	for j := range r.parsed {
		if r.parsed[j].number == number {
			i = j
			break
		}
	}
	if i < 0 {
		return false, nil
	}
	rel, flags := int16(be.Uint16(h[length:])), h[length+2]
	p += int64(length) + 3

	count := 1
	if flags&0x06 != 0 {
		v, err := byteAt()
		if err != nil {
			return false, err
		}
		count = int(v) + 1
	}
	var total int64 // of the sizes read so far, never more than the block
	switch flags & 0x06 {
	case 0x02: // Xiph
		for k := 0; k < count-1; k++ {
			var size int64
			for {
				v, err := byteAt()
				if err != nil {
					return false, err
				}
				size += int64(v)
				if size > end-p {
					return false, nil
				}
				if v != 255 {
					break
				}
			}
			b.sizes[k] = size
			total += size
			if total > end-p {
				return false, nil
			}
		}
	case 0x06: // EBML
		var size int64
		for k := 0; k < count-1; k++ {
			v, n, err := vintAt()
			if err != nil {
				return false, err
			}
			if k == 0 {
				size = int64(v)
			} else {
				size += int64(v) - (1<<(7*n-1) - 1)
			}
			if size < 0 || size > end-p-total {
				return false, nil
			}
			b.sizes[k] = size
			total += size
		}
	}
	rest := end - p - total
	if rest < 0 {
		return false, nil
	}
	if flags&0x06 == 0x04 { // fixed size
		if rest%int64(count) != 0 {
			return false, nil
		}
		// Several frames that share no bytes are no frames: the count alone
		// would make packets out of nothing.
		if rest == 0 && count > 1 {
			return false, nil
		}
		for k := range count {
			b.sizes[k] = rest / int64(count)
		}
	} else {
		b.sizes[count-1] = rest
	}
	whole, at := 0, p
	for whole < count && b.sizes[whole] <= present-at {
		at += b.sizes[whole]
		whole++
	}
	if whole == 0 {
		return false, nil
	}
	b.track, b.data, b.n, b.next, b.elapsed, b.passed, b.last = i, p, whole, 0, 0, 0, 0
	b.totted = false
	b.key, b.invisible = flags&0x80 != 0, flags&0x08 != 0
	b.ns = scaled(c.ts+int64(rel), r.scale)
	return true, nil
}

// resync moves c to the next cluster after c.pos, or to the end.
func (r *Reader) resync(c *cursor) error {
	off, _, err := r.findCluster(c.pos+1, r.segEnd)
	if err != nil {
		return err
	}
	if off < 0 {
		off = r.segEnd
	}
	c.pos, c.end = off, 0
	return nil
}

// clusterTime reports whether a cluster starts at off, and its time in
// nanoseconds: its Timestamp comes first, or after a few elements such as a
// checksum (RFC 9559 5.1.3).
func (r *Reader) clusterTime(off int64) (int64, bool, error) {
	damaged := func(err error) error {
		if errors.Is(err, errShort) || errors.Is(err, errDamage) {
			return nil
		}
		return err
	}
	e, err := r.element(off, r.segEnd)
	if err != nil || e.id != idCluster {
		return 0, false, damaged(err)
	}
	end := r.segEnd
	if e.end != unknownSize {
		end = min(e.end, end)
	}
	at := e.data
	for range 4 {
		child, err := r.element(at, end)
		if err != nil || child.end == unknownSize || child.end > end {
			return 0, false, damaged(err)
		}
		if child.id == idTimestamp {
			v, err := r.number(child)
			if err != nil {
				return 0, false, damaged(err)
			}
			return scaled(int64(min(v, maxTime)), r.scale), true, nil
		}
		at = child.end
	}
	return 0, false, nil
}

// findCluster returns the first cluster starting in [from, to) and its time,
// with offset -1 when there is none. It reads a little, then more the further it
// has to look, and keeps the bytes, so that stepping over damage that lies close
// together reads them once.
func (r *Reader) findCluster(from, to int64) (int64, int64, error) {
	const id = "\x1F\x43\xB6\x75"
	if r.search == nil {
		r.search = make([]byte, 32<<10)
	}
	for size := int64(4 << 10); from < to; {
		if from < r.searchAt || r.searchAt+int64(r.searchLen)-from < int64(len(id)) {
			n, err := r.src.ReadAt(r.search[:min(size, r.segEnd-from)], from)
			if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
				r.searchLen = 0
				return -1, 0, fmt.Errorf("matroska: %w", err)
			}
			r.searchAt, r.searchLen = from, n
			r.covered += int64(n)
			size = min(2*size, int64(len(r.search)))
			if n < len(id) {
				break
			}
		}
		b := r.search[from-r.searchAt : r.searchLen]
		for i := 0; i <= len(b)-len(id) && from+int64(i) < to; i++ {
			if b[i] != id[0] || string(b[i:i+len(id)]) != id {
				continue
			}
			t, ok, err := r.clusterTime(from + int64(i))
			if err != nil {
				return -1, 0, err
			}
			if ok {
				return from + int64(i), t, nil
			}
		}
		from += int64(len(b) - len(id) + 1)
	}
	return -1, 0, nil
}

// decoded returns the audio frames the stored frame decodes to, 0 when that
// cannot be told.
func (r *Reader) decoded(t *track, off, size int64) (int64, error) {
	if !t.opus {
		return int64(t.frame), nil
	}
	var head [2]byte
	n := copy(head[:], t.prefix)
	if m := int(min(int64(len(head)-n), size)); m > 0 {
		b, err := r.bytesAt(off, m)
		if errors.Is(err, errShort) {
			return 0, nil
		}
		if err != nil {
			return 0, err
		}
		n += copy(head[n:], b)
	}
	return int64(codecconf.OpusPacketFrames(head[:n])), nil
}

// firstByte returns the first byte of the frame whose stored bytes start at
// off, 0xff when it cannot be had.
func (r *Reader) firstByte(t *track, off int64) (byte, error) {
	if len(t.prefix) > 0 {
		return t.prefix[0], nil
	}
	b, err := r.bytesAt(off, 1)
	if errors.Is(err, errShort) {
		return 0xff, nil
	}
	if err != nil {
		return 0, err
	}
	return b[0], nil
}

func framesToNS(n int64, rate int) int64 { return (n*1e9 + int64(rate)/2) / int64(rate) }

// ticks returns the nearest tick of t to ns nanoseconds.
func (t *track) ticks(ns int64) int64 {
	q, rem := ns/t.tickNS, ns%t.tickNS
	switch {
	case 2*rem >= t.tickNS:
		q++
	case -2*rem > t.tickNS:
		q--
	}
	return q
}

// duration returns the length in nanoseconds of the frame that decodes to n
// audio frames, in a block that laces count frames.
func (t *track) duration(b *block, n int64) int64 {
	if b.n == 1 && b.duration >= 0 {
		return b.duration
	}
	if t.defaultNS > 0 {
		return t.defaultNS
	}
	if n > 0 && t.rate > 0 {
		return framesToNS(n, t.rate)
	}
	if b.duration >= 0 {
		return b.duration / int64(b.n)
	}
	return 0
}

// length returns the duration in nanoseconds of the frame at off, which
// decodes to n audio frames. For a Vorbis packet of a laced block it also
// returns its block size; before is that of the packet ahead of it, 0 when
// unknown.
func (r *Reader) length(t *track, b *block, off, size, n int64, before int) (int64, int, error) {
	if t.vorbis == nil || b.n <= 1 || t.rate <= 0 || size <= 0 {
		return t.duration(b, n), 0, nil
	}
	first, err := r.firstByte(t, off)
	if err != nil {
		return 0, 0, err
	}
	this := t.vorbis.size(first)
	if this == 0 {
		return t.duration(b, n), 0, nil
	}
	if before == 0 {
		before = this
	}
	// Vorbis packets vary in length; each yields a quarter of its block and
	// of the one before (Vorbis I 4.3.8).
	return framesToNS(int64(before+this)/4, t.rate), this, nil
}

// current times the frame b.next of the block.
func (r *Reader) current(b *block) (f frame, err error) {
	t := r.parsed[b.track]
	f.off, f.size = b.data, b.sizes[b.next]
	audio := r.tracks[b.track].Kind == container.KindAudio
	if audio {
		if f.decoded, err = r.decoded(t, f.off, f.size); err != nil {
			return f, err
		}
	}
	if f.durNS, f.blockSize, err = r.length(t, b, f.off, f.size, f.decoded, b.last); err != nil {
		return f, err
	}
	f.ns = b.ns - t.delayNS + b.elapsed
	f.pts = t.ticks(f.ns)
	f.dur = t.ticks(f.ns+f.durNS) - f.pts
	if !audio || t.rate <= 0 {
		return f, nil
	}
	n := f.decoded
	if n == 0 {
		n = framesOf(f.durNS, t.rate)
	}
	if t.delay > 0 {
		// Block times are rounded to the Segment's tick, so a position within
		// half a tick of a whole number of packets is taken to be that.
		pos := framesOf(b.ns+b.elapsed, t.rate)
		if f.decoded > 0 {
			whole := (pos + f.decoded/2) / f.decoded * f.decoded
			if d := pos - whole; max(d, -d) <= framesOf(r.scale/2, t.rate)+1 {
				pos = whole
			}
		}
		f.skipStart = max(t.delay-pos, 0)
		if f.decoded > 0 {
			f.skipStart = min(f.skipStart, f.decoded)
		}
	}
	switch {
	case b.padding > 0:
		// The padding is at the end of the block: what the later frames do
		// not cover falls on this one.
		var later int64
		if b.next+1 < b.n {
			if !b.totted {
				if err := r.total(t, b, &f); err != nil {
					return f, err
				}
			}
			later = b.after[b.next+1]
		}
		end := max(framesOf(b.padding, t.rate)-later, 0)
		if n > 0 {
			end = min(end, max(n-f.skipStart, 0))
		} else if b.next != b.n-1 {
			end = 0
		}
		f.skipEnd = end
	case b.padding < 0:
		start := max(framesOf(-b.padding, t.rate)-b.passed, 0)
		if n > 0 {
			start = min(start, max(n-f.skipStart, 0))
		}
		f.skipStart += start
	}
	return f, nil
}

// total fills b.after for the frames that follow f, the frame b.next.
func (r *Reader) total(t *track, b *block, f *frame) error {
	last := f.blockSize
	for k, off := b.next+1, f.off+f.size; k < b.n; k++ {
		d, err := r.decoded(t, off, b.sizes[k])
		if err != nil {
			return err
		}
		if d == 0 {
			var ns int64
			if ns, last, err = r.length(t, b, off, b.sizes[k], 0, last); err != nil {
				return err
			}
			d = framesOf(ns, t.rate)
		}
		b.after[k] = d
		off += b.sizes[k]
	}
	for k := b.n - 2; k > b.next; k-- {
		b.after[k] = min(b.after[k]+b.after[k+1], maxTime)
	}
	b.totted = true
	return nil
}

// advance passes the frame f of the block.
func (r *Reader) advance(b *block, f *frame) {
	b.data += f.size
	b.next++
	b.elapsed = min(b.elapsed+f.durNS, maxTime)
	n := f.decoded
	if t := r.parsed[b.track]; n == 0 && t.rate > 0 {
		n = framesOf(f.durNS, t.rate)
	}
	b.passed = min(b.passed+n, maxTime)
	b.last = f.blockSize
}

func sticky(err error) bool {
	return errors.Is(err, container.ErrFormat) || errors.Is(err, container.ErrLimit)
}

// ReadPacket fills p with the next packet in file order.
func (r *Reader) ReadPacket(p *container.Packet) error {
	if r.err != nil {
		return r.err
	}
	b := &r.blk
	for {
		if b.next >= b.n {
			if err := r.nextBlock(&r.cur, b); err != nil {
				if sticky(err) {
					r.err = err
				}
				return err
			}
		}
		i := b.track
		if !r.selected(i) {
			b.next = b.n
			continue
		}
		t, ct := r.parsed[i], &r.tracks[i]
		f, err := r.current(b)
		if err != nil {
			return err
		}
		if (place{b.off, b.next}).before(r.from[i]) {
			r.advance(b, &f)
			continue
		}
		if r.seen[i] >= r.limits.MaxSamples {
			r.err = limitError(b.off, "more frames in a track than MaxSamples")
			return r.err
		}
		if f.size > int64(r.limits.MaxPacketBytes-len(t.prefix)) {
			r.err = limitError(f.off, "packet larger than MaxPacketBytes")
			return r.err
		}
		data, err := r.win.Append(append(p.Data[:0], t.prefix...), f.off, f.size, math.MaxInt64)
		switch {
		case errors.Is(err, io.ErrUnexpectedEOF):
			// The file is shorter than it was said to be.
			r.cur, b.next = cursor{pos: r.segEnd}, b.n
			continue
		case err != nil:
			p.Data = data
			return fmt.Errorf("matroska: reading a packet: %w", err)
		}
		audio, video := ct.Kind == container.KindAudio, ct.Kind == container.KindVideo
		*p = container.Packet{Track: ct.ID, Data: data, PTS: f.pts, DTS: f.pts, Duration: f.dur,
			Key: b.key || audio || ct.Kind == container.KindSubtitle, Offset: f.off,
			SkipStart: int(min(f.skipStart, math.MaxInt32)), SkipEnd: int(min(f.skipEnd, math.MaxInt32)),
			Discard: video && (b.invisible || f.ns+max(f.durNS, 1) <= 0)}
		if r.sought && (audio || video) {
			if p.Duration > 0 {
				p.Discard = p.Discard || ct.Timebase.Duration(p.PTS+p.Duration) <= r.target
			} else {
				p.Discard = p.Discard || ct.Timebase.Duration(p.PTS) < r.target
			}
		}
		r.advance(b, &f)
		r.seen[i]++
		return nil
	}
}

// keyframeSpan bounds how far a video packet's time may run ahead of a later
// keyframe's, because of reordering.
const keyframeSpan = 10 * time.Second
