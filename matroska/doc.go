// Package matroska reads Matroska (RFC 9559) and WebM files: MKV, MKA, MKS,
// MK3D and WEBM. Most programs use the parent package, onemedia, which detects
// the container; use this one to link no other format or to see the cue index.
//
// Packet times are the block timestamps of the first Segment less the track's
// CodecDelay; they are not moved to start at zero. Matroska stores no decoding
// times, so Packet.DTS equals Packet.PTS; packets come in decoding order.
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
// Of the content encodings only header stripping, of at most 64 bytes, is
// undone. A track with another compression, or with encryption, has Track.Err
// set. Damaged clusters are skipped up to the next one. Segments after the
// first, and ordered chapters and linked segments, are not followed.
//
// Seek uses the cues when they lead to the right place and otherwise searches
// the clusters. A subtitle that starts more than ten seconds before the target
// may be left out when video or audio tracks are also selected.
package matroska
