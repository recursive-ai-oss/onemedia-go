package matroska

import (
	"cmp"
	"errors"
	"io"
	"slices"
	"sort"
	"time"

	"recursiveai.org/go/onemedia/container"
)

// Cue is one entry of the cue index, as stored.
type Cue struct {
	// Track is the track number the entry is for.
	Track int
	// Time is the block time it names, without any codec delay.
	Time time.Duration
	// Offset is the position in the file of the cluster it points at.
	Offset int64
}

// Cues returns the cue index in order of time: the video tracks' entries when
// any video track has some, else every track's, with runs that point at one
// cluster reduced to the first. It is nil when the file has no usable index.
// Cues are read on first use; only a failure of the underlying reader is an
// error. The result must not be modified.
func (r *Reader) Cues() ([]Cue, error) {
	if err := r.loadCues(); err != nil {
		return nil, err
	}
	var out []Cue
	for _, c := range r.cues {
		out = append(out, Cue{c.track, time.Duration(c.ns), c.off})
	}
	return out, nil
}

type cue struct {
	ns, off int64
	track   int
}

func (r *Reader) loadCues() error {
	if r.cuesDone {
		return nil
	}
	if r.cuesAt == 0 {
		r.cuesDone = true
		return nil
	}
	e, err := r.element(r.cuesAt, r.segEnd)
	if errors.Is(err, errShort) || errors.Is(err, errDamage) || err == nil && (e.id != idCues || e.end == unknownSize) {
		r.cuesDone = true
		return nil
	}
	if err != nil {
		return err
	}
	b, err := r.load(e, r.segEnd)
	if sticky(err) {
		// An index that is too large or cut short is done without.
		r.cuesDone = true
		return nil
	}
	if err != nil {
		return err
	}
	var all []cue
	video := false
	for {
		id, point, rest, ok := next(b)
		if !ok {
			break
		}
		b = rest
		if id != idCuePoint {
			continue
		}
		ns := scaled(int64(min(uintValue(find(point, idCueTime), 0), maxTime)), r.scale)
		for {
			id, p, rest, ok := next(point)
			if !ok {
				break
			}
			point = rest
			if id != idCueTrackPositions {
				continue
			}
			i := r.index(int(min(uintValue(find(p, idCueTrack), 0), 1<<31)))
			pos := uintValue(find(p, idCueClusterPosition), 1<<63)
			if i < 0 || pos >= uint64(r.segEnd-r.segStart) {
				continue
			}
			if r.tracks[i].Kind == container.KindVideo {
				video = true
			}
			all = append(all, cue{ns, r.segStart + int64(pos), r.tracks[i].ID})
		}
	}
	if video {
		all = slices.DeleteFunc(all, func(c cue) bool { return r.tracks[r.index(c.track)].Kind != container.KindVideo })
	}
	slices.SortStableFunc(all, func(a, b cue) int { return cmp.Compare(a.ns, b.ns) })
	r.cues = slices.CompactFunc(all, func(a, b cue) bool { return a.off == b.off })
	r.cuesDone = true
	return nil
}

// A Seek that looks further and further back may search and scan about the size
// of the clusters before its last attempt, goBackFloor bytes aside. An attempt
// starts before the one it follows, so it is expected to scan at least as much:
// when that does not fit, the Seek reads from the first cluster at once. Its
// work so follows the size of the file however many places the cues or the
// cluster times suggest. Ordinary files stay well within it: there each attempt
// goes about twice as far back as the one before.
const goBackFloor = 64 << 10

// startAt returns a cluster from which to look for the packets at raw block
// time limit, and whether it is the first. Each attempt after the first goes
// further back.
func (r *Reader) startAt(limit int64, attempt int) (cursor, bool, error) {
	first := cursor{pos: r.first}
	if attempt > 40 || limit < 0 {
		return first, true, nil
	}
	if n := sort.Search(len(r.cues), func(i int) bool { return r.cues[i].ns > limit }); len(r.cues) > 0 {
		i := n - 1 - (1<<min(attempt, 30) - 1)
		if i < 0 {
			return first, true, nil
		}
		_, ok, err := r.clusterTime(r.cues[i].off)
		if err != nil {
			return first, false, err
		}
		if ok {
			return cursor{pos: r.cues[i].off}, r.cues[i].off <= r.first, nil
		}
		r.cues = nil // the index is wrong; search the clusters instead
	}
	if attempt > 0 {
		limit -= int64(time.Second) << (attempt - 1)
		if limit < 0 {
			return first, true, nil
		}
	}
	// Bisect the Segment for the last cluster at or before limit.
	lo, hi := r.first, r.segEnd
	for hi-lo > 4096 {
		mid := lo + (hi-lo)/2
		off, ns, err := r.findCluster(mid, hi)
		if err != nil {
			return first, false, err
		}
		if off >= 0 && ns <= limit {
			lo = off
		} else {
			hi = mid
		}
	}
	return cursor{pos: lo}, lo == r.first, nil
}

// mark is a frame and the cursor that reads it.
type mark struct {
	at  place
	cur cursor
	ok  bool
}

