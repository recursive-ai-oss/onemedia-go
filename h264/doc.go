// Package h264 reads the headers of ITU-T H.264 (AVC) video and runs its
// reference picture logic: everything a decoder needs apart from decoding the
// pictures themselves. It suits hardware decoders, which take parsed headers,
// reference lists and slice data, and hold the picture memory.
//
// # Decoding
//
// A [Parser] holds the parameter sets and parses slice headers; a [Tracker]
// keeps the decoded picture buffer. For a container track, read the
// configuration record once and then handle each packet:
//
//	var p h264.Parser
//	cfg, err := h264.ParseConfig(track.Config)
//	err = p.AddConfig(cfg)
//	for each packet {
//		nals, err = h264.AppendNALs(nals[:0], packet, cfg.LengthSize)
//		for _, n := range nals {
//			switch {
//			case n.Type == h264.NALSPS || n.Type == h264.NALPPS:
//				err = p.Add(n)
//			case n.Type.IsSlice():
//				err = p.ParseSlice(n, &slice)
//				if open && slice.StartsPicture(&prev) {
//					err = t.End(&done) // decode, then take done.Output
//					open = false
//				}
//				if !open {
//					err = t.Begin(&slice, &pic) // take pic.Output, set up pic.Slot
//					open = true
//				}
//				err = t.RefLists(&slice, &lists)
//				prev = slice
//			}
//		}
//	}
//	err = t.End(&done)
//	rest = t.Flush(rest[:0])
//
// # Time and size of output
//
// A picture is shown at the time of the packet that was decoded into its slot,
// not at that of the packet during which it comes out: pictures are held back
// to be put in order. So keep the packet's time, and its sequence parameter set
// for size and cropping, per slot: at each Begin take Picture.Output first,
// then record them for Picture.Slot, which may be one just emptied. Pictures
// that come with Picture.NewSequence belong to the old format.
//
// Before decoding elsewhere in the stream, call [Parser.Reset] and
// [Tracker.Reset].
//
// The package example is a complete version of this loop.
//
// # Names
//
// Fields are the syntax elements of the specification written in Go form, and
// each doc comment gives the specification's name. An element that is absent
// holds the value the specification infers for it. Values derived from several
// elements are methods.
//
// # Profiles
//
// Parameter sets and headers of every profile without scalable or multiview
// extensions are parsed. [SPS.Supported] and [PPS.Supported] report whether a
// stream is within 8-bit 4:2:0 Baseline, Main and High, the set the package
// is meant for. NAL units of the scalable and multiview extensions are not
// slices here and are to be skipped.
//
// # Hostile input
//
// Errors wrap [ErrFormat], [ErrLimit] or errors.ErrUnsupported. Every count and
// index is range checked, memory follows the bytes given, and the tracker stays
// within [MaxSlots] slots whatever the headers say. Once warmed up, splitting
// packets, parsing slice headers and tracking pictures allocate nothing.
//
// Structs may gain fields, so build them with keyed literals.
//
// A Parser and a Tracker are each for one goroutine at a time.
package h264
