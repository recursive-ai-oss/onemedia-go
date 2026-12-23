package mp4

import (
	"errors"
	"io"
)

// run is one trun box, ready to read (ISO/IEC 14496-12 8.8.8).
type run struct {
	next              int // the track's next run in this fragment, or -1
	entries           []byte
	count             uint32
	off, dts          int64 // of the first sample; off is -1 when unusable
	flags             uint32
	dur, size, sflags uint32 // defaults
	first             uint32 // flags of the first sample, when flags&4
	// Where each field lies in an entry, and the entry's length. A field the
	// entries do not have is at -1.
	durAt, sizeAt, flagsAt, ctoAt, stride int8
}

// layout sets the places of the fields from the box's flags.
func (r *run) layout() {
	n := int8(0)
	at := func(bit uint32) int8 {
		if r.flags&bit == 0 {
			return -1
		}
		n += 4
		return n - 4
	}
	r.durAt, r.sizeAt, r.flagsAt, r.ctoAt = at(0x100), at(0x200), at(0x400), at(0x800)
	r.stride = n
}

// entry returns the fields of sample i, filling in the defaults.
func (r *run) entry(i uint32) (dur, size, flags, cto uint32) {
	dur, size, flags = r.dur, r.size, r.sflags
	if i == 0 && r.flags&4 != 0 {
		flags = r.first
	}
	if r.stride > 0 {
		p := r.entries[int(i)*int(r.stride):][:r.stride]
		if r.durAt >= 0 {
			dur = be.Uint32(p[r.durAt:])
		}
		if r.sizeAt >= 0 {
			size = be.Uint32(p[r.sizeAt:])
		}
		if r.flagsAt >= 0 {
			flags = be.Uint32(p[r.flagsAt:])
		}
		if r.ctoAt >= 0 {
			cto = be.Uint32(p[r.ctoAt:])
		}
	}
	return
}

// nextFragment loads the next movie fragment and points the lanes at its runs.
// It returns io.EOF when there is none.
func (r *Reader) nextFragment() error {
	if !r.fragmented {
		return io.EOF
	}
	for {
		h, err := r.header(r.nextBox)
		if err != nil {
			return err
		}
		if h.typ != "moof" {
			r.nextBox = h.end
			continue
		}
		if h.end > r.src.Size() {
			return io.EOF
		}
		if r.fragments >= r.limits.MaxFragments {
			return limitError(h.off, "more fragments than MaxFragments")
		}
		r.moof, err = r.load(r.moof, h)
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return io.EOF
		}
		if err != nil {
			return err
		}
		r.fragments++
		r.nextBox, r.fragment = h.end, h.off
		copy(r.startDTS, r.dts)
		r.parseMoof(h.off)
		for i := range r.lanes {
			l := &r.lanes[i]
			if from := r.pending[i]; from != nil {
				if h.off < from.fragment {
					l.run, l.have, l.end = -1, false, false
					continue
				}
				r.pending[i] = nil
				if h.off == from.fragment {
					run := l.run
					*l = from.lane
					if l.run >= len(r.runs) { // the file changed underneath
						l.run = run
					}
				}
			}
		}
		return nil
	}
}

// parseMoof collects the track runs of r.moof, which began at moof. A box too
// short for the fields its flags announce is dropped.
func (r *Reader) parseMoof(moof int64) {
	r.runs = r.runs[:0]
	for i := range r.lanes {
		r.lanes[i].run, r.lanes[i].i, r.lanes[i].have, r.lanes[i].end = -1, 0, false, false
		r.lanes[i].inTable = false
		r.tail[i] = -1
	}
	previous := moof // end of the preceding traf's data
	for b := (boxes{data: r.moof}); ; {
		typ, traf, _, ok := b.next()
		if !ok {
			return
		}
		if typ == "traf" {
			previous = r.parseTraf(traf, moof, previous)
		}
	}
}