// seeking is what a scan has found for one track.
type seeking struct {
	first, best mark
	// recent holds the last packets starting at or before the target, as many
	// as the pre-roll in packets asks and one more.
	recent []mark
	oldest int // index in recent, once full
	passed bool
}

// scan reads the blocks from start and notes where each track would resume at
// t.
func (r *Reader) scan(start cursor, t time.Duration, states []seeking, required []bool) error {
	c := start
	defer func() {
		r.scanned = c.pos - start.pos
		r.covered += r.scanned
	}()
	var b block
	left := 0
	for _, need := range required {
		if need {
			left++
		}
	}
	// A block is at most 32768 ticks before its cluster's time.
	reach := scaled(1<<15, r.scale) + r.maxDelay
	for left > 0 {
		if err := r.nextBlock(&c, &b); err != nil {
			if err == io.EOF || sticky(err) {
				return nil // reading from here ends the same way
			}
			return err
		}
		if scaled(c.ts, r.scale)-reach > int64(t) {
			return nil
		}
		i := b.track
		if !r.selected(i) {
			continue
		}
		st, ct := &states[i], &r.tracks[i]
		here := c
		here.pos = b.off
		for b.next < b.n {
			f, err := r.current(&b)
			if err != nil {
				return err
			}
			m := mark{place{b.off, b.next}, here, true}
			pts := ct.Timebase.Duration(f.pts)
			if !st.first.ok {
				st.first = m
			}
			done := pts > t
			switch ct.Kind {
			case container.KindVideo:
				if b.key && pts <= t {
					st.best = m
				}
				done = done && (b.key || pts-t > keyframeSpan)
			case container.KindAudio:
				early := t
				if n := r.preroll[i].frames; n > 0 && ct.Audio.SampleRate > 0 {
					early -= container.Rational{Num: 1, Den: int64(ct.Audio.SampleRate)}.Duration(int64(n))
				}
				if pts <= early {
					st.best = m
				}
				if n := r.preroll[i].packets; n > 0 && pts <= t {
					if len(st.recent) <= n {
						st.recent = append(st.recent, m)
					} else {
						st.recent[st.oldest] = m
						st.oldest = (st.oldest + 1) % len(st.recent)
					}
				}
			default:
				if pts <= t {
					st.best = m
				}
			}
			if done && !st.passed {
				st.passed = true
				if required[i] {
					left--
				}
			}
			r.advance(&b, &f)
		}
	}
	return nil
}

// subtitleSpan is how far before the target a seek starts looking when a
// subtitle track is read along with video or audio.
const subtitleSpan = 10 * time.Second

// Seek moves so that the presentation can resume at t.
func (r *Reader) Seek(t time.Duration) error {
	if t < 0 {
		r.rewind()
		return nil
	}
	if err := r.loadCues(); err != nil {
		return err
	}
	n := len(r.tracks)
	required := make([]bool, n)
	media, subtitles := false, false
	for i := range r.tracks {
		if !r.selected(i) {
			continue
		}
		switch r.tracks[i].Kind {
		case container.KindVideo, container.KindAudio:
			required[i], media = true, true
		case container.KindSubtitle:
			subtitles = true
		}
	}
	if !media {
		for i := range required {
			required[i] = r.selected(i)
		}
	}
	// The block time that t comes to in the track with the most delay.
	limit := min(int64(t), maxTime) + r.maxDelay
	if media && subtitles {
		limit = max(limit-int64(subtitleSpan), 0)
	}

	states := make([]seeking, n)
	from := make([]mark, n)
	r.covered, r.scanned = 0, 0
	for attempt := 0; ; attempt++ {
		start, first := cursor{pos: r.first}, true
		if r.covered+r.scanned <= r.segEnd-r.first+goBackFloor {
			var err error
			if start, first, err = r.startAt(limit, attempt); err != nil {
				return err
			}
		}
		for i := range states {
			states[i] = seeking{recent: states[i].recent[:0]}
		}
		if err := r.scan(start, t, states, required); err != nil {
			return err
		}
		enough := true
		for i := range states {
			st := &states[i]
			from[i] = st.best
			if want := r.preroll[i].packets; want > 0 && r.tracks[i].Kind == container.KindAudio {
				// The oldest kept is the packet holding t less the pre-roll.
				switch {
				case len(st.recent) <= want:
					from[i] = mark{}
				case from[i].ok && st.recent[st.oldest].at.before(from[i].at):
					from[i] = st.recent[st.oldest]
				}
			}
			if required[i] && !from[i].ok {
				enough = false
			}
		}
		if enough || first {
			break
		}
	}

	r.rewind()
	r.target, r.sought = t, true
	var earliest mark
	for i := range from {
		if !from[i].ok && required[i] {
			from[i] = states[i].first
		}
		if from[i].ok && (!earliest.ok || from[i].at.before(earliest.at)) {
			earliest = from[i]
		}
	}
	if !earliest.ok {
		return nil
	}
	r.cur = earliest.cur
	r.cur.clusters = 0
	for i := range from {
		if from[i].ok {
			r.from[i] = from[i].at
		}
	}
	return nil
}
