// Package h265 reads the headers of ITU-T H.265 (HEVC) video and runs its
// reference picture logic: everything a decoder needs apart from decoding the
// pictures themselves. It suits hardware decoders, which take parsed headers,
// reference picture sets and slice data, and hold the picture memory.
//
// # Decoding
//
// A [Parser] holds the parameter sets and parses slice segment headers; a
// [Tracker] keeps the decoded picture buffer. For a container track, read the
// configuration record once and then handle each packet:
//
//	var p h265.Parser
//	cfg, err := h265.ParseConfig(track.Config)
//	err = p.AddConfig(cfg)
//	for each packet {
//		p.StartPacket()
//		nals, err = h265.AppendNALs(nals[:0], packet, cfg.LengthSize)
//		for _, n := range nals {
//			switch {
//			case n.Type == h265.NALVPS || n.Type == h265.NALSPS || n.Type == h265.NALPPS:
//				err = p.Add(n)
//			case n.Type == h265.NALEOS || n.Type == h265.NALEOB:
//				t.EndOfSequence()
//			case n.IsSlice():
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
// A slice segment that does not parse, a dependent one with [ErrMissingSlice]
// among them, cannot be decoded: leave it out.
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
// The package example is a complete version of this loop. An EndOfSequence
// unit ends the packet it is in, so call [Tracker.End] for the picture in
// progress as usual; the call to [Tracker.EndOfSequence] applies to the next
// picture. Recovery point and picture timing messages precede the slices they
// describe: give them to the tracker before Begin.
//
// A picture with [Picture.Skip] set is not to be decoded. Pictures named in
// [Picture.NonExisting] stand for missing references and are to be filled with
// mid grey.
//
// # Names
//
// Fields are the syntax elements of the specification written in Go form, and
// each comment gives the specification's name. An element that is absent holds
// the value the specification infers for it. Values derived from several
// elements are methods.
//
// # Profiles
//
// The package is meant for the Main and Main 10 profiles: 4:2:0 video at 8 to
// 10 bits. [SPS.Supported] and [PPS.Supported] report whether a stream is
// within that. Headers of range extension and screen content streams are
// parsed as far as layer 0 needs; NAL units of layers above 0, which the
// scalable and multiview extensions use, are ignored.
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
package h265
