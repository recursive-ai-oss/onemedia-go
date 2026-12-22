// Package onemedia reads MP4 and Matroska/WebM files for playback: it lists a
// file's tracks, hands out their coded packets and seeks. It decodes nothing.
//
// [Open] detects the container from its content and returns a [Reader]:
//
//	r, err := onemedia.Open(f, size)
//	if err != nil {
//		return err
//	}
//	var p onemedia.Packet
//	for {
//		err := r.ReadPacket(&p)
//		if err == io.EOF {
//			break
//		}
//		if err != nil {
//			return err
//		}
//		// Decode p.Data with the codec of the track whose ID is p.Track.
//	}
//
// # Tracks and time
//
// [Reader.Tracks] describes each track, with the codec configuration a decoder
// needs in one format per codec whatever the container. Times in a [Packet]
// count ticks of its track's Timebase, with edit lists already applied, so the
// tracks of a file line up: time 0 is the start of the presentation.
// SkipStart, SkipEnd and Discard say what to drop after decoding. To seek with
// sound, tell the reader once how much each audio decoder needs beforehand with
// [Reader.SetPreroll], then call [Reader.Seek] with the time to resume at.
//
// # Errors and hostile input
//
// Errors wrap [ErrFormat] for damaged data, [ErrLimit] for data beyond the
// [Limits] and errors.ErrUnsupported for what the package does not handle;
// *[Error] adds the offset in the file. Files are treated as hostile: memory
// follows the bytes present rather than the sizes a file declares, and work is
// bounded by the size of the file and the limits. A damaged file is read up to,
// and where the format allows past, the damage.
//
// The types shared by the readers are declared in the container package, which
// documents their fields; the names here are aliases for them.
package onemedia
