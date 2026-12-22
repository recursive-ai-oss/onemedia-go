package container

import "time"

// SniffLen is the number of bytes from the start of a file that content
// detection looks at. A shorter file is offered whole.
const SniffLen = 4096

// Demuxer is what a container reader provides.
//
// A Demuxer reads from an io.ReaderAt it does not own and never closes. It
// starts no goroutines and is for one goroutine at a time. No input makes it
// panic or loop for ever, and its memory use is bounded by the bytes actually
// present and by its [Limits], never by a count or size the file declares.
type Demuxer interface {
	// Tracks returns every track in the file, including those it cannot read
	// (see [Track.Err]). The result is the same on every call and must not be
	// modified.
	Tracks() []Track

	// Duration returns the length of the presentation, and false when the file
	// does not say and it cannot be found cheaply.
	Duration() (time.Duration, bool)

	// Select limits ReadPacket to the tracks with these IDs; with no IDs it
	// selects every track again. Unknown IDs are ignored, so selecting only
	// unknown ones reads nothing. All tracks are selected to begin with. Select
	// before reading, or call Seek afterwards: until then, a track newly added
	// part way through may resume from any position.
	Select(ids ...int)

	// ReadPacket fills p with the next packet of the selected tracks, in the
	// order the packets are stored in the file, which keeps each track in
	// decoding order. It overwrites every field of p and reuses p.Data (see
	// [Packet]). It returns io.EOF after the last packet, and again on every
	// later call until a Seek. When it returns an error the contents of p are
	// unspecified, but p may be passed to the next call.
	//
	// Damage that can be stepped over is skipped. A truncated file yields every
	// packet that is wholly present and then io.EOF. Damage that cannot be
	// passed gives an error wrapping [ErrFormat], and data beyond a limit,
	// including a packet larger than MaxPacketSize, one wrapping [ErrLimit];
	// either is returned again on every later call until a Seek. An error from
	// the underlying reader is returned wrapped and leaves the position where it
	// was, so the call can be repeated.
	ReadPacket(p *Packet) error

	// Seek moves to the last point at or before t, measured from the start of
	// the presentation, where decoding can begin. The packets that follow are in
	// file order and include, for every selected video track, everything from
	// its last keyframe at or before t, and for every selected audio track
	// everything from its last packet that starts at or before t. Where a track
	// has no such packet it starts from its first. Video packets whose display
	// interval ends at or before t (or that start before t, if their duration is
	// unknown) have Discard set. Audio is not marked: drop it by PTS, and pass an
	// earlier t by the audio decoder's pre-roll.
	//
	// A negative t means the start of the file, so that packets with negative
	// times, such as audio priming, are included. A t past the end is not an error. SkipStart
	// and SkipEnd are set on a packet as in a linear read. If Seek fails, the
	// position is unspecified until a later Seek succeeds.
	Seek(t time.Duration) error
}
