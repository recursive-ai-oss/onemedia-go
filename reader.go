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

// Duration returns the length of the presentation, and false when the file does
// not say and it cannot be found cheaply.
func (r *Reader) Duration() (time.Duration, bool) { return r.d.Duration() }

// Select limits ReadPacket to the tracks with these IDs ([Track].ID); with no
// IDs it selects every track again, which is also the initial state. Unknown
// IDs are ignored, so selecting only unknown ones reads nothing. Select before
// reading, or call Seek afterwards: until then, a track newly added part way
// through may resume from any position.
func (r *Reader) Select(ids ...int) { r.d.Select(ids...) }

// ReadPacket fills p with the next packet of the selected tracks, in the order
// the packets are stored in the file, which keeps each track in decoding order.
// It overwrites every field of p and reuses the array behind p.Data, so reading
// into one [Packet] does not allocate once that array is large enough. It
// returns io.EOF after the last packet, until a Seek. When it returns an error
// the contents of p are unspecified, but p may be used again.
//
// Damage that can be stepped over is skipped, and a truncated file yields every
// packet wholly present and then io.EOF. Damage that cannot be passed gives an
// error wrapping [ErrFormat], and data beyond a limit, including a packet
// larger than MaxPacketSize, one wrapping [ErrLimit]; either is returned again
// until a Seek. An error from the underlying reader is returned wrapped and
// leaves the position where it was, so the call can be repeated.
func (r *Reader) ReadPacket(p *Packet) error { return r.d.ReadPacket(p) }

// Seek moves to the last point at or before t, measured from the start of the
// presentation, where decoding can begin. The packets that follow are in file
// order and include, for every selected video track, everything from its last
// keyframe at or before t, and for every selected audio track everything from
// its last packet that starts at or before t; a track with no such packet
// starts from its first. Video packets whose display interval ends at or before
// t (or that start before t, if their duration is unknown) have Discard set.
// Audio is not marked: drop it by PTS, and pass an earlier t by the audio
// decoder's pre-roll.
//
// A negative t means the start of the file, so that packets with negative times,
// such as audio priming, are included. A t past the end is not an error.
// SkipStart and SkipEnd are set on a packet as in a linear read. If Seek fails, the
// position is unspecified until a later Seek succeeds.
func (r *Reader) Seek(t time.Duration) error { return r.d.Seek(t) }
