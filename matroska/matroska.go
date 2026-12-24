package matroska

import (
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"time"

	"recursiveai.org/go/onemedia/container"
	"recursiveai.org/go/onemedia/internal/options"
	"recursiveai.org/go/onemedia/internal/source"
)

// Reader reads one Matroska or WebM file. It implements [container.Demuxer],
// which documents the behaviour of its methods. Make one with [Open].
type Reader struct {
	src    source.Source
	win    *source.Window
	limits container.Limits

	tracks []container.Track
	parsed []*track

	segStart, segEnd int64 // the Segment's data, cut to the file
	first            int64 // the first cluster, or segEnd
	scale            int64 // nanoseconds in a tick of the Segment (TimestampScale)
	duration         time.Duration
	cuesAt           int64 // the Cues element, 0 when none is known
	cues             []cue
	cuesDone         bool
	maxDelay         int64  // the largest codec delay, in nanoseconds
	search           []byte // the last bytes searched for a cluster,
	searchAt         int64  // read from here,
	searchLen        int    // this many of them
	covered          int64  // bytes the current Seek has searched and scanned
	scanned          int64  // and those of its last scan alone

	cur     cursor
	blk     block
	seen    []int   // packets of each track since the last Seek or the start
	from    []place // where each track resumes after a Seek
	skip    []bool  // tracks not selected
	preroll []struct{ packets, frames int }
	target  time.Duration
	sought  bool  // target applies
	err     error // returned until a Seek
}

var _ container.Demuxer = (*Reader)(nil)

// Sniff reports whether head, the start of a file, begins a Matroska or WebM
// file: an EBML header whose DocType, if head holds it, is one of the two.
func Sniff(head []byte) bool {
	if len(head) < 5 || be.Uint32(head) != idEBML {
		return false
	}
	size, n := sizeValue(head[4:])
	if n == 0 || size < 0 {
		return false
	}
	body := head[4+n:]
	if size < int64(len(body)) {
		body = body[:size]
	}
	for {
		id, p, rest, ok := next(body)
		if !ok {
			return true // the DocType defaults to "matroska"
		}
		if id == idDocType {
			return knownDocType(p)
		}
		body = rest
	}
}

func knownDocType(p []byte) bool {
	s := cString(p)
	return s == "" || s == "matroska" || s == "webm"
}

// element is the header of an element in the file.
type element struct {
	id        uint32
	off, data int64
	// end is past the element. It is unknownSize for an element of unknown
	// size, and may lie beyond the file.
	end int64
}

var (
	errShort  = errors.New("matroska: element cut short")
	errDamage = errors.New("matroska: not an element")
)

// bytesAt is Window.Bytes with a short file as errShort.
func (r *Reader) bytesAt(off int64, n int) ([]byte, error) {
	b, err := r.win.Bytes(off, n)
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, errShort
	}
	if err != nil {
		return nil, fmt.Errorf("matroska: %w", err)
	}
	return b, nil
}

// element reads the element header at off, which must end by limit. The errors
// are errShort, errDamage and those of the underlying reader.
func (r *Reader) element(off, limit int64) (element, error) {
	// An ID of at most four bytes and a size of at most eight.
	h, readErr := r.win.Peek(off, 12)
	if int64(len(h)) > limit-off {
		h = h[:max(limit-off, 0)]
	}
	// short says why the header's first k bytes are not there.
	short := func(k int) error {
		if int64(k) > limit-off || errors.Is(readErr, io.ErrUnexpectedEOF) {
			return errShort
		}
		return fmt.Errorf("matroska: %w", readErr)
	}
	if len(h) < 2 {
		return element{}, short(2)
	}
	if h[0] < 0x10 {
		return element{}, errDamage // an ID is at most four bytes
	}
	idLen := bits.LeadingZeros8(h[0]) + 1
	if len(h) < idLen+1 {
		return element{}, short(idLen + 1)
	}
	if h[idLen] == 0 {
		return element{}, errDamage
	}
	n := idLen + bits.LeadingZeros8(h[idLen]) + 1
	if len(h) < n {
		return element{}, short(n)
	}
	e := element{off: off, data: off + int64(n), end: unknownSize}
	for _, c := range h[:idLen] {
		e.id = e.id<<8 | uint32(c)
	}
	if size, _ := sizeValue(h[idLen:n]); size != unknownSize {
		e.end = math.MaxInt64
		if size <= math.MaxInt64-e.data {
			e.end = e.data + size
		}
	}
	return e, nil
}

