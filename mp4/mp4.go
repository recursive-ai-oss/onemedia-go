package mp4

import (
	"errors"
	"fmt"
	"io"
	"iter"
	"math"
	"time"

	"recursiveai.org/go/onemedia/container"
	"recursiveai.org/go/onemedia/internal/options"
	"recursiveai.org/go/onemedia/internal/source"
)

// Reader reads one MP4 or QuickTime file. It implements [container.Demuxer],
// which documents the behaviour of its methods. Make one with [Open].
type Reader struct {
	src    source.Source
	win    *source.Window
	limits container.Limits

	tracks         []container.Track
	parsed         []*track
	movieTimescale uint32
	fragmented     bool
	duration       time.Duration // from mehd, for fragmented files
	moovEnd        int64
	confirmed      bool // the size has been checked against the reader

	position
	moof   []byte // the current fragment's boxes
	runs   []run  // and its track runs
	target time.Duration
	sought bool // target applies
}

var _ container.Demuxer = (*Reader)(nil)

// readAhead is the most read in one call when packets are read in turn.
// Beyond what is asked for, no more than readAheadShare times the bytes handed
// out are read, so that scattered samples cost what they hold and not a full
// read each.
const (
	readAhead      = 32 << 10
	readAheadShare = 8
)

func newWindow(src source.Source) *source.Window { return source.NewWindow(src, 512) }

// Sniff reports whether head, the start of a file, begins an MP4 or QuickTime
// file.
func Sniff(head []byte) bool {
	if len(head) < 8 {
		return false
	}
	if size := be.Uint32(head); size != 0 && size != 1 && size < 8 {
		return false
	}
	switch string(head[4:8]) {
	case "ftyp", "styp", "moov", "mdat", "moof", "free", "skip", "wide", "pnot", "sidx":
		return true
	}
	return false
}

// header is the header of a top-level box.
type header struct {
	typ       string
	off, body int64 // the box and its payload
	end       int64 // past the box; beyond the file when truncated
}

// header reads the box header at off. io.EOF stands for the end of the file,
// including one too short or too damaged to hold another box.
func (r *Reader) header(off int64) (h header, err error) {
	b, err := r.win.Bytes(off, 8)
	if err != nil {
		return h, endOfFile(err)
	}
	size := uint64(be.Uint32(b))
	h = header{typ: fourCC(b[4:8]), off: off, body: off + 8}
	switch size {
	case 0:
		h.end = r.src.Size()
		return h, nil
	case 1:
		if b, err = r.win.Bytes(off, 16); err != nil {
			return h, endOfFile(err)
		}
		size, h.body = be.Uint64(b[8:]), off+16
	}
	if size < uint64(h.body-off) {
		return h, io.EOF
	}
	h.end = math.MaxInt64
	if size <= uint64(math.MaxInt64-off) {
		h.end = off + int64(size)
	}
	return h, nil
}

func endOfFile(err error) error {
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return io.EOF
	}
	return fmt.Errorf("mp4: %w", err)
}

// Open reads the structure of the size bytes in ra: the moov box and the
// headers of the boxes before it. No media is read. The Reader uses ra until it
// is discarded and never closes it.
//
// A file without a usable moov box gives an error wrapping
// [container.ErrFormat]; a moov larger than MaxHeaderBytes or with more than
// MaxTracks tracks one wrapping [container.ErrLimit]; a compressed moov one
// wrapping errors.ErrUnsupported.
func Open(ra io.ReaderAt, size int64, opts ...container.Option) (*Reader, error) {
	src, err := source.New(ra, size)
	if err != nil {
		return nil, err
	}
	r := &Reader{src: src, win: newWindow(src), limits: options.Limits(opts)}
	for off := int64(0); ; {
		h, err := r.header(off)
		if err == io.EOF {
			return nil, formatError(off, "no moov box")
		}
		if err != nil {
			return nil, err
		}
		if h.typ != "moov" {
			off = h.end
			continue
		}
		moov, err := r.load(nil, h)
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, formatError(off, "the moov box is cut short")
		}
		if err != nil {
			return nil, err
		}
		r.moovEnd = h.end
		if err := r.parseMoov(moov, h.body); err != nil {
			return nil, err
		}
		r.rewind()
		// Only now: opening reads structure, not media.
		r.win.ReadAhead(readAhead)
		r.win.Earn(readAheadShare)
		return r, nil
	}
}

