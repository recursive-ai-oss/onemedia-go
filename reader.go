package onemedia

import (
	"errors"
	"fmt"
	"io"
	"time"

	"recursiveai.org/go/onemedia/container"
	"recursiveai.org/go/onemedia/internal/source"
)

// Reader reads the tracks and packets of one file. Make one with [Open]; the
// zero value is not usable. It is for one goroutine at a time, starts none of
// its own, and holds nothing that needs closing.
//
// Two or more Readers may read one io.ReaderAt at the same time, each on its own
// goroutine with its own [Reader.Select], if the io.ReaderAt allows parallel
// ReadAt calls, as its contract requires. That serves a file that stores all of
// one track after all of another.
type Reader struct {
	d container.Demuxer
}

// Open detects the container of the size bytes in r and reads its structure,
// not its media. The Reader uses r until it is discarded and never closes it;
// r must keep returning the same content.
//
// Content in no container the package reads, including an empty file, gives
// [ErrUnknownContainer]. A file that is recognised but too damaged to list its
// tracks gives an error wrapping [ErrFormat]. A nil r or a negative size is an
// error, and errors from r are returned wrapped.
func Open(r io.ReaderAt, size int64, opts ...Option) (*Reader, error) {
	src, err := source.New(r, size)
	if err != nil {
		return nil, err
	}
	head := make([]byte, min(size, container.SniffLen))
	// A file shorter than size says is offered as far as it goes.
	n, err := src.ReadAt(head, 0)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, fmt.Errorf("onemedia: reading the file header: %w", err)
	}
	for _, f := range formats {
		if f.sniff(head[:n]) {
			d, err := f.open(r, size, opts...)
			if err != nil {
				return nil, err
			}
			return &Reader{d}, nil
		}
	}
	return nil, ErrUnknownContainer
}

// Tracks returns every track in the file, including those whose packets cannot
// be read (see [Track].Err). The result is the same on every call and must not
// be modified.
func (r *Reader) Tracks() []Track { return r.d.Tracks() }

// Track returns the track with the given ID ([Track].ID, which is what
// [Packet].Track holds and is not an index into [Reader.Tracks]), and false
// when there is none.
func (r *Reader) Track(id int) (Track, bool) {
	for _, t := range r.d.Tracks() {
		if t.ID == id {
			return t, true
		}
	}
	return Track{}, false
}

// Duration returns the length of the presentation, and false when the file does
// not say and it cannot be found cheaply.
func (r *Reader) Duration() (time.Duration, bool) { return r.d.Duration() }

// Select limits ReadPacket to the tracks with these IDs ([Track].ID); with no
// IDs it selects every track again, which is also the initial state. Unknown
// IDs are ignored, so selecting only unknown ones reads nothing. Select before
// reading, or call Seek afterwards: until then, a track newly added part way
// through may resume from any position.
func (r *Reader) Select(ids ...int) { r.d.Select(ids...) }

// SetPreroll says how much the decoder of an audio track has to decode before
// the point it resumes at: a number of packets and a number of frames at
// [Audio].SampleRate, such as an audio decoder reports as its pre-roll. Every
// later [Reader.Seek] starts the track early enough that at least packets whole
// packets come before the packet holding the target (the last one starting at or
// before it), and at least frames frames come before the target. Where the track
// has less than that before the target, it starts at its first packet, priming
// included, and that holds for Seek(0) too. The default is none. IDs that are
// unknown or belong to a track that is not audio are ignored, and negative
// numbers count as zero.
func (r *Reader) SetPreroll(track, packets, frames int) { r.d.SetPreroll(track, packets, frames) }

// ReadPacket fills p with the next packet of the selected tracks, in the order
// the packets are stored in the file, which keeps each track in decoding order.
// It overwrites every field of p and reuses the array behind p.Data, so reading
// into one [Packet] does not allocate once that array is large enough. Reading
// packets in turn, it asks the io.ReaderAt for up to 32 KiB at a time, so a
// file needs no buffering of its own. It returns
// io.EOF after the last packet, until a Seek. When it returns an error
// the contents of p are unspecified, but p may be used again.
//
// Damage that can be stepped over is skipped, and a truncated file yields every
// packet wholly present and then io.EOF. Damage that cannot be passed gives an
// error wrapping [ErrFormat], and data beyond a limit, including a packet
// larger than MaxPacketBytes, one wrapping [ErrLimit]; either is returned again
// until a Seek. An error from the underlying reader is returned wrapped and
// leaves the position where it was, so the call can be repeated.
func (r *Reader) ReadPacket(p *Packet) error { return r.d.ReadPacket(p) }

// Seek moves so that the presentation can resume at t, measured from its start.
// The packets that follow are in file order and include, for every selected
// video track, everything from its last keyframe at or before t; for every
// selected audio track, everything from its last packet that starts at or before
// t, or earlier as [Reader.SetPreroll] asks; and for any other selected track,
// everything from its last packet that starts at or before t. Where a track has
// no such packet it starts from its first.
//
// Video and audio packets that end at or before t (or that start before t, if
// their duration is unknown) have Discard set: decode them, but do not show or
// play them. The packet holding t does not; trim inside it by its PTS.
//
// A negative t means the start of the file, so that packets with negative times,
// such as audio priming, are included and none is marked for being before t. A t
// past the end is not an error. SkipStart and SkipEnd are set on a packet as in
// a linear read. If Seek fails, the position is unspecified until a later Seek
// succeeds.
func (r *Reader) Seek(t time.Duration) error { return r.d.Seek(t) }