// load reads the payload of e, as far as the file and limit go, into memory.
func (r *Reader) load(e element, limit int64) ([]byte, error) {
	end := min(e.end, limit)
	maxBytes := int64(r.limits.MaxHeaderBytes)
	if end-e.data > maxBytes {
		return nil, limitError(e.off, "header element larger than MaxHeaderBytes")
	}
	b, err := r.src.Append(nil, e.data, max(end-e.data, 0), maxBytes)
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, formatError(e.off, "header element cut short")
	}
	if err != nil {
		return nil, fmt.Errorf("matroska: reading a header element: %w", err)
	}
	return b, nil
}

func formatError(off int64, detail string) error {
	return &container.Error{Offset: off, Reason: "matroska: " + detail, Err: container.ErrFormat}
}

func limitError(off int64, detail string) error {
	return &container.Error{Offset: off, Reason: "matroska: " + detail, Err: container.ErrLimit}
}

// Open reads the structure of the size bytes in ra: the EBML header and the
// Segment's elements up to the first cluster, following the seek head to any
// that lie further on. No media is read, except the first keyframe of a VP9
// track that has no codec configuration. The Reader uses ra until it is
// discarded and never closes it.
//
// A file without usable tracks gives an error wrapping [container.ErrFormat],
// more than MaxTracks tracks or a header element larger than MaxHeaderBytes one
// wrapping [container.ErrLimit], and an EBML or document version that is too new
// one wrapping errors.ErrUnsupported.
func Open(ra io.ReaderAt, size int64, opts ...container.Option) (*Reader, error) {
	src, err := source.New(ra, size)
	if err != nil {
		return nil, err
	}
	r := &Reader{src: src, win: source.NewWindow(src, 512), limits: options.Limits(opts), scale: 1e6}
	if err := r.open(); err != nil {
		switch {
		case errors.Is(err, errShort):
			return nil, formatError(0, "the file ends inside its headers")
		case errors.Is(err, errDamage):
			return nil, formatError(0, "damaged headers")
		}
		return nil, err
	}
	n := len(r.tracks)
	r.seen, r.from, r.skip = make([]int, n), make([]place, n), make([]bool, n)
	r.preroll = make([]struct{ packets, frames int }, n)
	r.rewind()
	// Only now: opening reads structure, not media.
	r.win.ReadAhead(32 << 10)
	return r, nil
}

func (r *Reader) open() error {
	size := r.src.Size()
	head, err := r.element(0, size)
	if err != nil {
		return err
	}
	if head.id != idEBML || head.end == unknownSize || head.end > size {
		return formatError(0, "no EBML header")
	}
	b, err := r.load(head, size)
	if err != nil {
		return err
	}
	if uintValue(find(b, idEBMLReadVersion), 1) > 1 || uintValue(find(b, idEBMLMaxIDLength), 4) > 4 ||
		uintValue(find(b, idEBMLMaxSizeLength), 8) > 8 || uintValue(find(b, idDocTypeReadVersion), 1) > 5 ||
		!knownDocType(find(b, idDocType)) {
		return fmt.Errorf("matroska: EBML document of an unknown kind or version: %w", errors.ErrUnsupported)
	}

	// The Segment follows, possibly after padding.
	var seg element
	for off := head.end; ; off = seg.end {
		if seg, err = r.element(off, size); err != nil {
			return err
		}
		if seg.id == idSegment {
			break
		}
		if seg.end == unknownSize {
			return formatError(off, "no Segment")
		}
	}
	r.segStart, r.segEnd = seg.data, size
	if seg.end != unknownSize {
		r.segEnd = min(seg.end, size)
	}
	return r.parseSegment()
}

