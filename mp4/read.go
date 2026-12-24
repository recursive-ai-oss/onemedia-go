package mp4

import (
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"recursiveai.org/go/onemedia/container"
	"recursiveai.org/go/onemedia/internal/codecconf"
)

// segment maps the media time interval [start, end) to the presentation:
// presentation time is media time plus shift.
type segment struct{ start, end, shift int64 }

// segment returns the segment for a sample composed at cts: the first that has
// not ended by then, or the last.
func (t *track) segment(cts int64) segment {
	lo, hi := 0, len(t.segments)-1
	for lo < hi {
		if mid := int(uint(lo+hi) >> 1); t.segments[mid].end > cts {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	return t.segments[lo]
}

// lane is the reading position of one track: in its sample table, or in the
// runs of the current fragment. Copying it saves the position.
type lane struct {
	tab     tableCursor
	inTable bool
	run     int    // current run, or -1
	i       uint32 // sample within the run
	off, at int64  // of that sample: offset and decoding time
	seen    int64  // samples of the track passed so far
	peek    sample
	have    bool // peek is the next sample
	end     bool // nothing more here
}

// position is where reading stands.
type position struct {
	lanes     []lane
	tail      []int   // last run of each track, while parsing a fragment
	dts       []int64 // decoding time after the current fragment
	startDTS  []int64 // and before it
	pending   []*point
	nextBox   int64 // where to look for the next fragment
	fragment  int64 // offset of the current one; -1 in the sample tables
	fragments int   // loaded since the last rewind
	spent     int64 // bytes of samples passed since the last seek
	err       error // returned until a Seek

	skip    []bool // tracks not selected
	preroll []struct{ packets, frames int }
}

// rewind returns to the first sample of every track.
func (r *Reader) rewind() {
	n := len(r.tracks)
	if r.lanes == nil {
		r.lanes, r.tail, r.pending = make([]lane, n), make([]int, n), make([]*point, n)
		r.dts, r.startDTS = make([]int64, n), make([]int64, n)
		r.skip, r.preroll = make([]bool, n), make([]struct{ packets, frames int }, n)
	}
	for i := range r.lanes {
		r.lanes[i] = lane{tab: r.parsed[i].table.start(), inTable: true, run: -1}
		r.dts[i], r.startDTS[i], r.pending[i] = 0, 0, nil
		// The tables' samples come before any fragment's.
		if r.fragmented {
			r.dts[i] = r.parsed[i].table.duration()
		}
	}
	r.nextBox, r.fragment, r.fragments = r.moovEnd, -1, 0
	r.spent, r.err, r.sought = 0, nil, false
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

// peek makes the next sample of track i ready, and reports whether there is
// one in the current tables or fragment.
func (r *Reader) peek(i int) bool {
	l := &r.lanes[i]
	if l.have || l.end {
		return l.have
	}
	if l.inTable {
		l.have = l.tab.next(&r.parsed[i].table, r.src.Size(), &l.peek)
	} else {
		l.have = r.nextInRuns(l)
	}
	l.end = !l.have
	return l.have
}

func (r *Reader) nextInRuns(l *lane) bool {
	size := r.src.Size()
	for l.run >= 0 {
		x := &r.runs[l.run]
		if l.i >= x.count {
			l.run, l.i = x.next, 0
			continue
		}
		if l.i == 0 {
			l.off, l.at = x.off, x.dts
		}
		dur, n, flags, cto := x.entry(l.i)
		if l.off < 0 || int64(n) > size || l.off > size-int64(n) {
			l.i = x.count // the rest of the run lies further out still
			continue
		}
		// Bit 16 of the sample flags is sample_is_non_sync_sample.
		l.peek = sample{off: l.off, size: int64(n), dts: l.at, dur: int64(dur), cto: int64(int32(cto)), key: flags&0x10000 == 0}
		l.off += int64(n)
		l.at = min(l.at+int64(dur), maxTime)
		l.i++
		return true
	}
	return false
}

// charge counts a sample against the limits: samples that do not share data
// cannot add up to more than the file holds.
func (r *Reader) charge(spent *int64, s *sample) error {
	*spent += max(s.size, 1)
	if *spent > r.src.Size()+1<<16 || *spent < 0 {
		return formatError(s.off, "samples add up to more than the file holds")
	}
	return nil
}

func (r *Reader) sampleLimit(seen int64, off int64) error {
	if seen >= int64(r.limits.MaxSamples) {
		return limitError(off, "more samples in a track than MaxSamples")
	}
	return nil
}

func sticky(err error) bool {
	return errors.Is(err, container.ErrFormat) || errors.Is(err, container.ErrLimit)
}

// ReadPacket fills p with the next packet in file order.
func (r *Reader) ReadPacket(p *container.Packet) error {
	if r.err != nil {
		return r.err
	}
	// The sum of the samples is held against the size, so check it first.
	if err := r.confirmSize(); err != nil {
		return err
	}
	for {
		best := -1
		for i := range r.lanes {
			if r.selected(i) && r.peek(i) && (best < 0 || r.lanes[i].peek.off < r.lanes[best].peek.off) {
				best = i
			}
		}
		if best < 0 {
			if !r.anySelected() {
				return io.EOF
			}
			if err := r.nextFragment(); err != nil {
				if sticky(err) {
					r.err = err
				}
				return err
			}
			continue
		}
		l := &r.lanes[best]
		s := &l.peek
		spent := r.spent
		err := r.sampleLimit(l.seen, s.off)
		if err == nil {
			err = r.charge(&spent, s)
		}
		if err != nil {
			r.err = err
			return err
		}
		data, err := r.win.Append(p.Data[:0], s.off, s.size, int64(r.limits.MaxPacketBytes))
		switch {
		case errors.Is(err, io.ErrUnexpectedEOF):
			// The file is shorter than it was said to be.
			l.have, l.end = false, true
			continue
		case errors.Is(err, container.ErrLimit):
			r.err = limitError(s.off, "packet larger than MaxPacketBytes")
			return r.err
		case err != nil:
			p.Data = data
			return fmt.Errorf("mp4: reading a packet: %w", err)
		}
		r.fill(best, s, data, p)
		r.spent = spent
		l.have = false
		l.seen++
		return nil
	}
}

func (r *Reader) anySelected() bool {
	for i := range r.lanes {
		if r.selected(i) {
			return true
		}
	}
	return false
}

// fill describes the sample s of track i in p.
func (r *Reader) fill(i int, s *sample, data []byte, p *container.Packet) {
	t, ct := r.parsed[i], &r.tracks[i]
	cts := s.dts + s.cto
	seg := t.segment(cts)
	*p = container.Packet{Track: t.id, Data: data, PTS: cts + seg.shift, DTS: s.dts + seg.shift,
		Duration: s.dur, Key: s.key, Offset: s.off}
	lo, hi := max(cts, seg.start), min(cts+s.dur, seg.end)
	outside := cts < seg.start || cts >= seg.end
	if s.dur > 0 {
		tolerance := int64(0)
		if ct.Kind == container.KindVideo {
			tolerance = t.tolerance
		}
		outside = hi-lo <= tolerance
	}
	switch ct.Kind {
	case container.KindVideo:
		p.Discard = outside
	case container.KindAudio:
		if rate := ct.Audio.SampleRate; rate > 0 {
			frames := func(ticks int64) int64 {
				// The usual timescale of sound is its sample rate.
				if uint32(rate) == t.timescale {
					return min(max(ticks, 0), maxTime)
				}
				return scale(uint64(max(ticks, 0)), t.timescale, uint32(rate))
			}
			stored := frames(s.dur)
			decoded := stored
			// A last sample shorter than the codec's frame is how the end of
			// the audio is marked.
			if s.last && (t.trimmed || t.opus) {
				full := int64(t.frame)
				if t.opus {
					full = int64(codecconf.OpusPacketFrames(data))
				}
				decoded = max(decoded, full)
			}
			var start, end int64
			if outside {
				start = decoded
			} else {
				start = min(frames(lo-cts), decoded)
				if hi < cts+s.dur || decoded > stored {
					end = max(min(decoded-frames(hi-cts), decoded-start), 0)
				}
			}
			p.SkipStart, p.SkipEnd = int(min(start, math.MaxInt32)), int(min(end, math.MaxInt32))
		}
	}
	if r.sought && (ct.Kind == container.KindVideo || ct.Kind == container.KindAudio) {
		if p.Duration > 0 {
			p.Discard = p.Discard || ct.Timebase.Duration(p.PTS+p.Duration) <= r.target
		} else {
			p.Discard = p.Discard || ct.Timebase.Duration(p.PTS) < r.target
		}
	}
}

// point is a sample to resume at.
type point struct {
	ok       bool
	fragment int64
	lane     lane    // before the sample
	dts      []int64 // at the start of the fragment
}

// scan passes the samples of every selected track in turn, from the start,
// until each is beyond t or ends. visit gets each sample with the means to save
// its place in a point, whose array it reuses.
func (r *Reader) scan(t time.Duration, visit func(i int, ordinal int64, s *sample, pts time.Duration, save func(*point))) error {
	r.rewind()
	passed := make([]bool, len(r.lanes))
	var spent int64
	var before lane
	save := func(p *point) {
		*p = point{true, r.fragment, before, append(p.dts[:0], r.startDTS...)}
	}
	for {
		for i := range r.lanes {
			if !r.selected(i) {
				continue
			}
			tr, ct := r.parsed[i], &r.tracks[i]
			for !passed[i] {
				before = r.lanes[i]
				if !r.peek(i) {
					break
				}
				l := &r.lanes[i]
				s := &l.peek
				if r.sampleLimit(l.seen, s.off) != nil || r.charge(&spent, s) != nil {
					return nil // reading from here meets the same limit
				}
				cts := s.dts + s.cto
				seg := tr.segment(cts)
				visit(i, l.seen, s, ct.Timebase.Duration(cts+seg.shift), save)
				l.have = false
				l.seen++
				// No later sample can be composed before this.
				margin := tr.table.negative
				if !l.inTable {
					margin = 10 * int64(tr.timescale)
				}
				floor := s.dts - margin
				passed[i] = ct.Timebase.Duration(floor+tr.segment(floor).shift) > t
			}
		}
		more := false
		for i := range r.lanes {
			more = more || r.selected(i) && !passed[i]
		}
		if !more {
			return nil
		}
		if err := r.nextFragment(); err != nil {
			if err == io.EOF || sticky(err) {
				return nil
			}
			return err
		}
	}
}

// Seek moves so that the presentation can resume at t.
func (r *Reader) Seek(t time.Duration) error {
	if t < 0 {
		r.rewind()
		return nil
	}
	if err := r.confirmSize(); err != nil {
		return err
	}
	type state struct {
		from           point
		holding, early int64 // ordinals of the packet holding t and of the frames pre-roll
	}
	states := make([]state, len(r.lanes))
	err := r.scan(t, func(i int, ordinal int64, s *sample, pts time.Duration, save func(*point)) {
		st, ct := &states[i], &r.tracks[i]
		early := t
		if n := r.preroll[i].frames; n > 0 && ct.Audio.SampleRate > 0 {
			early -= container.Rational{Num: 1, Den: int64(ct.Audio.SampleRate)}.Duration(int64(n))
		}
		if pts <= t {
			st.holding = ordinal
		}
		if pts <= early {
			st.early = ordinal
		}
		switch {
		case !st.from.ok:
			save(&st.from) // where to start when nothing better turns up
		case ct.Kind == container.KindVideo:
			if s.key && pts <= t {
				save(&st.from)
			}
		case pts <= early:
			save(&st.from)
		}
	})
	if err != nil {
		return err
	}
	// A pre-roll in packets counts back from the holding packet, which is known
	// only now.
	again := false
	for i := range states {
		if r.preroll[i].packets > 0 {
			states[i].early = max(min(states[i].early, states[i].holding-int64(r.preroll[i].packets)), 0)
			again = true
		}
	}
	if again {
		err := r.scan(t, func(i int, ordinal int64, _ *sample, _ time.Duration, save func(*point)) {
			if r.preroll[i].packets > 0 && ordinal == states[i].early {
				save(&states[i].from)
			}
		})
		if err != nil {
			return err
		}
	}

	r.rewind()
	var first *point
	for i := range states {
		if from := &states[i].from; from.ok && (first == nil || from.fragment < first.fragment) {
			first = from
		}
	}
	r.target, r.sought = t, true
	if first == nil {
		return nil
	}
	if first.fragment >= 0 {
		for i := range r.lanes {
			r.lanes[i] = lane{run: -1}
		}
		copy(r.dts, first.dts)
		r.nextBox = first.fragment
	}
	for i := range states {
		switch from := &states[i].from; {
		case !from.ok:
		case from.fragment == first.fragment && first.fragment < 0:
			r.lanes[i] = from.lane
		default:
			r.pending[i] = from
			if first.fragment < 0 {
				r.lanes[i] = lane{run: -1, end: true}
			}
		}
	}
	return nil
}