// parseTraf returns where the traf's data ends (ISO/IEC 14496-12 8.8.7).
func (r *Reader) parseTraf(traf []byte, moof, previous int64) int64 {
	tfhd := child(traf, "tfhd")
	if len(tfhd) < 8 {
		return previous
	}
	flags, id := be.Uint32(tfhd)&0xffffff, int(be.Uint32(tfhd[4:]))
	i := r.index(id)
	var def run
	if i >= 0 {
		t := r.parsed[i]
		def.dur, def.size, def.sflags = t.defDuration, t.defSize, t.defFlags
	}
	p := tfhd[8:]
	base, explicit := previous, false
	if flags&0x20000 != 0 { // default-base-is-moof
		base = moof
	}
	if flags&1 != 0 {
		if len(p) < 8 {
			return previous
		}
		base, explicit, p = int64(be.Uint64(p)), true, p[8:]
	}
	for _, f := range [...]struct {
		bit uint32
		v   *uint32
	}{{2, nil}, {8, &def.dur}, {0x10, &def.size}, {0x20, &def.sflags}} {
		if flags&f.bit == 0 {
			continue
		}
		if len(p) < 4 {
			return previous
		}
		if f.v != nil {
			*f.v = be.Uint32(p)
		}
		p = p[4:]
	}
	if explicit && (base < 0 || base > maxTime) {
		base = -1
	}
	var dts int64
	if i >= 0 {
		dts = r.dts[i]
	}
	if p := child(traf, "tfdt"); len(p) >= 8 {
		v, ok := uint64(be.Uint32(p[4:])), true
		if p[0] == 1 {
			if ok = len(p) >= 12; ok {
				v = be.Uint64(p[4:])
			}
		}
		if ok && v < maxTime {
			dts = int64(v)
		}
	}
	end := base
	for b := (boxes{data: traf}); ; {
		typ, trun, _, ok := b.next()
		if !ok {
			break
		}
		if typ != "trun" || len(trun) < 8 {
			continue
		}
		x := def
		x.flags, x.count, x.next = be.Uint32(trun)&0xffffff, be.Uint32(trun[4:]), -1
		p := trun[8:]
		x.off = end
		if x.flags&1 != 0 {
			if len(p) < 4 {
				continue
			}
			if base >= 0 {
				x.off = base + int64(int32(be.Uint32(p)))
			}
			p = p[4:]
		}
		if x.flags&4 != 0 {
			if len(p) < 4 {
				continue
			}
			x.first, p = be.Uint32(p), p[4:]
		}
		// A sample count is only as good as the entries that are there; runs
		// without entries are bounded by the file and the sample limit.
		if x.layout(); x.stride > 0 {
			x.count = uint32(min(int64(x.count), int64(len(p)/int(x.stride))))
			x.entries = p
		} else {
			x.count = uint32(min(int64(x.count), r.src.Size(), int64(r.limits.MaxSamples)+1, 1<<31))
		}
		x.dts = dts
		if x.off < 0 || x.off > maxTime {
			x.off = -1
		}
		var bytes, ticks int64
		if x.flags&0x300 == 0 {
			bytes, ticks = product(x.count, x.size), product(x.count, x.dur)
		} else {
			for j := range x.count {
				d, s, _, _ := x.entry(j)
				bytes, ticks = min(bytes+int64(s), maxTime), min(ticks+int64(d), maxTime)
			}
		}
		if x.off >= 0 {
			end = min(x.off+bytes, maxTime)
		}
		dts = min(dts+ticks, maxTime)
		if i < 0 || x.count == 0 {
			continue
		}
		r.runs = append(r.runs, x)
		if last := r.tail[i]; last >= 0 {
			r.runs[last].next = len(r.runs) - 1
		} else {
			r.lanes[i].run = len(r.runs) - 1
		}
		r.tail[i] = len(r.runs) - 1
	}
	if i >= 0 {
		r.dts[i] = dts
	}
	if end < 0 {
		return previous
	}
	return end
}

func product(n, v uint32) int64 {
	if v != 0 && uint64(n) > maxTime/uint64(v) {
		return maxTime
	}
	return int64(n) * int64(v)
}
