// Package av1 reads the headers of AV1 video and runs its reference frame
// logic: everything a decoder needs apart from decoding the tiles. It suits
// hardware decoders, which take parsed headers, tile data and reference slots,
// and hold the picture memory.
//
// Clause numbers in this package are those of the AV1 Bitstream & Decoding
// Process Specification.
//
// # Decoding
//
// A container packet is a temporal unit: a run of OBUs. A [Parser] reads them
// and collects each frame, its header and its tiles; a [Tracker] keeps the
// eight reference entries of the codec as a map onto slots, each holding one
// decoded picture. For a container track, read the configuration record once
// and then handle each packet:
//
//	var p av1.Parser
//	cfg, err := av1.ParseConfig(track.Config)
//	err = p.AddConfig(cfg)
//	for each packet {
//		obus, err = av1.AppendOBUs(obus[:0], packet)
//		for _, o := range obus {
//			complete, err := p.Parse(o, &frame)
//			if complete {
//				err = t.Begin(&frame, &pic) // take pic.Output
//				// Unless pic.Skip, decode
//				// frame.Tiles of packet into pic.Slot.
//				err = t.End(&done) // take done.Output
//			}
//		}
//	}
//
// The package example is a complete version of this loop. Every frame Parse
// reports goes to Begin and End, including one that only shows a frame already
// decoded. Before decoding elsewhere in the stream, call [Parser.Reset] and
// [Tracker.Reset].
//
// # Output and time
//
// A picture comes out of Begin ([Picture.Output]) or of End ([Done.Output]),
// and is shown at the presentation time of the packet being handled when it
// comes out. That is not always the packet it was decoded from, which may have
// left it to be shown later. Take [Picture.Output] before recording anything
// for [Picture.Slot]: the slot decoded into may be one whose picture is being
// output.
//
// [Picture.NewSequence] means the format of the stream changed and no
// earlier picture is referred to again; [Picture.NewSize] only that the coded
// size changed.
//
// # Slots
//
// A slot is a picture, not a reference entry: one frame may be held by several
// entries, or by none. At most [MaxSlots] slots are in use, eight held and one
// being decoded into. A reference that is missing, after a loss or a seek to a
// frame that is not a key frame, gets a slot listed in [Picture.NonExisting],
// which nothing was decoded into.
//
// # Names
//
// Fields are the syntax elements of the specification written in Go form, and
// comments give the specification's name where it differs. An element that is
// absent holds the value the specification infers for it. State that carries
// over between frames (segmentation, loop filter deltas, global motion and
// film grain) is given resolved in each frame header.
//
// # Profiles
//
// The package is meant for the Main profile: 4:2:0 or monochrome video at 8 or
// 10 bits. [SequenceHeader.Supported] reports whether a stream is within that.
// Headers of the other profiles are parsed too. The large scale tile mode and
// the length delimited format of Annex B, which containers do not use, are not
// read.
//
// # Hostile input
//
// Errors wrap [ErrFormat] or errors.ErrUnsupported. Every count and index is
// range checked, memory follows the bytes given, and the tracker stays within
// [MaxSlots] slots whatever the headers say. Once warmed up, splitting packets,
// parsing frames and tracking them allocate nothing.
//
// A Parser and a Tracker are each for one goroutine at a time.
package av1
