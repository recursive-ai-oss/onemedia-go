// Package vp9 reads the uncompressed headers of VP9 video and runs its
// reference frame logic: everything a decoder needs apart from decoding the
// compressed header and the tiles. It suits hardware decoders, which take
// parsed headers, frame data and reference slots, and hold the picture memory.
//
// Clause numbers in this package are those of the VP9 Bitstream & Decoding
// Process Specification.
//
// # Decoding
//
// A container packet holds one frame, or several in a superframe, some of them
// not shown. [AppendFrames] splits it, a [Parser] reads the header of each
// frame and finds its tiles, and a [Tracker] keeps the eight reference entries
// of the codec as a map onto slots, each holding one decoded picture:
//
//	var p vp9.Parser
//	var t vp9.Tracker
//	for each packet {
//		frames, err = vp9.AppendFrames(frames[:0], packet)
//		for _, c := range frames {
//			err = p.Parse(c, &frame)
//			err = t.Begin(&frame, &pic) // take pic.Output
//			// Unless pic.Skip, decode frame.Data into pic.Slot.
//			err = t.End(&done) // take done.Output
//		}
//	}
//
// # Time and size of output
//
// VP9 does not reorder: a picture in Picture.Output or Done.Output is shown at
// the time of the packet during whose Begin or End it came out, not of the one
// that was decoded into its slot, which may have held it back to show later.
// Take Picture.Output before recording anything for Picture.Slot.
//
// The package example is a complete version of this loop. Every frame Parse
// accepts goes to Begin and End, including one that only shows a frame already
// decoded. Before decoding elsewhere in the stream, call [Parser.Reset] and
// [Tracker.Reset].
//
// A container track's configuration record, read by [ParseConfig], may be given
// to [Parser.AddConfig]. It matters only when decoding starts at a frame that
// is not a key frame.
//
// # Slots
//
// A slot is a picture, not a reference entry: one frame may be held by several
// entries, or by none. At most [MaxSlots] slots are in use, eight held and one
// being decoded into. A reference that is missing, after a seek to a frame that
// is not a key frame or after damage, gets a slot listed in
// [Picture.NonExisting], which nothing was decoded into. VP9 frames carry no
// numbers, so a frame lost in the middle of a stream cannot be noticed where
// the entries it would have refreshed already hold older pictures.
//
// # Names
//
// Fields are the syntax elements of the specification written in Go form, and
// comments give the specification's name where it differs. A flag that only
// says whether a value follows (delta_coded, prob_coded, is_filter_switchable)
// has no field: the value holds what the specification infers without it. State
// that carries over between frames (colour configuration, interpolation filter,
// loop filter deltas, segmentation) is given resolved in each frame header.
//
// # Profiles
//
// The package is meant for 4:2:0 video: profile 0, which has 8 bits, and
// profile 2 at 10 bits. [FrameHeader.Supported] reports whether a frame is
// within that. Headers of the other profiles, and of 12-bit video, are parsed
// too.
//
// # Hostile input
//
// Errors wrap [ErrFormat] or errors.ErrUnsupported. Every count and size is
// checked against the data given, and the tracker stays within [MaxSlots] slots
// whatever the headers say. Once warmed up, splitting packets, parsing frames
// and tracking them allocate nothing.
//
// Structs may gain fields, so build them with keyed literals.
//
// A Parser and a Tracker are each for one goroutine at a time.
package vp9
