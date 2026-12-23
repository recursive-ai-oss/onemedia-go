// Package matroska reads Matroska (RFC 9559) and WebM files: MKV, MKA, MKS,
// MK3D and WEBM. Most programs use the parent package, onemedia, which detects
// the container; use this one to link no other format or to see the cue index.
//
// Packet times are the block timestamps of the first Segment less the track's
// CodecDelay; they are not moved to start at zero.
//
// Packet.DTS always equals Packet.PTS: Matroska stores only presentation times
// (RFC 9559 11.2). Packets come in decoding order, so where pictures are
// reordered, as with H.264 B pictures, the times do not rise from one packet
// to the next.
//
// Track.Duration is always zero, as the format states one length for the whole
// Segment.
//
// The codec delay (for Opus without one, the pre-skip) is what lies before time
// zero: those audio frames are counted in Packet.SkipStart. DiscardPadding is
// counted in SkipEnd when positive and in SkipStart when negative.
//
// Frames laced into one block after its first are timed by the track's default
// duration or the codec's frame length (for Vorbis, its block sizes). Where
// neither is known, they carry the block's time.
//
// Of the content encodings only header stripping is undone, and only up to 64
// stripped bytes. A track that strips more, or uses another compression, has a
// Track.Err wrapping errors.ErrUnsupported; an encrypted track has one wrapping
// container.ErrEncrypted. ReadPacket returns nothing for such a track and reads
// the others as usual. Damaged clusters are skipped up to the next one.
// Segments after the first, and ordered chapters and linked segments, are not
// followed.
//
// Seek uses the cues when they lead to the right place and otherwise searches
// the clusters. With video or audio selected, Seek may miss a subtitle that
// began more than ten seconds before the target, even one still showing: finding
// it would mean reading a sparse track from the start of the file.
//
// Open takes options, and the readers give tracks, packets and errors, of the
// types of the container package.
package matroska