// parseSegment walks the children of the Segment up to the first cluster.
func (r *Reader) parseSegment() error {
	var info, tracks element
	var heads []element // seek heads still to read
	seekHeads := 0
	// note keeps the first of each element that matters.
	note := func(e element) {
		switch {
		case e.id == idInfo && info.id == 0:
			info = e
		case e.id == idTracks && tracks.id == 0:
			tracks = e
		case e.id == idCues && r.cuesAt == 0:
			r.cuesAt = e.off
		case e.id == idSeekHead && seekHeads < 4:
			// A limit, so that seek heads pointing at each other end.
			seekHeads++
			heads = append(heads, e)
		}
	}
	r.first = r.segEnd
	off, children := r.segStart, 0
	// walk notes the Segment's children from off on. It stops at a cluster once
	// the tracks are known or, while seekHead allows, may be found by a seek
	// head.
	walk := func(seekHead bool) error {
		for off < r.segEnd {
			e, err := r.element(off, r.segEnd)
			if errors.Is(err, errShort) || errors.Is(err, errDamage) {
				break
			}
			if err != nil {
				return err
			}
			if e.id == idCluster {
				if r.first == r.segEnd {
					r.first = off
				}
				if tracks.id != 0 || seekHead && len(heads) > 0 {
					break
				}
			}
			note(e)
			if e.end == unknownSize || e.end > r.segEnd {
				break
			}
			off = e.end
			if children++; children > r.limits.MaxFragments {
				return limitError(off, "too many elements before the tracks")
			}
		}
		return nil
	}
	if err := walk(true); err != nil {
		return err
	}

	// Follow the seek heads to what has not been met.
	for i := 0; i < len(heads); i++ {
		if heads[i].end == unknownSize {
			continue
		}
		b, err := r.load(heads[i], r.segEnd)
		if errors.Is(err, container.ErrFormat) {
			continue
		}
		if err != nil {
			return err
		}
		for n := 0; n < 64; {
			id, p, rest, ok := next(b)
			if !ok {
				break
			}
			b = rest
			if id != idSeek {
				continue
			}
			n++
			want := uint32(uintValue(find(p, idSeekID), 0))
			pos := uintValue(find(p, idSeekPos), math.MaxUint64)
			if want != idInfo && want != idTracks && want != idCues && want != idSeekHead ||
				pos >= uint64(r.segEnd-r.segStart) {
				continue
			}
			e, err := r.element(r.segStart+int64(pos), r.segEnd)
			if errors.Is(err, errShort) || errors.Is(err, errDamage) || err == nil && e.id != want {
				continue
			}
			if err != nil {
				return err
			}
			if want == idSeekHead && e.off == heads[i].off {
				continue
			}
			note(e)
		}
	}

	if tracks.id == 0 {
		// The seek heads did not lead to them.
		if err := walk(false); err != nil {
			return err
		}
	}
	if info.id != 0 && info.end != unknownSize {
		b, err := r.load(info, r.segEnd)
		if err != nil {
			return err
		}
		if s := uintValue(find(b, idScale), 1e6); s > 0 && s <= 1e12 {
			r.scale = int64(s)
		}
		if d := floatValue(find(b, idDuration), 0) * float64(r.scale); d > 0 && d < math.MaxInt64/2 {
			r.duration = time.Duration(math.Round(d))
		}
	}
	if tracks.id == 0 || tracks.end == unknownSize {
		return formatError(r.segStart, "no Tracks element")
	}
	b, err := r.load(tracks, r.segEnd)
	if err != nil {
		return err
	}
	return r.parseTracks(b, tracks.off)
}

// Tracks returns the tracks of the file.
func (r *Reader) Tracks() []container.Track { return r.tracks }

// Duration returns the Segment's Duration, and false when it states none.
func (r *Reader) Duration() (time.Duration, bool) { return r.duration, r.duration > 0 }

func (r *Reader) index(id int) int {
	for i := range r.tracks {
		if r.tracks[i].ID == id {
			return i
		}
	}
	return -1
}