// load reads the payload of a box into buf, reusing it.
func (r *Reader) load(buf []byte, h header) ([]byte, error) {
	maxBytes := int64(r.limits.MaxHeaderBytes)
	if h.end-h.body > maxBytes {
		return buf, &container.Error{Offset: h.off, Reason: h.typ + " box larger than MaxHeaderBytes", Err: container.ErrLimit}
	}
	buf, err := r.win.Append(buf[:0], h.body, h.end-h.body, maxBytes)
	if err != nil {
		return buf, fmt.Errorf("mp4: reading the %s box: %w", h.typ, err)
	}
	return buf, nil
}

func formatError(off int64, detail string) error {
	return &container.Error{Offset: off, Reason: "mp4: " + detail, Err: container.ErrFormat}
}

func limitError(off int64, detail string) error {
	return &container.Error{Offset: off, Reason: "mp4: " + detail, Err: container.ErrLimit}
}

// Tracks returns the tracks of the file.
func (r *Reader) Tracks() []container.Track { return r.tracks }

// Duration returns the length of the longest track, or for a fragmented file
// the length its movie extends header gives.
func (r *Reader) Duration() (time.Duration, bool) {
	if r.fragmented {
		return r.duration, r.duration > 0
	}
	var d time.Duration
	for i := range r.tracks {
		d = max(d, r.tracks[i].Timebase.Duration(r.tracks[i].Duration))
	}
	return d, d > 0 && d < math.MaxInt64/2
}

// Edit is one entry of a track's edit list, as stored.
type Edit struct {
	// SegmentDuration is in the movie's timescale.
	SegmentDuration uint64
	// MediaTime is in the track's timescale; -1 marks an empty edit.
	MediaTime int64
	// Rate is a 16.16 fixed point number; 0 holds one frame.
	Rate int32
}

// Edits returns the edit list of the track with the given ID, nil when it has
// none, and the movie's timescale in ticks a second.
func (r *Reader) Edits(id int) (edits []Edit, movieTimescale uint32) {
	if i := r.index(id); i >= 0 {
		elst := r.parsed[i].elst
		for j, n := 0, elst.count(); j < n; j++ {
			edits = append(edits, elst.at(j))
		}
	}
	return edits, r.movieTimescale
}

// Sample is one entry of a track's sample table, in the track's media time:
// no edit list is applied.
type Sample struct {
	Offset, Size int64
	// DTS and Duration are in ticks of the track's Timebase; the composition
	// time is DTS+CompositionOffset.
	DTS, Duration, CompositionOffset int64
	Sync                             bool
}

// Samples returns the samples that the moov box's tables list for the track
// with the given ID, leaving out any that lie outside the file. Samples in movie
// fragments are not included. The sequence ends early where the samples add up
// to more than the file holds or number more than MaxSamples.
func (r *Reader) Samples(id int) iter.Seq[Sample] {
	return func(yield func(Sample) bool) {
		i := r.index(id)
		if i < 0 || r.confirmSize() != nil {
			return
		}
		c := r.parsed[i].table.start()
		var spent, n int64
		for ; ; n++ {
			var s sample
			if !c.next(&r.parsed[i].table, r.src.Size(), &s) || r.sampleLimit(n, s.off) != nil || r.charge(&spent, &s) != nil {
				return
			}
			if !yield(Sample{s.off, s.size, s.dts, s.dur, s.cto, s.key}) {
				return
			}
		}
	}
}

// confirmSize checks once, before walking tables without reading what they
// point at, that the file is as long as Open was told.
func (r *Reader) confirmSize() error {
	if r.confirmed {
		return nil
	}
	src, err := r.src.Confirm()
	if err != nil {
		return fmt.Errorf("mp4: %w", err)
	}
	if src.Size() < r.src.Size() {
		r.src, r.win = src, newWindow(src)
		r.win.ReadAhead(readAhead)
		r.win.Earn(readAheadShare)
	}
	r.confirmed = true
	return nil
}

func (r *Reader) index(id int) int {
	for i := range r.tracks {
		if r.tracks[i].ID == id {
			return i
		}
	}
	return -1
}
