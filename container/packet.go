package container

// Packet is one coded access unit: a video frame or a block of audio.
//
// A Packet is filled by ReadPacket, which sets every field and reuses the
// array behind Data when it is large enough. Keep one Packet and pass it to
// every call to read without allocating; copy Data to keep it past the next
// call. The zero value is ready to use.
type Packet struct {
	// Track is the [Track.ID] the packet belongs to.
	Track int
	// Data is the access unit as stored, with any container compression (such
	// as Matroska header stripping) undone. H.264 and H.265 NAL units keep their
	// length prefixes.
	Data []byte
	// PTS and DTS are the presentation and decoding times in ticks of the
	// track's Timebase. Edit lists are applied: time 0 is the start of the
	// presentation for every track, and packets that precede it, such as an
	// audio encoder's priming, have negative times.
	PTS, DTS int64
	// Duration is in the same ticks; 0 when unknown.
	Duration int64
	// Key reports that decoding can start at this packet.
	Key bool
	// SkipStart and SkipEnd are the numbers of audio frames, at
	// [Audio.SampleRate], to drop from the start and the end of what this packet
	// decodes to. They carry gapless trimming: edit lists, iTunSMPB, Opus
	// pre-skip and Matroska's codec delay and discard padding. A packet to be
	// dropped whole has its full length here and is still to be decoded. Both
	// are 0 for other kinds of track.
	SkipStart, SkipEnd int
	// Discard marks a packet to decode but not show or play: a video packet
	// outside the presentation and, after a seek, a video or audio packet that
	// ends at or before the target. In a linear read, what to drop of the audio
	// is in SkipStart and SkipEnd alone.
	Discard bool
	// Offset is the position in the file where the packet's stored data starts.
	Offset int64
}
